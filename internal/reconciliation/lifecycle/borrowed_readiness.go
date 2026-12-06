package lifecycle

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

type servingReading struct {
	ready bool
	read  string
}

func applyReadiness(verb reconciliation.Verb) *sync.Map {
	if verb != reconciliation.Apply {
		return nil
	}
	return &sync.Map{}
}

func (s Service) servesDependants(block reconciliation.Block) bool {
	capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
	return ok && capability.Contract().ServesDependants
}

func borrowedIDs(plan reconciliation.Plan, block reconciliation.Block) []string {
	var ids []string
	for _, dependency := range plan.Blocks {
		if slices.Contains(block.Dependencies, dependency.ID) {
			ids = append(ids, dependency.ID)
		}
	}
	return append(ids, block.Prerequisites...)
}

func (s Service) frozenServing(ctx context.Context, run invocation, proof BlockEvidence, id string) (reconciliation.Block, error) {
	plan := run.plan
	if proof.Operation != run.operation.ID {
		var err error
		if plan, err = run.store.ReadPlan(ctx, proof.Operation); err != nil {
			return reconciliation.Block{}, err
		}
	}
	frozen, found := plan.Block(id)
	if !found {
		return reconciliation.Block{}, engineRecordsDamaged.Fail("apply "+proof.Operation+" holds no frozen block "+id, "")
	}
	return frozen, nil
}

func (s Service) servedHere(run invocation, block reconciliation.Block, state reconciliation.BlockState) reconciliation.BlockState {
	if run.readiness != nil && state == reconciliation.BlockDone && s.servesDependants(block) {
		run.readiness.Store(block.ID, func() servingReading { return servingReading{ready: true} })
	}
	return state
}

func (s Service) readyRereads(ctx context.Context, run invocation, block reconciliation.Block, proved []BlockEvidence) (bool, error) {
	reread, err := rereads(ctx, run.store, run.operation, block)
	if err != nil {
		return false, err
	}
	return reread, s.reproveBorrowed(ctx, run, block, proved)
}

func (s Service) reproveBorrowed(ctx context.Context, run invocation, block reconciliation.Block, proved []BlockEvidence) error {
	if run.operation.Verb != reconciliation.Apply || run.readiness == nil {
		return nil
	}
	ids := borrowedIDs(run.plan, block)
	if len(ids) != len(proved) {
		return engineRecordsDamaged.Fail("the proved dependencies of "+block.ID+" do not match its frozen ones", "")
	}
	for index, proof := range proved {
		if proof.State != reconciliation.BlockDone || !s.servesDependants(reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: proof.Kind, Implementation: proof.Implementation}}) {
			continue
		}
		frozen, err := s.frozenServing(ctx, run, proof, ids[index])
		if err != nil {
			return err
		}
		proof.Block = frozen
		answer, _ := run.readiness.LoadOrStore(proof.Block.ID, sync.OnceValue(func() servingReading {
			return s.reproveServing(ctx, run, proof)
		}))
		reading := answer.(func() servingReading)()
		if reading.ready {
			continue
		}
		served := proof.Block.Kind + "/" + proof.Block.Object
		on := ""
		if facts, err := s.factsOf(proof.Block); err == nil && len(facts.Machines(RunsOn)) != 0 {
			on = " on Machine/" + strings.Join(facts.Machines(RunsOn), ", Machine/")
		}
		name := run.tx.Identity().Name
		return applyServingUnready.Fail(
			"the step "+block.ID+" borrows "+served+" (step "+proof.Block.ID+" of apply "+proof.Operation+")"+on+", which no longer proves it serves: its observation read "+reading.read+"; the apply started no step that borrows it",
			"repair "+served+on+" by hand so it serves as its apply left it (Bootwright repairs no done step), then repeat "+contextCommand(name, string(reconciliation.Apply)))
	}
	return nil
}

func (s Service) reproveServing(ctx context.Context, run invocation, proof BlockEvidence) servingReading {
	event := ProgressEvent{Phase: CheckPhase, Block: "readiness-" + proof.Block.ID, Description: "prove " + proof.Block.Kind + " " + proof.Block.Object + " still serves", Status: "running"}
	s.report(ctx, event)
	reading := s.observeServing(ctx, run, proof)
	event.Status = "ok"
	if !reading.ready {
		event.Status = "failed"
	}
	s.report(ctx, event)
	return reading
}

func (s Service) observeServing(ctx context.Context, run invocation, proof BlockEvidence) servingReading {
	unread := func(err error) servingReading { return servingReading{read: "unknown (" + firstMessage(err) + ")"} }
	capability, ok := s.capabilities.Resolve(proof.Block.Kind, proof.Block.Implementation)
	if !ok {
		return servingReading{read: "unknown (this executable does not offer the implementation it froze)"}
	}
	owner, err := run.store.ReadOperation(ctx, proof.Operation)
	if err != nil {
		return unread(err)
	}
	plan, err := run.store.ReadPlan(ctx, proof.Operation)
	if err != nil {
		return unread(err)
	}
	material, release, err := s.servingMaterial(ctx, run, run.tx.Identity().Name, proof)
	if err != nil {
		return unread(err)
	}
	defer release()
	lent, err := material.lendBound(proof.Block, ConsumeReadiness)
	if err != nil {
		return unread(err)
	}
	defer clear(lent)
	view, name := run.tx.Controller(), run.tx.Identity().Name
	var observed Observation
	err = s.withPython(ctx, run.approved, func(launch prerequisites.PythonLaunch) error {
		proved, err := s.applyDependencies(ctx, run.store, proof.Operation, proof.Block.ID)
		if err != nil {
			return err
		}
		execution := Execution{
			Context: name, Incarnation: run.tx.Identity().Incarnation, ApplyOperation: proof.Operation, ApplyProved: proved, ApplyRegistered: owner.Created,
			Block: proof.Block, Launch: launch, Material: lent,
			LocateTool: func(inner context.Context, tool evidence.InstalledTool) (string, error) {
				return s.locateTool(inner, run.store, view, name, owner, plan, tool)
			},
		}
		if proof.Block.Stage == reconciliation.StageController {
			execution.Stage = readOnlyStage(view)
		}
		lend, done, err := s.producedLender(proof.Block, planDefinitions(plan), nil, s.producedInContext(name))
		if err != nil {
			return err
		}
		defer done()
		execution.LendProduced = lend
		if execution.PreviousEvidence, err = previousBlockEvidence(ctx, run.store, proof.Operation, proof.Block.ID); err != nil {
			return err
		}
		observed, err = capability.Observe(ctx, execution)
		ClearProduced(observed.Produced)
		observed.Produced = nil
		return err
	})
	switch {
	case err != nil:
		return unread(err)
	case observed.Effect == reconciliation.EffectCompleted:
		return servingReading{ready: true}
	}
	read := string(observed.Effect)
	if reason, explained := capability.Unresolved(reconciliation.Apply, proof.Block, observed.Evidence, nil); explained && reason.Reason != "" {
		read += " (" + reason.Reason + ")"
	}
	return servingReading{read: read}
}

func (s Service) servingMaterial(ctx context.Context, run invocation, contextName string, proof BlockEvidence) (stepMaterial, func(), error) {
	if run.material.routes(proof.Block.ID) || proof.Operation == run.operation.ID {
		return run.material, func() {}, nil
	}
	owner, err := run.store.ReadOperation(ctx, proof.Operation)
	if err != nil {
		return stepMaterial{}, nil, err
	}
	binding := ownBinding(owner)
	if binding == "" {
		return stepMaterial{}, nil, engineRecordsDamaged.Fail("the apply of "+proof.Block.ID+" holds no binding of its own", "")
	}
	chain, err := appliedLineage(ctx, run.store, run.operation)
	if err != nil {
		return stepMaterial{}, nil, err
	}
	material := stepMaterial{opened: map[string]map[string]secrets.Material{}, base: chain.rebound(binding), capabilities: s.capabilities}
	if _, err := s.reopenEach(ctx, contextName, []string{material.base}, material); err != nil {
		material.clear()
		return stepMaterial{}, nil, err
	}
	return material, material.clear, nil
}
