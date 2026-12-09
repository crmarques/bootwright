package lifecycle

import (
	"context"
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

func (s engine) unfinishedUpdate(ctx context.Context, name string) (operationstore.Operation, error) {
	var member operationstore.Operation
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		store := s.store(view)
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		unfinished, err := operationstore.UnfinishedUpdate(ctx, store, index)
		if err != nil || unfinished == "" {
			return err
		}
		member, err = store.ReadOperation(ctx, unfinished)
		return err
	})
	return member, err
}

func (s engine) runUpdate(ctx context.Context, name string) (*OperationResult, error) {
	return s.runUpdateAs(ctx, name, false)
}

func (s engine) runUpdateAs(ctx context.Context, name string, observeOnly bool) (*OperationResult, error) {
	member, err := s.unfinishedUpdate(ctx, name)
	if err != nil || member.Update == nil {
		return nil, err
	}
	material := stepMaterial{opened: map[string]map[string]secrets.Material{}, steps: map[string]string{}, pinned: map[string]string{}, capabilities: s.capabilities}
	defer material.clear()
	var bindings []string
	for _, move := range member.Update.Moves {
		material.steps[move.Step], material.pinned[move.Step] = move.To, move.From
		bindings = joinBindings(bindings, move.To, move.From)
	}
	slices.Sort(bindings)
	if _, err := s.reopenEach(ctx, name, bindings, material); err != nil {
		return nil, err
	}
	located, err := s.continuationRuntime(ctx, name, member, false)
	if err != nil {
		return nil, err
	}
	var result *OperationResult
	err = s.mutateAdmitted(ctx, name, nil, func(tx Transaction) error {
		if observeOnly {
			return s.observeUpdateIn(ctx, tx, member.ID, material, located)
		}
		result, err = s.runUpdateIn(ctx, tx, member.ID, material, located)
		return err
	})
	return result, err
}

func stillUnfinished(ctx context.Context, store OperationStore, id string) (operationstore.Operation, reconciliation.Plan, error) {
	index, err := store.Index(ctx)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, err
	}
	if unfinished, err := operationstore.UnfinishedUpdate(ctx, store, index); err != nil || unfinished != id {
		if err != nil {
			return operationstore.Operation{}, reconciliation.Plan{}, err
		}
		return operationstore.Operation{}, reconciliation.Plan{}, engineUpdateMoved.Fail("the update "+id+" is no longer the context's unfinished update, so it was not run", "")
	}
	operation, err := store.ReadOperation(ctx, id)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, err
	}
	plan, err := store.ReadPlan(ctx, id)
	return operation, plan, err
}

func (s engine) observeUpdateIn(ctx context.Context, tx Transaction, id string, material stepMaterial, located approved) error {
	store := s.store(tx)
	operation, plan, err := stillUnfinished(ctx, store, id)
	if err != nil {
		return err
	}
	states, err := store.BlockStates(ctx, operation.ID, plan)
	if err != nil || !slices.Contains(slices.Collect(maps.Values(states)), reconciliation.BlockUnknown) {
		return err
	}
	if err := s.bindUpdateInvocation(tx.Identity()); err != nil {
		return err
	}
	s.admitJournal(ctx, tx, id)
	logging := newLogBoundary(store, operation.ID, func() {})
	log, err := logging.open(ctx, operationstore.OperationLogPath(operation.ID))
	if err != nil {
		return err
	}
	defer func() { logging.close(ctx, log) }()
	run := invocation{tx: tx, store: store, approved: located, boundary: logging, operation: operation, plan: plan, material: material}
	_, _ = s.observe(s.invocationContext(ctx), run, removalPhases{}, states, nil, removalPhases{})
	return ctx.Err()
}

func (s engine) runUpdateIn(ctx context.Context, tx Transaction, id string, material stepMaterial, located approved) (*OperationResult, error) {
	store := s.store(tx)
	operation, plan, err := stillUnfinished(ctx, store, id)
	if err != nil {
		return nil, err
	}
	if err := s.everyStepUpdates(plan); err != nil {
		return nil, err
	}
	if err := s.bindUpdateInvocation(tx.Identity()); err != nil {
		return nil, err
	}
	s.admitJournal(ctx, tx, id)
	ctx = s.invocationContext(ctx)
	result := &OperationResult{Context: tx.Identity(), Verb: string(operation.Verb)}
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	logging := newLogBoundary(store, operation.ID, cancel)
	log, err := logging.open(ctx, operationstore.OperationLogPath(operation.ID))
	if err != nil {
		return result, err
	}
	defer func() { logging.close(ctx, log) }()
	states, err := store.BlockStates(ctx, operation.ID, plan)
	if err != nil {
		return result, err
	}
	result.Steps = steps(plan, states)
	result.LogLocation = store.LogDirectory(operation.ID)
	run := invocation{tx: tx, store: store, approved: located, boundary: logging, operation: operation, plan: plan, material: material}
	boundary, warnings, cause := s.converge(work, run, removalPhases{}, states, reconciliation.Selection{})
	result.Warnings = warnings
	logging.close(ctx, log)
	final, terminal := s.finish(recordingContext(ctx), tx, store, operation, plan, reconciliation.Selection{}, reconciliation.Pause(boundary), logging.faulted(), result)
	return final, withCause(logging.err(), withCause(cause, terminal))
}

func (s engine) everyStepUpdates(plan reconciliation.Plan) error {
	for _, block := range plan.Blocks {
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		if _, updates := capability.(SecretLeafUpdater); !updates {
			return engineOtherBuild.Fail("this executable does not update the Secret leaves of block "+block.ID+" in place", "")
		}
	}
	return nil
}

func consumerOf(verb reconciliation.Verb, observing bool) MaterialConsumer {
	if verb == reconciliation.Update {
		if observing {
			return ConsumeUpdateObserve
		}
		return ConsumeUpdate
	}
	return ConsumeAttempt
}

func updateLeaves(ctx context.Context, capability Capability, execution Execution) (Result, error) {
	updater, updates := capability.(SecretLeafUpdater)
	if !updates {
		return Result{Outcome: reconciliation.OutcomeFailed}, engineOtherBuild.Fail("this executable does not update the Secret leaves of block "+execution.Block.ID+" in place", "")
	}
	return updater.Update(ctx, execution)
}

func (s engine) settleUpdateBeforeDestroy(ctx context.Context, name string) error {
	phase := s.updateInvocation()
	phase.configureJournal(operationPlan{verb: reconciliation.Destroy}, nil, nil, "not-required")
	_, err := phase.runUpdateAs(ctx, name, true)
	phase.closeJournalOutcome(ctx, dayTwoOutcome(ctx, err))
	if err != nil {
		return err
	}
	return s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		store := s.store(view)
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		unfinished, err := operationstore.UnfinishedUpdate(ctx, store, index)
		if err != nil || unfinished == "" {
			return err
		}
		member, err := store.ReadOperation(ctx, unfinished)
		if err != nil {
			return err
		}
		plan, err := store.ReadPlan(ctx, unfinished)
		if err != nil {
			return err
		}
		states, err := store.BlockStates(ctx, unfinished, plan)
		if err != nil {
			return err
		}
		return s.refuseUnsettledLeaves(name, member, plan, states)
	})
}

func (s engine) refuseUnsettledLeaves(name string, member operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates) error {
	for _, move := range member.Update.Moves {
		state := states.Of(move.Step)
		block, found := plan.Block(move.Step)
		if !found || state == reconciliation.BlockDone || state == reconciliation.BlockPending {
			continue
		}
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		updater, updates := capability.(SecretLeafUpdater)
		if !updates {
			return engineOtherBuild.Fail("this executable does not update the Secret leaves of block "+block.ID+" in place", "")
		}
		read, err := updater.RemovalLeaves(block)
		if err != nil {
			return err
		}
		for _, leaf := range move.Secrets {
			if slices.Contains(read, leaf) {
				return destroyUpdateUnresolved.Fail("the update "+member.ID+" of Secret "+leaf+" left step "+move.Step+" "+string(state)+", and its removal reads that Secret, so the destroy did not start",
					"run "+contextCommand(name, "apply")+", which continues the update forward, then repeat the destroy")
			}
		}
	}
	return nil
}

// updateRecords is the update member a decision read, re-proved with its basis.
type updateRecords struct {
	tip, unfinished string
	blocks          reconciliation.BlockStates
	attempts        map[string]int
}

func (r updateRecords) equal(other updateRecords) bool {
	return r.tip == other.tip && r.unfinished == other.unfinished && maps.Equal(r.blocks, other.blocks) && maps.Equal(r.attempts, other.attempts)
}

func readUpdateRecords(ctx context.Context, store recordReader) (*updateRecords, error) {
	index, err := store.Index(ctx)
	if err != nil || index.Update == "" {
		return &updateRecords{}, err
	}
	unfinished, err := operationstore.UnfinishedUpdate(ctx, store, index)
	if err != nil {
		return nil, err
	}
	plan, err := store.ReadPlan(ctx, index.Update)
	if err != nil {
		return nil, err
	}
	blocks, attempts, err := blockRecords(ctx, store, index.Update, plan)
	if err != nil {
		return nil, err
	}
	return &updateRecords{tip: index.Update, unfinished: unfinished, blocks: blocks, attempts: attempts}, nil
}

func (s engine) updateFirst(ctx context.Context, name string, skipConfirmation bool) (*OperationResult, error) {
	phase := s.updateInvocation()
	pending, err := phase.planUpdates(ctx, name, skipConfirmation)
	if err != nil || !pending {
		phase.closeJournalOutcome(ctx, dayTwoOutcome(ctx, err))
		return nil, err
	}
	if phase.journal != nil && phase.journal.admission.Confirmation == "" {
		phase.configureJournal(operationPlan{verb: reconciliation.Apply}, nil, nil, "not-required")
	}
	updated, err := phase.runUpdate(ctx, name)
	phase.closeJournal(ctx, updated, err)
	if s.journal != nil {
		s.journal.bound = phase.journal.bound
	}
	if err != nil || updated != nil && updated.Receipt.State != string(reconciliation.OperationDone) {
		return updated, err
	}
	return nil, nil
}

func (s engine) updateInvocation() engine {
	if s.journal != nil {
		s.journal = &invocationJournal{admission: s.journal.admission, bound: s.journal.bound}
	}
	return s
}

func (s engine) bindUpdateInvocation(identity ContextIdentity) error {
	if err := s.proveInvocationIdentity(identity); err != nil {
		return err
	}
	if s.journal != nil {
		s.journal.bound = &identity
	}
	return nil
}

func observerFor(capability Capability, as reconciliation.Verb) func(context.Context, Execution) (Observation, error) {
	if updater, updates := capability.(SecretLeafUpdater); updates && as == reconciliation.Update {
		return updater.ObserveUpdate
	}
	return capability.Observe
}
