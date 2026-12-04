package lifecycle

import (
	"context"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type removalBasis string

const DeclaredSettlement = "settled by declaration: runs no adapter, lends nothing"

const settledByDeclaration removalBasis = reconciliation.BasisDeclared

func DeclaredRemovalDefect(block reconciliation.Block) error {
	return engineRequestDefect.Fail("a declared removal runs no adapter: the engine settles block "+block.ID+" and never calls its capability", "")
}

func declaredBasis(block reconciliation.Block) removalBasis {
	if block.Inverse != nil && block.Inverse.Basis == reconciliation.BasisDeclared {
		return settledByDeclaration
	}
	return ""
}

func (s engine) declaredAttempt(ctx context.Context, run invocation, block reconciliation.Block, settled removalBasis, position, total int) (reconciliation.BlockState, bool, error) {
	if settled != settledByDeclaration {
		return "", false, engineRequestDefect.Fail("block "+block.ID+" names no basis the engine settles", "")
	}
	tx, store, boundary, operation, plan := run.tx, run.store, run.boundary, run.operation, run.plan
	release, err := admitAttempt(ctx, tx, store, operation, plan, block.ID, false)
	if err != nil {
		return "", false, err
	}
	defer release()
	if err := reproveRelease(ctx, tx, block.Kind, block.Object); err != nil {
		return "", false, err
	}
	number, err := store.StartAttempt(ctx, operation.ID, block.ID, s.ranUnder(block))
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
	if err := boundary.append(ctx, log, operationstore.LogRecord{Event: "outcome", Block: block.ID, Detail: string(reconciliation.OutcomeUnchanged)}); err != nil {
		return reconciliation.BlockUnknown, true, store.CompleteAttempt(recording, operation.ID, block.ID, number,
			reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, reconciliation.BlockUnknown, nil)
	}
	effect, state, err := reconciliation.AttemptTransition(reconciliation.OutcomeUnchanged)
	if err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	if err := store.CompleteAttempt(recording, operation.ID, block.ID, number, reconciliation.OutcomeUnchanged, effect, state, nil); err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	s.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Status: string(state), Position: position, Total: total})
	return state, true, nil
}

func declaredReading(ctx context.Context, boundary *logBoundary, log *operationstore.Log, applied reconciliation.Verb, block reconciliation.Block, removal bool, read func(reconciliation.Block, reconciliation.Verb) (Observation, error)) (Observation, bool, error) {
	if !removal {
		return Observation{Effect: reconciliation.EffectCompleted, Outcome: reconciliation.OutcomeUnchanged}, false, nil
	}
	observation, err := read(block, applied)
	if err == nil && observation.Effect == reconciliation.EffectCompleted {
		return observation, false, nil
	}
	ClearProduced(observation.Produced)
	logObservationFailures(ctx, boundary, log, block, err)
	_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "apply-observation", Block: block.ID, Detail: string(observedEffect(observation, err, false))})
	if ctx.Err() != nil {
		return Observation{}, false, err
	}
	return Observation{Effect: reconciliation.EffectUnknown}, true, nil
}

func unknownReading(ctx context.Context, boundary *logBoundary, log *operationstore.Log, applied reconciliation.Verb, block, observed reconciliation.Block, verb reconciliation.Verb, removal, offline bool, read func(reconciliation.Block, reconciliation.Verb) (Observation, error)) (Observation, bool, bool, error) {
	if declaredBasis(observed) != "" && verb == reconciliation.Destroy {
		observation, unread, err := declaredReading(ctx, boundary, log, applied, block, removal, read)
		return observation, false, unread, err
	}
	observation, byRemoval, err := resolutionReading(ctx, boundary, log, applied, block, observed, verb, removal, offline, read)
	return observation, byRemoval, false, err
}

func unreadOr(unread bool, effect reconciliation.EffectState, state reconciliation.BlockState, outcome reconciliation.Outcome) (reconciliation.EffectState, reconciliation.BlockState, reconciliation.Outcome) {
	if unread {
		return reconciliation.UnreadResolution()
	}
	return effect, state, outcome
}
