package lifecycle

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strconv"
	"sync"
	"syscall"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// recordingContext lets a canceled attempt publish its proved outcome.
// A missing outcome leaves the block running until observation resolves it.
func recordingContext(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }

// attempt runs one block: it allocates and records the attempt before the
// first side effect, executes it inside the controller's private runtime, then
// records the durable outcome its evidence justifies. A required-log failure
// is the boundary's to report, so it is never this block's cause.
//
// Until its running record is durable it has performed nothing, so an attempt
// that cannot start reports nothing recorded and the block keeps the state it had: a
// pending block stays pending and a failed one it would have retried stays
// failed, exactly as their records still say.
func (s engine) attempt(ctx context.Context, run invocation, block reconciliation.Block, retired map[string]bool, position, total int, warn func([]operationstore.Warning)) (reconciliation.BlockState, bool, error) {
	if run.operation.Verb == reconciliation.Destroy && block.Relaxation == Abandon {
		return s.abandonAttempt(ctx, run, block, position, total)
	}
	if settled := declaredBasis(block); run.operation.Verb == reconciliation.Destroy && settled != "" {
		return s.declaredAttempt(ctx, run, block, settled, position, total)
	}
	if reconciliation.IsStopGate(block.BlockDefinition) {
		return s.gateAttempt(ctx, run, block, position, total)
	}
	return s.runAttempt(ctx, run, block, retired, position, total, warn)
}

func (s engine) runAttempt(ctx context.Context, run invocation, block reconciliation.Block, retired map[string]bool, position, total int, warn func([]operationstore.Warning)) (reconciliation.BlockState, bool, error) {
	if run.effects != nil && !run.effects[block.ID] && (block.ProofWindow == nil || !run.effects[block.ProofWindow.Dependent]) {
		return "", false, engineRequestDefect.Fail("block "+block.ID+" is outside the reviewed apply effects", "review the current apply preview and repeat")
	}
	tx, store, boundary, operation, plan := run.tx, run.store, run.boundary, run.operation, run.plan
	capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
	if !ok {
		return "", false, engineOtherBuild.Fail("this executable does not offer the implementation this block froze", "")
	}
	proved, err := provedDependencies(ctx, store, operation, plan, block)
	if err != nil {
		return "", false, err
	}
	applyProved, preparations, err := s.ownedApplyRecords(ctx, store, operation, block.ID)
	if err != nil {
		return "", false, err
	}
	reread, err := s.readyRereads(ctx, run, block, proved)
	if err != nil {
		return "", false, err
	}
	release, err := admitAttempt(ctx, tx, store, operation, plan, block.ID, false)
	if err != nil {
		return "", false, err
	}
	defer release()
	if operation.Verb == reconciliation.Destroy {
		if err := reproveRelease(ctx, tx, block.Kind, block.Object); err != nil {
			return "", false, err
		}
	}
	number, err := s.startAttempt(ctx, run, block, proved...)
	if err != nil {
		return "", false, err
	}
	logPath, err := operationstore.AttemptLogPath(operation.ID, block.ID, number, 0)
	if err != nil {
		return reconciliation.BlockPending, true, err
	}
	recording := recordingContext(ctx)
	log, err := boundary.open(ctx, logPath)
	if err != nil {
		// The effect never ran, but an attempt proves no absence: the
		// required-log failure leaves it unknown until an observation.
		return reconciliation.BlockUnknown, true, store.CompleteAttempt(recording, operation.ID, block.ID, number,
			reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, reconciliation.BlockUnknown, nil)
	}
	defer boundary.close(ctx, log)
	s.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Status: "running", Position: position, Total: total})
	warnings := &warningCollector{}
	result, runErr := s.invoke(ctx, run, block, invokeRecords{proved: proved, applyProved: applyProved, preparations: preparations, log: log, attempt: number}, position, total, func(inner context.Context, execution Execution) (Result, error) {
		if operation.Verb == reconciliation.Destroy {
			execution.RetiredWithHosts = retired[block.ID]
			if result, settled, err := s.proveAndReread(inner, run, capability, execution, reread); settled {
				return result, err
			}
			if err := s.keepBeforeRemoval(inner, tx, boundary, log, capability, execution); err != nil {
				return Result{Outcome: reconciliation.OutcomeFailed}, err
			}
			execution.Warn = warnings.collect
			return s.removeBlanking(inner, run, capability, execution)
		}
		execution.Warn = warnings.collect
		if operation.Verb == reconciliation.Update {
			return updateLeaves(inner, capability, execution)
		}
		return s.applyAdmitted(inner, plan, capability, execution, operation)
	})
	runErr = stageReading(runErr, block, operation.Verb, tx.Identity().Name)
	renewed, settled, runErr := s.renewal(ctx, run, block, number, log, runErr)
	if renewed {
		return s.reported(ctx, block, settled, position, total), true, runErr
	}
	outcome := result.Outcome
	if !reconciliation.ValidOutcome(outcome) || outcome == reconciliation.OutcomeAbandoned {
		outcome = reconciliation.OutcomeUnknown
	}
	outcome = joinedOutcome(outcome, runErr)
	if runErr != nil && errors.Is(runErr, context.Canceled) {
		outcome = reconciliation.OutcomeCanceled
	}
	outcome, runErr = acceptedReceipt(capability, block, operation.Verb, outcome, &result, runErr)
	// What the attempt produced is in custody before its record says done.
	outcome, runErr = s.capturedAttempt(ctx, tx, boundary, log, operation.Verb, block, outcome, result.Produced, runErr)
	outcome, failure := logOutcome(ctx, boundary, log, block.ID, outcome, runErr)
	effect, state, err := reconciliation.AttemptTransition(outcome)
	if err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	warned := warnings.reported()
	if err := completeAttempt(recording, store, operation.ID, block.ID, number, outcome, effect, state, result.Evidence, failure, warned); err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	if warn != nil && len(warned) != 0 {
		warn(warned)
	}
	s.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Status: string(state), Position: position, Total: total})
	return s.servedHere(run, block, state), true, runErr
}

type retryHeld struct {
	block      string
	unreadable bool
}

func (held retryHeld) Error() string {
	if held.unreadable {
		return "the retry of the block " + held.block + " waits: the records of its observation cannot be read"
	}
	return "the retry of the block " + held.block + " waits for an observation of it that completes"
}

func (held retryHeld) stop(block, command string) error {
	reason := "no observation of it completed after a removal recorded its effect unread"
	if held.unreadable {
		reason = "the store could not read the records of its observation"
	}
	return engineOutcomeUnknown.Fail("the outcome of "+block+" is still unknown: "+reason, "repeat "+command+" to observe it again")
}

// startAttempt rechecks observation and dependency gates before recording an attempt.
func (s Service) startAttempt(ctx context.Context, run invocation, block reconciliation.Block, proved ...BlockEvidence) (int, error) {
	if retryUnobserved(ctx, run.store, run.operation, block) {
		_, unreadable := retryWaiting(ctx, run.store, run.operation, block)
		return 0, retryHeld{block: block.ID, unreadable: unreadable}
	}
	if err := startAdmitted(ctx, run, block); err != nil {
		return 0, err
	}
	if err := s.claimProved(ctx, run.tx, run.plan, block, proved); err != nil {
		return 0, err
	}
	return run.store.StartAttempt(ctx, run.operation.ID, block.ID, s.ranUnder(block))
}

func startAdmitted(ctx context.Context, run invocation, block reconciliation.Block) error {
	if run.deferredSource[block.ID] != nil {
		return engineDependencyUnsettled.Fail("the attempt of the block "+block.ID+" was refused: it waits on a source this invocation deferred, so it performed no effect", "")
	}
	states := reconciliation.BlockStates{}
	for _, id := range append([]string{block.ID}, block.Dependencies...) {
		if _, frozen := run.plan.Block(id); !frozen && id != block.ID {
			continue
		}
		record, err := run.store.Block(ctx, run.operation.ID, id)
		if err != nil {
			return err
		}
		states[id] = record.State
	}
	refusal := reconciliation.AdmitStart(run.plan, states, block)
	switch {
	case refusal.WaitsOn != "":
		return engineDependencyUnsettled.Fail("the attempt of the block "+block.ID+" was refused: its frozen dependency "+refusal.WaitsOn+" is "+string(refusal.State)+", not done, so it performed no effect", "")
	case refusal != (reconciliation.StartRefusal{}):
		return engineDependencyUnsettled.Fail("the attempt of the block "+block.ID+" was refused: the block is "+string(refusal.State)+", neither pending nor failed, so it performed no effect", "")
	}
	return prerequisitesAdmitted(ctx, run, block)
}

func prerequisitesAdmitted(ctx context.Context, run invocation, block reconciliation.Block) error {
	if run.operation.Verb != reconciliation.Apply || len(block.Prerequisites) == 0 {
		return nil
	}
	chain, err := lineageOf(ctx, run.store, lineageMember{operation: run.operation, plan: run.plan})
	if err != nil {
		return err
	}
	held := chain.owners()
	for _, id := range block.Prerequisites {
		owner, _, found := held.of(id)
		if !found {
			return applyPrerequisiteLost.Fail("no apply of the lineage of "+run.operation.ID+" holds the prerequisite "+id, "")
		}
		record, err := run.store.Block(ctx, owner.operation.ID, id)
		if err != nil {
			return err
		}
		if record.State != reconciliation.BlockDone {
			return engineDependencyUnsettled.Fail("the attempt of the block "+block.ID+" was refused: its frozen prerequisite "+id+" of apply "+owner.operation.ID+" is "+string(record.State)+", not done, so it performed no effect", "")
		}
	}
	return nil
}

// retryUnobserved reports whether an apply's block waits on an observation:
// its last resolution is the row a fresh removal declared without proving the
// apply's effect (OD33), an observation that never completed, one that
// recorded another state than its block holds, or one that cannot be read.
// Only a removal's reading of an apply writes that row; a destroy never waits.
func retryUnobserved(ctx context.Context, store OperationStore, operation operationstore.Operation, block reconciliation.Block) bool {
	held, _ := retryWaiting(ctx, store, operation, block)
	return held
}

func retryWaiting(ctx context.Context, store OperationStore, operation operationstore.Operation, block reconciliation.Block) (held, unreadable bool) {
	if operation.Verb != reconciliation.Apply {
		return false, false
	}
	record, err := store.Block(recordingContext(ctx), operation.ID, block.ID)
	if err != nil || record.Attempts < 1 {
		return err != nil, err != nil
	}
	last, found, err := store.LastResolution(recordingContext(ctx), operation.ID, block.ID, record.Attempts)
	if err != nil || !found {
		return err != nil, err != nil
	}
	_, state, err := reconciliation.RecordedResolution(last.Effect, last.Outcome)
	if err != nil {
		return true, false
	}
	renewed := state == reconciliation.BlockDone && record.State == reconciliation.BlockPending && renewedProof(block, state, record.State, renewedBy(ctx, store, operation.ID, block))
	return last.Phase != "observed" || state != record.State && !renewed ||
		last.Removal && last.Outcome == reconciliation.OutcomeFailed && last.Effect == reconciliation.EffectUnknown, false
}

func acceptedReceipt(capability Capability, block reconciliation.Block, verb reconciliation.Verb, outcome reconciliation.Outcome, result *Result, runErr error) (reconciliation.Outcome, error) {
	if !outcome.Settled() {
		return outcome, runErr
	}
	err := capability.ValidateEvidence(block, verb, result.Evidence)
	if err == nil {
		return outcome, runErr
	}
	rejected := errors.Join(engineEvidenceRejected.Fail("block "+block.ID+" reported "+string(outcome)+" with evidence its capability does not accept: "+rejectedReason(err), ""), runErr)
	if verb == reconciliation.Apply && (len(result.Produced) != 0 || producesMaterial(capability, block)) {
		return reconciliation.OutcomeUnknown, rejected
	}
	return reconciliation.OutcomeFailed, rejected
}

func producesMaterial(capability Capability, block reconciliation.Block) bool {
	outputs, err := outputsOf(capability, block)
	return err != nil || len(outputs) != 0
}

func acceptedObservation(capability Capability, block reconciliation.Block, verb reconciliation.Verb, observation Observation, err error) Observation {
	if err != nil || observation.Effect != reconciliation.EffectCompleted {
		return observation
	}
	rejected := capability.ValidateEvidence(block, verb, observation.Evidence)
	if rejected == nil {
		return observation
	}
	ClearProduced(observation.Produced)
	observation.Effect, observation.Produced = reconciliation.EffectUnknown, nil
	observation.Unknown = Undecodable(block.Kind+"/"+block.Object, rejected)
	return observation
}

func rejectedReason(err error) string {
	if found := diagnostics.Of(err); len(found) != 0 {
		return found[0].Message
	}
	return err.Error()
}

func joinedOutcome(outcome reconciliation.Outcome, err error) reconciliation.Outcome {
	if outcome == reconciliation.OutcomeFailed && diagnostics.Unproved(err) {
		return reconciliation.OutcomeUnknown
	}
	return outcome
}

// abandonAttempt records a step the operator left in place without its
// adapter, its runtime or any read of its target, so it contacts nothing and
// removes nothing.
func (s Service) abandonAttempt(ctx context.Context, run invocation, block reconciliation.Block, position, total int) (reconciliation.BlockState, bool, error) {
	tx, store, boundary, operation, plan := run.tx, run.store, run.boundary, run.operation, run.plan
	release, err := admitAttempt(ctx, tx, store, operation, plan, block.ID, false)
	if err != nil {
		return "", false, err
	}
	defer release()
	number, err := s.startAttempt(ctx, run, block)
	if err != nil {
		return "", false, err
	}
	logPath, err := operationstore.AttemptLogPath(operation.ID, block.ID, number, 0)
	if err != nil {
		return reconciliation.BlockPending, true, err
	}
	recording := recordingContext(ctx)
	log, err := boundary.open(ctx, logPath)
	if err != nil {
		return reconciliation.BlockUnknown, true, store.CompleteAttempt(recording, operation.ID, block.ID, number,
			reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, reconciliation.BlockUnknown, nil)
	}
	defer boundary.close(ctx, log)
	s.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Status: "running", Position: position, Total: total})
	_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "outcome", Block: block.ID, Detail: string(reconciliation.OutcomeAbandoned)})
	effect, state, err := reconciliation.AttemptTransition(reconciliation.OutcomeAbandoned)
	if err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	if err := store.CompleteAttempt(recording, operation.ID, block.ID, number, reconciliation.OutcomeAbandoned, effect, state, nil); err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	s.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Status: string(state), Position: position, Total: total})
	return state, true, nil
}

func completeAttempt(ctx context.Context, store OperationStore, id, block string, number int, outcome reconciliation.Outcome, effect reconciliation.EffectState, state reconciliation.BlockState, evidence json.RawMessage, failure *operationstore.ObservationFailure, warned []operationstore.Warning) error {
	if failure != nil {
		return store.CompleteAttemptWithFailure(ctx, id, block, number, outcome, effect, state, evidence, failure)
	}
	return store.CompleteAttempt(ctx, id, block, number, outcome, effect, state, evidence, warned...)
}

// A typed failure proves less than completion: an attempt whose log failed before its outcome was logged records it unknown.
func logOutcome(ctx context.Context, boundary *logBoundary, log *operationstore.Log, block string, outcome reconciliation.Outcome, runErr error) (reconciliation.Outcome, *operationstore.ObservationFailure) {
	var failure *operationstore.ObservationFailure
	if !outcome.Settled() {
		failure = observationFailure(runErr)
	}
	if failure != nil {
		_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "cause", Block: block, Detail: failure.Code + ": " + failure.Message})
	}
	_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "outcome", Block: block, Detail: string(outcome)})
	if log.Failed() && outcome == reconciliation.OutcomeFailed {
		outcome = reconciliation.OutcomeUnknown
	}
	return outcome, failure
}

func (s Service) applyAdmitted(ctx context.Context, plan reconciliation.Plan, capability Capability, execution Execution, operation operationstore.Operation) (Result, error) {
	if err := s.attemptAdmissions(ctx, plan, execution.Block); err != nil {
		return Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	return capability.Apply(ctx, execution)
}

func admitAttempt(ctx context.Context, tx Transaction, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, block string, removal bool) (func(), error) {
	release, err := store.AdmitAttempt(ctx, operation, plan, block, removal)
	reported := diagnostics.Of(err)
	if err == nil || !operationstore.IntoTheReserve(err) || len(reported) != 1 {
		return release, err
	}
	if operation.Verb == reconciliation.Apply && !removal {
		return nil, onlyExit{remedied(reported[0],
			"remove what the context owns with bootwright destroy --context "+tx.Identity().Name+", which is this apply's only way on")}
	}
	return nil, remedied(reported[0], deletionExit(tx))
}

type onlyExit struct{ error }

func (e onlyExit) Unwrap() error { return e.error }

func (s Service) startResolution(ctx context.Context, tx Transaction, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, block reconciliation.Block, attempt int, removal bool) (int, string, func(), error) {
	release, err := admitAttempt(ctx, tx, store, operation, plan, block.ID, removal)
	if err != nil {
		return 0, "", nil, err
	}
	number, err := store.StartResolution(ctx, operation.ID, block.ID, attempt, s.ranUnder(block), removal)
	if err != nil {
		release()
		return 0, "", nil, err
	}
	logPath, err := operationstore.AttemptLogPath(operation.ID, block.ID, attempt, number)
	if err != nil {
		release()
		return 0, "", nil, err
	}
	return number, logPath, release, nil
}

// ranUnder is the build this executable runs a block under, with the block's frozen content digest.
func (s Service) ranUnder(block reconciliation.Block) operationstore.Build {
	return operationstore.Build{
		AutomationDigest: s.automation.CatalogDigest(),
		ContentDigest:    block.ContentDigest,
		Executable:       s.options.Executable,
	}
}

// resolveUnknown opens a resolution record and log before observing the frozen
// request. A fresh destroy can resolve unknown apply through either its original
// forward proof (D123) or its matching inverse (D119). Both record against the
// original block. An unresolved block reports the command for another observation.
func (s Service) rollForward(ctx context.Context, run invocation, block reconciliation.Block, position, total int, retry bool) (reconciliation.BlockState, bool, error) {
	state, rolled, err := run.store.RollForward(recordingContext(ctx), run.operation.ID, block.ID)
	if err != nil || !rolled || state == reconciliation.BlockUnknown {
		return "", false, err
	}
	s.report(ctx, resolvedProgress(block, state, retry, position, total))
	return state, true, nil
}

func (s engine) resolveUnknown(ctx context.Context, run invocation, block reconciliation.Block, position, total int, reading removalReading, command string, retry bool) (reconciliation.BlockState, bool, error) {
	tx, store, boundary, operation, plan := run.tx, run.store, run.boundary, run.operation, run.plan
	removal := reading.plan != nil
	capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
	if !ok {
		return "", false, engineOtherBuild.Fail(
			"this executable cannot observe the implementation this block froze",
			"")
	}
	observed, verb, err := observedAs(tx.Identity().Name, operation, block, reading.plan)
	if err != nil {
		return "", false, err
	}
	applyProved, preparations, err := s.ownedApplyRecords(ctx, store, operation, block.ID)
	if err != nil {
		return "", false, err
	}
	attemptNumber, err := store.LastAttempt(ctx, operation.ID, block.ID)
	if err != nil {
		return "", false, err
	}
	number, logPath, release, err := s.startResolution(ctx, tx, store, operation, plan, block, attemptNumber, removal)
	if err != nil {
		return "", false, err
	}
	defer release()
	recording := recordingContext(ctx)
	log, err := boundary.open(ctx, logPath)
	if err != nil {
		return "", false, nil
	}
	defer boundary.close(ctx, log)
	s.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Detail: "resolving the unknown outcome from live evidence", Status: "running", Position: position, Total: total})
	explanation := unexplained
	read := func(target reconciliation.Block, as reconciliation.Verb) (Observation, error) {
		explanation = unexplained
		var observation Observation
		_, runErr := s.invoke(ctx, run, target, invokeRecords{applyProved: applyProved, preparations: preparations, log: log, attempt: attemptNumber, resolution: number, relaxations: reading.relaxations()}, position, total, func(inner context.Context, execution Execution) (Result, error) {
			observe := observerFor(capability, as)
			if as == reconciliation.Destroy {
				observe = s.removalObserver(run, capability)
				execution.RetiredWithHosts = reading.retired[target.ID]
				if err := s.removalResolutionExecution(inner, run, &execution, target.ID); err != nil {
					return Result{Outcome: reconciliation.OutcomeUnknown}, err
				}
			}
			var err error
			observation, explanation, err = s.observeForReport(inner, store, operation, capability, execution, as, observe)
			return Result{Outcome: reconciliation.OutcomeUnknown}, err
		})
		return observation, stageReading(runErr, target, as, tx.Identity().Name)
	}
	observation, byRemoval, declared, runErr := unknownReading(ctx, boundary, log, operation.Verb, block, observed, verb, removal, read)
	effect, unread := s.replayResolution(ctx, store, operation, block, capability, attemptNumber, observation, runErr, byRemoval || declared, declared, observed)
	effect, explanation = s.residue(ctx, boundary, log, operation, block, capability, attemptNumber, observation, effect, unread, explanation)
	resolvedEffect, state, err := reconciliation.ResolutionTransition(effect)
	if err != nil {
		ClearProduced(observation.Produced)
		return reconciliation.BlockUnknown, true, err
	}
	// Positive evidence still settles this transition after a log failure.
	logObservationFailures(ctx, boundary, log, block, runErr)
	recorded := observationFailure(runErr)
	// Capture produced material before marking the block done. A custody
	// failure keeps it unknown and leaves the observation diagnosis intact.
	captured := s.capture(ctx, tx, boundary, log, operation.Verb, block, state, observation.Produced)
	if captured != nil {
		resolvedEffect, state = reconciliation.EffectUnknown, reconciliation.BlockUnknown
	}
	_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "resolution", Block: block.ID, Detail: string(resolvedEffect)})
	resolvedEffect, state, outcome := unreadOr(unread, resolvedEffect, state, reconciliation.ResolutionOutcome(resolvedEffect, observation.Outcome))
	if err := store.CompleteResolution(recording, operation.ID, block.ID, attemptNumber, number, outcome, resolvedEffect, state, observation.Evidence, recorded); err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	s.report(ctx, resolvedProgress(block, state, retry, position, total))
	switch {
	case state == reconciliation.BlockDone:
		return state, true, nil
	case captured != nil:
		return state, true, captured
	// An observation that never ran carries the reason it could not, and that
	// reason is actionable where the unresolved diagnosis is not: it names a
	// target the operator can restore rather than one already reachable. An
	// undiagnosed failure says nothing more than the unresolved diagnosis.
	case runErr != nil && (recorded != nil || ctx.Err() != nil):
		return state, true, runErr
	// The removal's check proved the block this context's own or absent, and
	// the removal takes it back next, so the apply's remedies do not apply.
	case removal && state == reconciliation.BlockFailed:
		return state, true, nil
	case resolvedEffect == reconciliation.EffectNoEffect:
		return state, true, engineResolvedUnperformed.Fail(
			"the frozen effect was never performed",
			s.resolutionRemedy(tx.Identity().Name, operation.Verb, plan, run.selection, false))
	case resolvedEffect == reconciliation.EffectPartial || resolvedEffect == reconciliation.EffectInconclusive:
		return state, true, engineResolvedPartial.Fail(retriedEffect[resolvedEffect], s.resolutionRemedy(tx.Identity().Name, operation.Verb, plan, run.selection, true))
	}
	_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "unresolved", Block: block.ID, Detail: explanation.Reason})
	return state, true, unresolvedFailure(block.ID, explanation, command)
}

func (s Service) removalResolutionExecution(ctx context.Context, run invocation, execution *Execution, target string) error {
	execution.MachineStopped = s.machineStopped(run, *execution)
	if run.operation.Verb != reconciliation.Apply {
		return s.proveKeptContract(ctx, run.store, run.operation, execution.Block)
	}
	dependents, err := originalRemovalDependents(ctx, run.store, run.operation, target)
	if err != nil {
		return err
	}
	execution.OriginalRemovalDependents = dependents
	return nil
}

// resolvedProgress keeps the row of a block its resolution left failed running into the retry that follows.
func resolvedProgress(block reconciliation.Block, state reconciliation.BlockState, retry bool, position, total int) ProgressEvent {
	event := ProgressEvent{Block: block.ID, Description: block.Description, Status: string(state), Position: position, Total: total}
	if retry && state == reconciliation.BlockFailed {
		event.Status, event.Detail = "running", "the effect is unfinished; retrying it"
	}
	return event
}

func logObservationFailures(ctx context.Context, boundary *logBoundary, log *operationstore.Log, block reconciliation.Block, err error) {
	for _, reported := range diagnostics.Of(err) {
		_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "observation-failed", Block: block.ID, Detail: reported.Code + ": " + reported.Message})
	}
}

// resolutionReading is the observation a resolution resolves block by, and
// whether that is the removal's own check of observed, read for verb. A fresh
// During removal, observe the apply first and capture any output it proves complete (D123).
// If that does not settle the effect, use the removal's proof (D119).
func resolutionReading(ctx context.Context, boundary *logBoundary, log *operationstore.Log, applied reconciliation.Verb, block, observed reconciliation.Block, verb reconciliation.Verb, removal bool, read func(reconciliation.Block, reconciliation.Verb) (Observation, error)) (Observation, bool, error) {
	if applied == reconciliation.Destroy && verb == reconciliation.Destroy && observed.Relaxation == Abandon {
		return Observation{Effect: reconciliation.EffectNoEffect}, false, nil
	}
	if !removal {
		observation, err := read(observed, verb)
		return observation, false, err
	}
	observation, err := read(block, applied)
	if err == nil && observation.Effect == reconciliation.EffectCompleted {
		return observation, false, nil
	}
	if err == nil && observation.Unknown != nil && observation.Unknown.Kind == UnknownInFlight {
		ClearProduced(observation.Produced)
		observation.Produced = nil
		observation.Effect = reconciliation.EffectUnknown
		return observation, false, nil
	}
	ClearProduced(observation.Produced)
	logObservationFailures(ctx, boundary, log, block, err)
	_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "apply-observation", Block: block.ID, Detail: string(observedEffect(observation, err))})
	if ctx.Err() != nil {
		return Observation{}, true, err
	}
	observation, err = read(observed, verb)
	return observation, true, err
}

// observedAs is the block a resolution reads and the verb it reads it for: the
// block itself, for the verb its operation froze, or, where a fresh removal
// resolves an apply's block, the removal block that takes it back, read for
// the removal.
func observedAs(contextName string, operation operationstore.Operation, block reconciliation.Block, removalPlan *reconciliation.Plan) (reconciliation.Block, reconciliation.Verb, error) {
	if removalPlan == nil {
		return block, operation.Verb, nil
	}
	taken, found := removalPlan.Block(block.ID)
	if !found {
		return reconciliation.Block{}, "", engineRecordsDamaged.Fail(
			"this removal carries no block that takes back "+block.ID, reviewStatus(contextName))
	}
	return taken, reconciliation.Destroy, nil
}

// observedEffect is the effect an observation proves: unknown when it failed
// or reported an effect outside the vocabulary.
func observedEffect(observation Observation, runErr error) reconciliation.EffectState {
	effect := observation.Effect
	if !reconciliation.ValidEffectState(effect) || runErr != nil {
		effect = reconciliation.EffectUnknown
	}
	return effect
}

func (s engine) replayResolution(ctx context.Context, store OperationStore, operation operationstore.Operation, block reconciliation.Block, capability Capability, attempt int, observation Observation, runErr error, removal, declared bool, taken reconciliation.Block) (reconciliation.EffectState, bool) {
	effect, unread := observedEffect(observation, runErr), false
	if removal {
		effect, unread = removalResolution(effect, declared, taken)
	}
	return s.replayEffect(ctx, store, operation, block, capability, attempt, effect), unread
}

func (s Service) residue(ctx context.Context, boundary *logBoundary, log *operationstore.Log, operation operationstore.Operation, block reconciliation.Block, capability Capability,
	attempt int, observation Observation, effect reconciliation.EffectState, unread bool, explanation Unresolved,
) (reconciliation.EffectState, Unresolved) {
	if unread || effect != reconciliation.EffectPartial && effect != reconciliation.EffectInconclusive && effect != reconciliation.EffectNoEffect {
		return effect, explanation
	}
	var running *UnknownCause
	if stopped, subject := s.runStopped(ctx, operation, block, attempt); !stopped {
		running = &UnknownCause{Kind: UnknownInFlight, Subject: subject}
	} else if leases, ok := capability.(RemoteLeaseHolder); ok && leases.RemoteLeases(block) && observation.Unknown != nil && observation.Unknown.Kind == UnknownInFlight {
		running = observation.Unknown
	}
	if running == nil {
		return effect, explanation
	}
	_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "residue-in-flight", Block: block.ID, Detail: running.Unresolved().Reason})
	if observation.Unknown != nil && observation.Unknown.Kind != UnknownInFlight {
		running = observation.Unknown
	}
	return reconciliation.EffectUnknown, running.Unresolved()
}

func (s Service) runStopped(ctx context.Context, operation operationstore.Operation, block reconciliation.Block, attempt int) (bool, string) {
	if s.options.AdapterStopped != nil {
		if stopped, subject := s.options.AdapterStopped(operation.Context, block.ID); !stopped {
			return false, subject
		}
	}
	if s.options.RunStopped != nil {
		return s.options.RunStopped(ctx, operation, block, attempt)
	}
	return s.options.AdapterStopped != nil, "the run of " + block.ID + ", which no proof shows stopped,"
}

func removalResolution(answer reconciliation.EffectState, declared bool, taken reconciliation.Block) (reconciliation.EffectState, bool) {
	switch {
	case declared:
		return reconciliation.EffectUnknown, true
	case answer == reconciliation.EffectCompleted && provesAbsence(taken.Inverse):
		return reconciliation.EffectNoEffect, false
	case answer == reconciliation.EffectCompleted:
		return reconciliation.EffectUnknown, true
	case answer == reconciliation.EffectNoEffect, answer == reconciliation.EffectPartial:
		return reconciliation.EffectPartial, false
	}
	return reconciliation.EffectUnknown, false
}

func provesAbsence(inverse *reconciliation.Inverse) bool {
	switch {
	case inverse == nil:
		return true
	case inverse.Unread || inverse.Basis != "" || len(inverse.LeavesWith) != 0:
		return false
	}
	return !slices.ContainsFunc(inverse.Effects, func(effect reconciliation.LocatedEffect) bool {
		return effect.Disposition.Kind != reconciliation.DispositionRemoved
	})
}

func (s Service) released(run invocation, block reconciliation.Block) bool {
	return run.unregistered[block.Object] && block.Inverse != nil && block.Inverse.Phase == reconciliation.PhasePreStop
}

// invoke runs the capability inside the controller runtime. The approved
// runtime is the operation's own, located once before its first effect.
func (s engine) invoke(ctx context.Context, run invocation, block reconciliation.Block, records invokeRecords, position, total int, call func(context.Context, Execution) (Result, error)) (Result, error) {
	tx, store, boundary, operation, plan := run.tx, run.store, run.boundary, run.operation, run.plan
	log, attempt, resolution := records.log, records.attempt, records.resolution
	view := tx.Controller()
	result := Result{Outcome: reconciliation.OutcomeUnknown}
	// Completion is counted in proved groups, not elapsed time: the adapter reports each group once it settles and the frozen block declares them all.
	settled := map[string]struct{}{}
	target, err := operationstore.AdapterOutputPath(log.Path())
	if err != nil {
		return Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	// Retention is not a precondition of the run: what the adapter prints is recorded beside this attempt whatever it proves, and never changes it.
	output := store.OpenAdapterOutput(ctx, target)
	defer func() {
		_ = output.Close(ctx)
		if bytes, truncated := output.Retained(); bytes > 0 {
			detail := path.Base(target) + ", " + strconv.Itoa(bytes) + " bytes"
			if truncated {
				detail += ", truncated"
			}
			_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "adapter-output", Block: block.ID, Detail: detail})
		}
	}()
	err = s.withPython(ctx, run.approved, func(launch prerequisites.PythonLaunch) error {
		stage := controllerStage(run, block, attempt, resolution)
		// Only an apply's own attempt names its continuation: a destroy's next command depends on what the whole run settles.
		continuation := ""
		var prepare func(context.Context, json.RawMessage) error
		if operation.Verb == reconciliation.Apply && resolution == 0 {
			if run.selection.Empty() {
				name := tx.Identity().Name
				continuation = s.preparationRetry(name, contextCommand(name, string(reconciliation.Apply), authorizing(plan)...))
			} else {
				continuation = selectedContinuation(tx.Identity().Name, plan, nil, run.selection)
			}
		}
		if operation.Verb == reconciliation.Apply && resolution == 0 && attempt > 0 {
			prepare = func(inner context.Context, preparation json.RawMessage) error {
				return store.RecordPreparation(inner, operation.ID, block.ID, attempt, slices.Clone(preparation))
			}
		}
		owner, ownerErr := ownerID(ctx, store, operation, block.ID)
		lent, lendErr := run.material.lendBound(block, consumerOf(operation.Verb, resolution != 0))
		pinned, pinErr := run.material.lendPinned(block, operation.Verb)
		defer clear(pinned)
		if err := cmp.Or(ownerErr, lendErr, pinErr); err != nil {
			clear(lent)
			return err
		}
		defer clear(lent)
		bound, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		execution := Execution{
			Operation: operation.ID, Context: tx.Identity().Name, OwnershipID: tx.Identity().OwnershipID, Incarnation: tx.Identity().Incarnation, Continuation: continuation, Attempt: attempt, Resolution: resolution, Block: block,
			ApplyOperation: owner, ApplyProved: records.applyProved, ApplyPreparations: clonedPreparations(records.preparations), Prepare: prepare, Released: s.released(run, block),
			Launch: launch, Material: lent, Pinned: pinned, Proved: records.proved, Relaxations: records.relaxations, Rollback: s.rollbackFor(operation.Verb, resolution),
			LocateTool: checkedToolLookup(bound, block, func(inner context.Context, tool evidence.InstalledTool) (string, error) {
				return s.locateTool(inner, store, view, tx.Identity().Name, operation, plan, tool)
			}),
			Stage: stage,
			// A failed record latches the boundary, which cancels this run.
			Log: func(inner context.Context, record operationstore.LogRecord) error {
				return boundary.append(inner, log, record)
			},
			Output: output,
			Progress: func(inner context.Context, group, status string, bytes ByteProgress) {
				// Only a group the frozen block declares may advance completion,
				// because the declaration is what the count is measured against.
				if status != "running" && declaresGroup(block, group) {
					settled[group] = struct{}{}
				}
				s.report(inner, ProgressEvent{Block: block.ID, Description: block.Description, Group: group,
					Detail: groupDetail(block, group, bytes), Status: status, Position: position, Total: total,
					Completed: len(settled), Declared: len(block.Groups), Bytes: bytes})
			},
		}
		value, callErr := s.callBlock(ctx, run, execution, call)
		result = value
		return callErr
	})
	return result, err
}

// controllerStage gives a controller-stage block its boundary, by declared stage alone.
func controllerStage(run invocation, block reconciliation.Block, attempt, resolution int) *ControllerStage {
	if block.Stage != reconciliation.StageController {
		return nil
	}
	tx, store, operation := run.tx, run.store, run.operation
	return &ControllerStage{
		Setup:              tx.Controller(),
		ClientArea:         tx.ClientArea,
		SealClientArea:     tx.SealClientArea,
		RetireToolAreas:    tx.RetireToolAreas,
		RetainDependencies: tx.RetainDependencies,
		Prepare: func(inner context.Context, preparation prerequisites.StagePreparation) error {
			if resolution != 0 {
				return engineRequestDefect.Fail("an observation may not authorize a host effect", "")
			}
			encoded, err := json.Marshal(preparation)
			if err != nil {
				return engineRequestDefect.Fail("the attempt before-state cannot be canonically represented", "")
			}
			return store.RecordPreparation(inner, operation.ID, block.ID, attempt, encoded)
		},
	}
}

func (s engine) callBlock(ctx context.Context, run invocation, execution Execution, call func(context.Context, Execution) (Result, error)) (Result, error) {
	if err := s.populateRemovalExecution(ctx, run.store, run.operation, run.plan, &execution); err != nil {
		return Result{Outcome: reconciliation.OutcomeUnknown}, err
	}
	release, lendErr := s.prepareProducedExecution(ctx, run.tx, run.store, run.operation, run.plan, &execution)
	if lendErr != nil {
		return Result{Outcome: reconciliation.OutcomeUnknown}, lendErr
	}
	defer release()
	if run.operation.Verb == reconciliation.Destroy {
		execution.MachineStopped = s.machineStopped(run, execution)
	}
	if !ReadOnlyRun(execution) {
		for _, group := range run.gates.reproofs {
			if !group.ready(execution.Block.ID) {
				continue
			}
			group.once.Do(func() { group.err = s.reproveGate(ctx, run, execution, group) })
			if group.err != nil {
				return Result{Outcome: reconciliation.OutcomeFailed}, group.err
			}
		}
	}
	if ReadOnlyRun(execution) {
		return call(ctx, execution)
	}
	declared := onRows(execution.Block)
	if run.operation.Verb == reconciliation.Apply {
		var err error
		if declared, err = s.applyOnNeeds(run, execution); err != nil {
			return Result{Outcome: reconciliation.OutcomeFailed}, err
		}
	}
	if run.operation.Verb == reconciliation.Destroy {
		if err := s.beforeOff(ctx, run, execution.Block); err != nil {
			return Result{Outcome: reconciliation.OutcomeFailed}, err
		}
	}
	held, err := s.holdOn(ctx, run, execution, declared)
	if err != nil {
		return Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	defer held()
	execution.ReleaseHosts = s.releaseHosts(run, execution.Block)
	if run.operation.Verb == reconciliation.Destroy {
		if err := s.containedRemoval(ctx, run, execution); err != nil {
			return Result{Outcome: reconciliation.OutcomeFailed}, err
		}
	}
	return call(ctx, execution)
}

type invokeRecords struct {
	proved, applyProved []BlockEvidence
	preparations        []json.RawMessage
	log                 *operationstore.Log
	attempt, resolution int
	relaxations         map[string][]string
}

// stageReading names the controller stage command that settles a failure the
// foundation raised on entry, before the stage capability ran, for the calls
// the capability itself reads so: an apply's Apply and Observe. A removal's
// failure keeps its own remedy, because an incomplete destroy refuses every
// apply until it is continued.
func stageReading(err error, block reconciliation.Block, verb reconciliation.Verb, contextName string) error {
	if verb != reconciliation.Apply || block.Stage != reconciliation.StageController {
		return err
	}
	return prerequisites.InStage(err, contextName)
}

// locateTool asks each controller stage block this plan froze, in order, where
// the closure it proved published one executable; the first that locates it
// answers, else the last refusal stands, and a plan without one installed
// nothing to run. The proof is the one each block recorded in the apply whose
// effects this operation runs over, because the stage's removal proves no
// closure, and recovering it from the host's shared sources would move a
// latest client to a release another context retained.
func (s Service) locateTool(ctx context.Context, store recordReader, view prerequisites.StorageView, contextName string, operation operationstore.Operation, plan reconciliation.Plan, tool evidence.InstalledTool) (string, error) {
	stages := controllerStages(plan)
	if len(stages) == 0 {
		held, err := predecessorLineage(ctx, store, operation)
		if err != nil {
			return "", err
		}
		for _, created := range slices.Backward(held.owners().incarnated()) {
			if stages = controllerStages(created); len(stages) != 0 {
				break
			}
		}
	}
	if len(stages) == 0 {
		return "", engineClientNotInstalled.Fail(
			"the "+tool.Executable+" of release "+tool.Version+" is not installed on this controller",
			"run "+contextCommand(contextName, string(reconciliation.Apply), "--stage", string(reconciliation.StageController)))
	}
	var refused error
	for _, stage := range stages {
		path, err := s.locateIn(ctx, store, view, operation, stage, tool)
		if err == nil {
			return path, nil
		}
		refused = err
	}
	return "", refused
}

func (s Service) locateIn(ctx context.Context, store recordReader, view prerequisites.StorageView, operation operationstore.Operation, stage reconciliation.Block, tool evidence.InstalledTool) (string, error) {
	capability, ok := s.capabilities.Resolve(stage.Kind, stage.Implementation)
	locator, locates := capability.(ToolLocator)
	if !ok || !locates {
		return "", engineOtherBuild.Fail(
			"this executable cannot locate the clients the controller stage of this operation installed",
			"")
	}
	applied, err := ownerID(ctx, store, operation, stage.ID)
	if err != nil {
		return "", err
	}
	if err := s.proveOwnedContract(ctx, store, applied, stage); err != nil {
		return "", err
	}
	proved, err := blockEvidence(ctx, store, applied, stage, reconciliation.Apply)
	if err != nil {
		return "", err
	}
	return locator.LocateTool(ctx, view, stage, proved, tool)
}

func controllerStages(plan reconciliation.Plan) []reconciliation.Block {
	var stages []reconciliation.Block
	for _, block := range plan.Blocks {
		if block.Stage == reconciliation.StageController {
			stages = append(stages, block)
		}
	}
	return stages
}

func (s Service) ownedApplyRecords(ctx context.Context, store recordReader, operation operationstore.Operation, block string) ([]BlockEvidence, []json.RawMessage, error) {
	owner, err := ownerID(ctx, store, operation, block)
	if err != nil {
		return nil, nil, err
	}
	return s.applyRecords(ctx, store, owner, block)
}

func (s Service) report(ctx context.Context, event ProgressEvent) {
	if s.options.Progress != nil {
		s.options.Progress.ReportProgress(ctx, event)
	}
}

// groupDescription reads the frozen block's own description of a group, so
// the adapter reports only the stable identity and the plan supplies the prose.
func groupDescription(block reconciliation.Block, id string) string {
	for _, group := range block.Groups {
		if group.ID == id {
			return group.Description
		}
	}
	return id
}

func groupDetail(block reconciliation.Block, id string, bytes ByteProgress) string {
	if bytes.Note != "" {
		return bytes.Note
	}
	return groupDescription(block, id)
}

func ReportToolLog(ctx context.Context, e Execution, location string) {
	if e.Log != nil {
		if err := e.Log(ctx, operationstore.LogRecord{Event: "tool-log", Detail: location}); err != nil {
			return
		}
	}
	if e.Progress != nil {
		e.Progress(ctx, "tool-log", "running", ByteProgress{ToolLog: location})
	}
}

func declaresGroup(block reconciliation.Block, id string) bool {
	return slices.ContainsFunc(block.Groups, func(group reconciliation.Group) bool { return group.ID == id })
}

// publishImpliedEvidence publishes the context mutation evidence the operation state implies.
// The operation record is authoritative; the evidence is what it implies.
func (s Service) publishImpliedEvidence(ctx context.Context, tx Transaction, operation string, verb reconciliation.Verb, state reconciliation.OperationState) error {
	evidence, err := impliedEvidence(verb, state, false)
	if err != nil {
		return err
	}
	return publishEvidence(ctx, tx, operation, evidence)
}

// finish records the operation's terminal state, withdraws the produced
// material and releases the reservations a completed removal no longer owns,
// and assembles the result the CLI renders. A
// log fault this invocation latched is recorded again here, so the operation
// keeps it even when the latch could not write it. A completed removal
// publishes no evidence here: its pristine evidence follows the release of its
// Secret bindings, outside this transaction, so evidence that is not yet
// pristine marks a removal whose finalization did not complete. An operation
// that did not complete also names the exact command its records call for.
func (s engine) finish(ctx context.Context, tx Transaction, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, selection reconciliation.Selection, pause reconciliation.Pause, faulted bool, result *OperationResult) (*OperationResult, error) {
	states, err := store.BlockStates(ctx, operation.ID, plan)
	if err != nil {
		return result, err
	}
	result.Steps = steps(plan, states)
	next, err := reconciliation.NextOperationState(orderedStates(plan, states), pause)
	if err != nil {
		return result, err
	}
	current, err := store.ReadOperation(ctx, operation.ID)
	if err != nil {
		return result, err
	}
	current.State, current.LogFault = next, current.LogFault || faulted
	if err := store.UpdateOperation(ctx, current); err != nil {
		return result, err
	}
	if next == reconciliation.OperationDone && staged(current) {
		if err := s.completeStaged(ctx, tx, store, current); err != nil {
			return result, err
		}
	} else if next == reconciliation.OperationDone && operation.Verb == reconciliation.Destroy {
		if err := s.withdrawFrozen(ctx, tx, plan, nil, nil); err != nil {
			return result, err
		}
		if err := tx.ReleaseReservations(ctx); err != nil {
			return result, err
		}
	} else if operation.Verb != reconciliation.Update {
		if err := s.publishImpliedEvidence(ctx, tx, operation.ID, operation.Verb, next); err != nil {
			return result, err
		}
	}
	name := tx.Identity().Name
	command := s.nextCommand(name, current, plan, states, selection)
	if result.KeepGoing && command != "" {
		command += " --keep-going"
	}
	result.Blocks, err = s.recordedBlockResults(ctx, store, current, plan, states, command)
	if err != nil {
		return result, err
	}
	logs, err := store.LogPaths(ctx, operation.ID, plan)
	if err == nil {
		result.Logs = logs
	}
	result.Receipt = Receipt{Operation: operation.ID, Verb: string(operation.Verb), State: string(next), Next: receiptNext(current, plan, states)}
	if next == reconciliation.OperationDone {
		return result, nil
	}
	result.NextCommand = command
	if next == reconciliation.OperationPaused {
		if operation.Verb == reconciliation.Apply && !selection.Empty() {
			result.Remaining = remainingSteps(plan, states)
		}
		return result, nil
	}
	return result, terminalFailure(name, current, plan, states, command)
}

// terminalFailure reports what an operation that did not complete asks for, as
// the exact command its records call for. An unknown apply names the removal
// beside the resolution, because the removal proves the same effects itself
// and is the road out when the repair is to the automation the operation
// froze. A failed removal is replaced rather than continued, and says so.
func terminalFailure(contextName string, operation operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates, command string) error {
	switch {
	case operation.State == reconciliation.OperationUnknown && operation.Verb == reconciliation.Apply:
		return applyUnresolved.Fail("an effect has an unresolved outcome",
			"resolve it with "+command+", which observes that effect before anything else starts, or take back what it started with "+
				contextCommand(contextName, string(reconciliation.Destroy)))
	case operation.State == reconciliation.OperationUnknown:
		return destroyUnresolved.Fail("an effect has an unresolved outcome", "resolve it with "+command)
	case nextAction(operation, plan, states) == string(reconciliation.Destroy):
		return destroyIncomplete.Fail("the destroy did not complete",
			"repeat "+command+", which replaces it with a fresh removal of what it has not proved gone")
	}
	if operation.Verb == reconciliation.Destroy {
		return destroyIncomplete.Fail("the destroy did not complete", "continue it with "+command)
	}
	return applyIncomplete.Fail("the apply did not complete", "continue it with "+command)
}

// nextAction names what an operation's own records call for, which is nothing
// once it completed. A finished apply admits a later destroy, but naming it
// here would read as an instruction to tear down what just succeeded; the
// verbs a context admits are what `plan` is for. A failed removal holding a
// block not done, an unknown one among them, is replaced by a fresh removal
// rather than continued or resolved, as the destroy decides; one whose blocks
// are all done is finalized, which completes that same removal. In any other
// incomplete operation a block that reads unknown is resolved before anything
// else starts, whatever state the operation records.
func receiptNext(operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) string {
	if trimmed(operation) && !pendingRemains(frozen, states) {
		return string(reconciliation.Apply)
	}
	return nextAction(operation, frozen, states)
}

func (d decider) nextOver(ctx context.Context, view View, store recordReader, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) (string, error) {
	next := receiptNext(operation, frozen, states)
	if next != string(reconciliation.Apply) {
		return next, nil
	}
	if verdict, err := d.restorable(ctx, view, store, operation); err != nil || !verdict.Admitted {
		return string(reconciliation.Destroy), err
	}
	return next, nil
}

func nextAction(operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) string {
	switch classify(operation.Verb, standingOf(operation, frozen, states)) {
	case transitionSettle, transitionRefuse:
		return "none"
	case transitionReplaceRemoval:
		return string(reconciliation.Destroy)
	case transitionResolve:
		return "resolve"
	}
	return "continue-" + string(operation.Verb)
}

func blockResults(plan reconciliation.Plan, states reconciliation.BlockStates) []BlockResult {
	out := make([]BlockResult, 0, len(plan.Blocks))
	for index, block := range plan.Blocks {
		out = append(out, BlockResult{Position: index + 1, ID: block.ID, Description: block.Description, Stage: string(block.Stage), State: string(states.Of(block.ID))})
	}
	return out
}

func waitsFor(blocks []BlockResult, plan reconciliation.Plan) {
	state := map[string]string{}
	for _, block := range blocks {
		state[block.ID] = block.State
	}
	for index := range blocks {
		if blocks[index].State != string(reconciliation.BlockPending) {
			continue
		}
		block, _ := plan.Block(blocks[index].ID)
		for _, other := range plan.Blocks {
			if slices.Contains(block.Dependencies, other.ID) && state[other.ID] != string(reconciliation.BlockDone) {
				blocks[index].WaitsFor = append(blocks[index].WaitsFor, other.ID)
			}
		}
	}
}

// logFault names the context's log directory under the log root, which an
// operator restores, or the log root itself when the store names none.
func logFault(err error, directory string) error {
	if err == nil {
		return nil
	}
	tree := "the context's private log tree under /var/log/bootwright"
	if directory != "" {
		tree = path.Dir(path.Dir(directory))
	}
	return engineLogUnmaintained.Fail(
		"a required private operation log could not be maintained: "+logFaultCause(err)+"; the invocation canceled any step in flight and recorded it unknown, and apply and destroy are refused while "+tree+" is not writable",
		"make "+tree+" writable before repeating the operation")
}

func logFaultCause(err error) string {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return "the write failed for a cause of no known class"
	}
	switch errno {
	case syscall.ENOSPC, syscall.EDQUOT, syscall.EFBIG:
		return "the filesystem had no room (" + errno.Error() + ")"
	case syscall.EROFS:
		return "the filesystem is read-only"
	case syscall.EIO:
		return "the device reported an error (" + errno.Error() + ")"
	}
	return "the filesystem refused the write (" + errno.Error() + ")"
}

var retriedEffect = map[reconciliation.EffectState]string{
	reconciliation.EffectPartial:      "the frozen effect is partly realized and owned by this context",
	reconciliation.EffectInconclusive: "the removal could not tell its postcondition from a target it could not read, so it is retried once, reading the target again first",
}

func (s Service) replayEffect(ctx context.Context, store OperationStore, operation operationstore.Operation, block reconciliation.Block, capability Capability, attempt int, effect reconciliation.EffectState) reconciliation.EffectState {
	if effect == reconciliation.EffectInconclusive && !s.replayable(ctx, store, operation, block, capability, attempt) {
		return reconciliation.EffectUnknown
	}
	return effect
}

func (s Service) replayable(ctx context.Context, store OperationStore, operation operationstore.Operation, block reconciliation.Block, capability Capability, attempt int) bool {
	if block.Inverse == nil || !block.Inverse.ReplaySafe || operation.Verb != reconciliation.Destroy {
		return false
	}
	owner, err := ownerID(ctx, store, operation, block.ID)
	if err != nil || owner == "" {
		return false
	}
	if applied, err := store.Block(ctx, owner, block.ID); err != nil || applied.Attempts < 1 {
		return false
	}
	for number := 1; number <= attempt; number++ {
		if earlier, found, err := store.LastResolution(ctx, operation.ID, block.ID, number); err != nil || found && earlier.Effect == reconciliation.EffectInconclusive {
			return false
		}
	}
	return true
}

func (s Service) claimProved(ctx context.Context, tx Transaction, plan reconciliation.Plan, block reconciliation.Block, proved []BlockEvidence) error {
	for _, evidence := range proved {
		if evidence.State != reconciliation.BlockDone {
			continue
		}
		index := slices.IndexFunc(plan.Blocks, func(candidate reconciliation.Block) bool {
			return slices.Contains(block.Dependencies, candidate.ID) && candidate.Kind == evidence.Kind &&
				candidate.Object == evidence.Object && candidate.Implementation == evidence.Implementation
		})
		capability, ok := s.capabilities.Resolve(evidence.Kind, evidence.Implementation)
		claimer, claims := capability.(ProvingClaimer)
		if index < 0 || !ok || !claims {
			continue
		}
		claim, found, err := claimer.ProvedClaim(tx.Identity().Name, plan.Blocks[index], evidence.Evidence)
		if err != nil {
			return err
		}
		if found {
			if err := tx.Claim(ctx, claim); err != nil {
				return err
			}
		}
	}
	return nil
}

func rereads(ctx context.Context, store OperationStore, operation operationstore.Operation, block reconciliation.Block) (bool, error) {
	if operation.Verb != reconciliation.Destroy {
		return false, nil
	}
	record, err := store.Block(ctx, operation.ID, block.ID)
	if err != nil || record.Attempts < 1 {
		return false, err
	}
	last, found, err := store.LastResolution(ctx, operation.ID, block.ID, record.Attempts)
	return found && last.Effect == reconciliation.EffectInconclusive, err
}

func rereadBeforeRemoval(ctx context.Context, observe func(context.Context, Execution) (Observation, error), execution Execution) (Result, bool, error) {
	observed, err := observe(ctx, execution)
	switch {
	case err == nil && observed.Effect == reconciliation.EffectCompleted:
		return Result{Outcome: reconciliation.OutcomeUnchanged, Evidence: observed.Evidence}, true, nil
	case err == nil && (observed.Effect == reconciliation.EffectNoEffect || observed.Effect == reconciliation.EffectPartial):
		return Result{}, false, nil
	case err == nil:
		err = destroyPostconditionUnknown.Fail("the retried removal read its target again and still could not tell its postcondition, so it performed no effect", "")
	}
	return Result{Outcome: reconciliation.OutcomeUnknown}, true, err
}

type warningCollector struct {
	mutex  sync.Mutex
	warned []operationstore.Warning
}

func (c *warningCollector) collect(_ context.Context, warnings []operationstore.Warning) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.warned = append(c.warned, warnings[:min(len(warnings), operationstore.MaxWarnings-len(c.warned))]...)
}

func (c *warningCollector) reported() []operationstore.Warning {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return slices.Clone(c.warned)
}

func adapterWarning(plan reconciliation.Plan, block reconciliation.Block, warning operationstore.Warning) (diagnostics.Diagnostic, bool) {
	reported := diagnostics.Diagnostic{Severity: "warning", Message: warning.Message,
		Object: &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: block.Kind, Name: block.Object}}
	if !slices.Contains(relayedWarnings, warning.Code) {
		return diagnostics.Diagnostic{}, false
	}
	reported.Code = warning.Code
	if named := warning.Object; named != nil && slices.ContainsFunc(plan.Blocks, func(planned reconciliation.Block) bool {
		return planned.Kind == named.Kind && planned.Object == named.Name
	}) {
		reported.Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: warning.Object.Kind, Name: warning.Object.Name}
	}
	return reported, true
}

func (s Service) recordedBlockResults(ctx context.Context, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates, command string) ([]BlockResult, error) {
	blocks := blockResults(plan, states)
	waitsFor(blocks, plan)
	for i := range blocks {
		record, err := store.Block(ctx, operation.ID, blocks[i].ID)
		if err != nil {
			return nil, err
		}
		blocks[i].Attempts = record.Attempts
		blocks[i].Outcome = blocks[i].State
		if record.Attempts == 0 {
			continue
		}
		attempt, err := store.Attempt(ctx, operation.ID, blocks[i].ID, record.Attempts)
		if err != nil {
			return nil, err
		}
		if failed := attempt.Failure; failed != nil && blocks[i].State != string(reconciliation.BlockDone) {
			blocks[i].Failure = &BlockFailure{Code: failed.Code, Message: failed.Message, Remedy: failed.Remediation}
		}
		resolution, found, err := store.LastResolution(ctx, operation.ID, blocks[i].ID, record.Attempts)
		if err != nil {
			return nil, err
		}
		if found {
			attempt = resolution
		}
		if attempt.Outcome != "" {
			blocks[i].Outcome = string(attempt.Outcome)
		} else {
			blocks[i].Outcome = string(reconciliation.OutcomeUnknown)
		}
	}
	if err := s.explainUnproved(ctx, store, operation, plan, blocks, command); err != nil {
		return nil, err
	}
	return blocks, nil
}

func renewedProof(block reconciliation.Block, settled, recorded reconciliation.BlockState, renewed []string) bool {
	return block.ProofWindow != nil && settled == reconciliation.BlockDone && recorded == reconciliation.BlockPending && slices.Contains(renewed, block.ID)
}

func renewedBy(ctx context.Context, store OperationStore, operation string, block reconciliation.Block) []string {
	if block.ProofWindow == nil {
		return nil
	}
	record, err := store.Block(recordingContext(ctx), operation, block.ProofWindow.Dependent)
	if err != nil || record.Attempts < 1 {
		return nil
	}
	attempt, err := store.Attempt(recordingContext(ctx), operation, block.ProofWindow.Dependent, record.Attempts)
	if err != nil {
		return nil
	}
	return attempt.Renewed
}
