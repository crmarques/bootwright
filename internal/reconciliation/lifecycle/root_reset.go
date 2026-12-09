package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func frozenBlanked(block reconciliation.Block) []string {
	if block.Inverse == nil {
		return nil
	}
	return block.Inverse.Blanks
}

type resetTarget struct {
	machine  string
	member   lineageMember
	original reconciliation.Block
	port     RootDiskReset
	contract capability.Contract
}

func (s Service) removeBlanking(ctx context.Context, run invocation, capability Capability, execution Execution) (Result, error) {
	if len(frozenBlanked(execution.Block)) == 0 {
		return capability.Destroy(ctx, execution)
	}
	targets, err := s.resetTargets(ctx, run.store, run.operation, execution.Block)
	if err != nil {
		return Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	result, err := capability.Destroy(ctx, execution)
	if err != nil || !result.Outcome.Settled() {
		return result, err
	}
	reset, err := s.rootDisks(ctx, run, execution, targets, true)
	switch {
	case err != nil:
		result.Outcome = AttemptOutcome(err)
		return result, err
	case reset.effect != reconciliation.EffectCompleted:
		result.Outcome = reconciliation.OutcomeUnknown
		return result, destroyRootResetUnproved.Fail("the root disk of Machine/"+reset.stopped+" was not proved blank after its reset; "+strconv.Itoa(reset.reached)+" of "+strconv.Itoa(len(targets))+" kept Machines' root disks were proved blank",
			"repeat "+contextCommand(run.tx.Identity().Name, string(reconciliation.Destroy), invocationFlags(frozenFloor(run.operation), reconciliation.Selection{}, authorizingUnfixed(run.plan))...)+", which reads each reset again by its mark")
	case reset.changed:
		result.Outcome = reconciliation.OutcomeChanged
	}
	return result, nil
}

func (s Service) removalObserver(run invocation, capability Capability) func(context.Context, Execution) (Observation, error) {
	return func(ctx context.Context, execution Execution) (Observation, error) {
		return s.observeBlanking(ctx, run, capability, execution)
	}
}

func (s Service) observeBlanking(ctx context.Context, run invocation, capability Capability, execution Execution) (Observation, error) {
	if run.operation.Verb != reconciliation.Destroy || len(frozenBlanked(execution.Block)) == 0 {
		return capability.ObserveRemoval(ctx, execution)
	}
	targets, err := s.resetTargets(ctx, run.store, run.operation, execution.Block)
	if err != nil {
		return Observation{Effect: reconciliation.EffectUnknown}, err
	}
	observed, err := capability.ObserveRemoval(ctx, execution)
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		return observed, err
	}
	observation, err := s.rootDisks(ctx, run, execution, targets, false)
	switch {
	case err != nil || observation.effect == reconciliation.EffectUnknown:
		observed.Effect = reconciliation.EffectUnknown
	case observation.effect != reconciliation.EffectCompleted:
		observed.Effect = reconciliation.EffectPartial
	}
	return observed, err
}

type rootDisksReading struct {
	changed bool
	effect  reconciliation.EffectState
	reached int
	stopped string
}

func (s Service) rootDisks(ctx context.Context, run invocation, execution Execution, targets []resetTarget, reset bool) (rootDisksReading, error) {
	reading := rootDisksReading{effect: reconciliation.EffectCompleted}
	for _, target := range targets {
		request, err := s.rootReset(ctx, run, execution, target)
		if err != nil {
			reading.effect, reading.stopped = reconciliation.EffectUnknown, target.machine
			return reading, err
		}
		defer clear(request.Execution.Material)
		effect, outcome := reconciliation.EffectUnknown, reconciliation.OutcomeUnchanged
		if reset {
			if execution.Log != nil {
				if err := execution.Log(ctx, operationstore.LogRecord{Event: "root-reset", Block: execution.Block.ID, Detail: "Machine/" + target.machine}); err != nil {
					reading.effect, reading.stopped = reconciliation.EffectUnknown, target.machine
					return reading, err
				}
			}
			outcome, effect, err = target.port.ResetRootDisk(ctx, request)
		} else {
			effect, err = target.port.ObserveRootDisk(ctx, request)
		}
		reading.changed = reading.changed || outcome == reconciliation.OutcomeChanged
		switch {
		case err != nil:
			reading.effect, reading.stopped = reconciliation.EffectUnknown, target.machine
			return reading, err
		case effect == reconciliation.EffectUnknown || reset && effect != reconciliation.EffectCompleted:
			reading.effect, reading.stopped = effect, target.machine
			return reading, nil
		case effect != reconciliation.EffectCompleted:
			reading.effect = effect
		}
		reading.reached++
	}
	return reading, nil
}

func (s Service) resetTargets(ctx context.Context, store recordReader, operation operationstore.Operation, block reconciliation.Block) ([]resetTarget, error) {
	held, err := sourceLineage(ctx, store, operation.Source)
	if err != nil {
		return nil, err
	}
	owned := held.owners()
	var targets []resetTarget
	for _, machine := range frozenBlanked(block) {
		target, found := s.resetTargetOf(operation, owned, machine)
		if !found {
			return nil, engineRecordsDamaged.Fail("the removal blanks the root disk of Machine/"+machine+", which no kept step of its lineage can reset", "")
		}
		if refusal := target.port.RootResetRefusal(target.original); refusal != "" {
			return nil, destroyInverseMoved.Fail("the removal plan froze that the step "+block.ID+" blanks the root disk of Machine/"+machine+", and now Machine/"+machine+" "+refusal,
				"continue or replace the removal "+operation.ID+" with "+registeredWith(operation.Executable))
		}
		if err := s.proveContracts(reconciliation.Plan{Blocks: []reconciliation.Block{target.original}}, target.member.operation.Contracts); err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, nil
}

func (s Service) resetTargetOf(operation operationstore.Operation, owned owners, machine string) (resetTarget, bool) {
	if operation.Stage == nil {
		return resetTarget{}, false
	}
	for _, kept := range operation.Stage.KeptPower {
		if kept.Machine != machine {
			continue
		}
		member, original, found := owned.of(kept.Block)
		bound := s.capabilityOf(original)
		port, resets := bound.(RootDiskReset)
		if found && resets && original.Object == machine {
			return resetTarget{machine: machine, member: member, original: original, port: port, contract: contractOf(bound)}, true
		}
	}
	return resetTarget{}, false
}

func (s Service) rootReset(ctx context.Context, run invocation, execution Execution, target resetTarget) (RootReset, error) {
	original := target.original
	references, err := target.port.RootResetSecrets(original)
	if err != nil {
		return RootReset{}, err
	}
	lent, err := run.material.lendBound(original, ConsumeRootReset)
	if err != nil {
		return RootReset{}, err
	}
	for _, reference := range references {
		if _, found := lent[reference]; !found {
			clear(lent)
			return RootReset{}, startPowerRefused.Fail("the staged destroy's binding holds no access for the kept Machine/"+original.Object, "restore its frozen credentials")
		}
	}
	owner := target.member.operation.ID
	deps, err := s.applyDependencies(ctx, run.store, owner, original.ID)
	if err != nil {
		clear(lent)
		return RootReset{}, err
	}
	previous, recorded, err := evidenceBeforeReset(ctx, run.store, owner, original.ID, run.operation.ID, execution.Block.ID)
	if err != nil {
		clear(lent)
		return RootReset{}, err
	}
	machine := Execution{ApplyOperation: owner, Context: execution.Context, OwnershipID: execution.OwnershipID, Block: original, ApplyProved: deps, PreviousEvidence: previous, Launch: execution.Launch, Material: lent,
		Attempt: execution.Attempt, Resolution: execution.Resolution, Log: execution.Log}
	store, removal, step := run.store, run.operation.ID, execution.Block.ID
	return RootReset{Execution: machine, Removal: removal, Step: step, Recorded: recorded, Record: func(ctx context.Context, evidence json.RawMessage) error {
		return store.RecordRootReset(ctx, owner, original.ID, removal, step, evidence)
	}}, nil
}

func evidenceBeforeReset(ctx context.Context, store recordReader, owner, block, removal, step string) (json.RawMessage, json.RawMessage, error) {
	previous, err := recordedBlockEvidence(ctx, store, owner, block)
	if err != nil || len(previous) == 0 {
		return previous, nil, err
	}
	resets, err := store.RootResets(ctx, owner, block)
	if err != nil {
		return nil, nil, err
	}
	for _, reset := range resets {
		if reset.Removal == removal && reset.Step == step {
			return previous, slices.Clone(reset.Evidence), nil
		}
		previous = slices.Clone(reset.Evidence)
	}
	return previous, nil, nil
}
