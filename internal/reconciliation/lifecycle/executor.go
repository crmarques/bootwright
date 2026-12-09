package lifecycle

import (
	"context"
	"maps"
	"slices"
	"sync"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
)

// execute binds the Secrets the plan consumes, then performs the operation
// inside one held transaction. Binding happens first because acquiring
// confidential material takes the same store lock the transaction holds. A
// fresh apply raises its running evidence and claims its operation directory
// before it binds, so nothing it binds, claims or reserves is ever held under
// evidence that lets the context be updated or deleted.
func (s engine) execute(ctx context.Context, name string, decided operationPlan, check func(View) error) (*OperationResult, error) {
	// A fresh transition reads the bindings the context holds before any of
	// its transactions, so what it collects once it registers existed before
	// it began: a binding issued since is never touched.
	var held []string
	var heldErr error
	if decided.fresh {
		held, heldErr = s.binder.Bindings(ctx, custody.BindingsRequest{ContextName: name})
		if heldErr != nil {
			held = nil
		}
	}
	record := &registering{}
	check = s.reviewAdmission(ctx, decided, check)
	if decided.fresh && decided.verb == reconciliation.Apply {
		protected, err := s.protect(ctx, name, decided, record, check, heldErr == nil && len(held) == 0)
		if err != nil {
			return nil, s.unregistered(ctx, name, decided, "", record, err)
		}
		decided = protected
		check = s.reviewAdmission(ctx, decided, nil)
	}
	if !decided.fresh && decided.verb == reconciliation.Apply && len(decided.rebinds) != 0 {
		if err := s.admitContinuingRebind(ctx, name, decided, check); err != nil {
			return nil, err
		}
	}
	if decided.verb == reconciliation.Destroy && len(decided.rebinds) != 0 {
		if err := s.admitRemovalRebind(ctx, name, decided, check); err != nil {
			return nil, err
		}
	}
	rebound, err := s.rebind(ctx, name, decided, check)
	if err != nil {
		return nil, s.unregistered(ctx, name, decided, "", record, err)
	}
	decided = rebound
	if len(decided.rebound) != 0 {
		check = s.reviewAdmission(ctx, decided, nil)
	}
	opened, err := s.bind(ctx, name, decided)
	if err != nil {
		return nil, s.unregistered(ctx, name, decided, opened.created, record, err)
	}
	defer opened.material.clear()
	if err := s.proveBindings(ctx, name, decided, opened.material); err != nil {
		return nil, s.unregistered(ctx, name, decided, opened.created, record, err)
	}
	if decided.fresh && decided.verb == reconciliation.Apply {
		if err := s.proveDistinctMachineKeys(ctx, name, decided, opened.material); err != nil {
			return nil, s.unregistered(ctx, name, decided, opened.created, record, err)
		}
	}
	var result *OperationResult
	var completion removalCompletion
	var unreleased error
	var kept []string
	var keptErr error
	err = s.mutateAdmitted(ctx, name, check, func(tx Transaction) error {
		result, err = s.run(ctx, tx, decided, opened, record)
		if decided.fresh && decided.verb == reconciliation.Apply && record.outcome == registered {
			kept, keptErr = lineageBindings(recordingContext(ctx), s.store(tx), record.operation)
		}
		// The state a completed removal's record left is captured here, after
		// finish wrote it, because the pristine publication re-proves exactly
		// that once the releases are done. What it gives back is what its
		// transition releases and the binding this invocation reopened. A
		// removal whose record reads done owes both even once the invocation
		// is interrupted, so they run under the recording boundary.
		if completedRemoval(decided, result) && !decided.staged() {
			completion, unreleased = captureRemoval(recordingContext(ctx), s.store(tx), result.Receipt.Operation, opened.ledger.released())
		}
		return err
	})
	switch record.outcome {
	case notRegistered:
		return nil, s.unregistered(ctx, name, decided, opened.created, record, err)
	case possiblyRegistered:
		// The index may name the operation, so it may own this binding and its
		// running evidence for its whole lifetime: every later attempt reopens
		// the one and needs the other. Both stay, and nothing is collected.
		return result, err
	}
	collect := decided.fresh && !decided.staged()
	// A completed removal no longer needs the material its apply bound, even
	// when a log fault it latched makes the invocation report a failure. Its
	// receipt stays done whether or not everything it owned was given back.
	if completedRemoval(decided, result) && !decided.staged() {
		if unreleased == nil {
			unreleased = s.completeRemoval(ctx, name, completion)
		}
		if unreleased != nil {
			err, collect = withCause(err, incompleteRemoval(name, unreleased)), false
		}
	}
	if collect && keptErr == nil {
		s.collect(ctx, name, held, joinBindings(opened.ledger.released(), kept...))
	}
	return result, err
}

type bound struct {
	created    string
	ledger     bindingLedger
	unreopened []string
	material   stepMaterial
}

// bind binds a fresh apply's Secrets and reopens each step's presenting binding.
func (s engine) bind(ctx context.Context, name string, decided operationPlan) (bound, error) {
	held := bound{material: stepMaterial{opened: map[string]map[string]secrets.Material{}, capabilities: s.capabilities}}
	if decided.fresh && decided.verb == reconciliation.Apply && decided.reopen == "" && len(decided.binding.secrets) != 0 {
		distinct, kept, err := s.bindDistinct(decided)
		if err != nil {
			return held, err
		}
		result, err := s.binder.Bind(ctx, custody.BindRequest{ContextName: name, Names: decided.binding.secrets, Distinct: distinct, Kept: kept})
		if err != nil {
			return held, err
		}
		held.created = result.ID
	}
	held.ledger = s.ledger(decided, held.created)
	held.material.base, held.material.steps = held.ledger.base, held.ledger.steps
	if failed, err := s.reopenEach(ctx, name, held.ledger.Reopen, held.material); err != nil {
		held.material.clear()
		held.material = stepMaterial{}
		if slices.Contains(held.ledger.Strict, failed) {
			err = s.unreopenable(ctx, name, decided, failed, err)
		}
		return held, err
	}
	for _, binding := range held.ledger.Lenient {
		if _, err := s.reopenEach(ctx, name, []string{binding}, held.material); err != nil {
			if ctx.Err() != nil {
				held.material.clear()
				held.material = stepMaterial{}
				return held, err
			}
			held.unreopened = append(held.unreopened, binding)
		}
	}
	return held, nil
}

func clearMaterial(material map[string]secrets.Material) {
	for _, value := range material {
		value.Clear()
	}
}

func logBindingEvents(ctx context.Context, logging *logBoundary, log *operationstore.Log, decided operationPlan, opened bound) error {
	for _, rebound := range decided.rebound {
		if err := logging.append(ctx, log, rebound.record()); err != nil {
			return err
		}
	}
	for _, binding := range opened.unreopened {
		if err := logging.append(ctx, log, operationstore.LogRecord{Event: "binding-unreopened",
			Detail: "Secret binding " + binding + " could not be reopened, so the steps it presents read no material at removal"}); err != nil {
			return err
		}
	}
	return nil
}

// run joins every adapter before releasing its execution scope and transaction.
func (s engine) run(ctx context.Context, tx Transaction, decided operationPlan, opened bound, record *registering) (*OperationResult, error) {
	material := opened.material
	if err := s.admitApplyView(ctx, tx, decided); err != nil {
		return nil, err
	}
	if s.options.BeginInvocation != nil {
		var release func()
		ctx, release = s.options.BeginInvocation(ctx)
		defer release()
	}
	store := s.store(tx)
	// Admission, registration and attempts share the runtime the operation freezes.
	if decided.fresh && decided.verb == reconciliation.Destroy {
		// Verify the controller host before resolving runtime or probing removal.
		if err := s.verifyRemovalHost(ctx, tx); err != nil {
			return nil, err
		}
	}
	located, err := s.operationRuntime(ctx, tx.Identity().Name, decided)
	if err != nil {
		return nil, err
	}
	gates, deferred, access, err := s.removalStart(ctx, tx, store, located, decided, material)
	if err != nil {
		return nil, err
	}
	decided.deferredSourceProofs, deferred = slices.Sorted(maps.Keys(deferred)), joinDeferred(deferred, access)
	operation, plan, log, err := s.register(s.invocationContext(ctx), tx, store, decided, opened, record, located)
	if err != nil {
		return nil, err
	}
	ctx = s.invocationContext(ctx)
	result := &OperationResult{Context: tx.Identity(), Verb: string(operation.Verb), KeepGoing: s.command.keepGoing, Scope: decided.scope()}
	// A log fault requests cancellation of the work in flight, never of the
	// records that settle it, which are written under the recording boundary.
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	logging := newLogBoundary(store, operation.ID, cancel)
	defer func() { logging.close(ctx, log) }()
	states, err := store.BlockStates(ctx, operation.ID, plan)
	if err != nil {
		return result, err
	}
	result.Steps = steps(plan, states)
	// A continuation restored its operation log as it registered; a fresh
	// operation opens its own, which exists only once it is registered.
	if log == nil {
		if log, err = logging.open(ctx, operationstore.OperationLogPath(operation.ID)); err != nil {
			return result, err
		}
	}
	if err := logBindingEvents(ctx, logging, log, decided, opened); err != nil {
		return result, err
	}
	// The location is named before the first effect, because its whole purpose
	// is to be followed while the work runs.
	result.LogLocation = store.LogDirectory(operation.ID)
	run := invocation{
		gates: gates, phases: decided.phases, deferredSource: deferred, tx: tx, store: store, approved: located, boundary: logging,
		operation: operation, plan: plan, edges: decided.executionProof.edges, material: material, unregistered: frozenUnregistered(decided.plan), floor: decided.floor(), clusterStarts: &sync.Map{},
		readiness: applyReadiness(operation.Verb),
	}
	var refusal error
	if operation.Verb == reconciliation.Apply {
		run.effects, _ = reachableEffects(decided.plan, decided.states, decided.selection)
		refusal = s.checkApplyStart(work, run, states)
	}
	boundary := true
	var cause error
	if refusal == nil {
		run.power, refusal = s.openPowerSessions(work, run, decided, states, log)
	}
	if refusal == nil {
		if s.options.Progress != nil && result.LogLocation != "" {
			s.options.Progress.ReportLogLocation(ctx, LogLocation{Path: result.LogLocation, Context: result.Context.Name, Operation: operation.ID})
		}
		boundary, cause = s.convergeHeld(ctx, work, run, decided, states, result)
	} else {
		for _, state := range states {
			if state == reconciliation.BlockRunning {
				boundary = false
				break
			}
		}
	}
	logging.close(ctx, log)
	final, terminal := s.finish(recordingContext(ctx), tx, store, operation, plan, decided.selection, reconciliation.Pause(boundary), logging.faulted(), result)
	terminal = doneRemains(recordingContext(ctx), store, decided, final, terminal)
	if result.KeepGoing && operation.Verb == reconciliation.Destroy && len(result.Blocks) != 0 && result.Receipt.State != string(reconciliation.OperationDone) {
		result.RetiringWithHosts = pendingRetirements(plan, decided.phases, states)
	}
	err = withCause(logging.err(), withCause(cause, terminal))
	for _, block := range plan.Blocks {
		err = withCause(deferred[block.ID], err)
	}
	if refusal != nil {
		err = beside(refusal, err)
	}
	return final, err
}

func (s engine) convergeHeld(ctx, work context.Context, run invocation, decided operationPlan, states reconciliation.BlockStates, result *OperationResult) (bool, error) {
	boundary, cause := s.converge(work, run, decided.phases, states, decided.selection, result)
	if left := s.closeSessions(ctx, run); left != nil {
		cause = withCause(cause, left)
	}
	result.Warnings = slices.Concat(result.Warnings, run.power.takenWarnings(), s.startedRemovalWarnings(decided))
	return boundary, cause
}
