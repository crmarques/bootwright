package reconciliation

// AuthorizationDataLoss is the only token a plan may consume. A block that
// consumes it destroys data the operator must acknowledge before registration.
const AuthorizationDataLoss = "data-loss"

func ValidAuthorization(token string) bool { return token == AuthorizationDataLoss }

type OperationState string

const (
	OperationRunning OperationState = "running"
	OperationPaused  OperationState = "paused"
	OperationFailed  OperationState = "failed"
	OperationUnknown OperationState = "unknown"
	OperationDone    OperationState = "done"
)

type BlockState string

const (
	BlockPending BlockState = "pending"
	BlockRunning BlockState = "running"
	BlockFailed  BlockState = "failed"
	BlockUnknown BlockState = "unknown"
	BlockDone    BlockState = "done"
)

type EffectState string

const (
	EffectNoEffect     EffectState = "no-effect"
	EffectPartial      EffectState = "partial"
	EffectCompleted    EffectState = "completed"
	EffectInconclusive EffectState = "inconclusive"
	EffectUnknown      EffectState = "unknown"
)

// Outcome is what a capability proves about one attempt. A direct apply or
// destroy reporting no effect is a typed failure, never success, so the
// capability contract has no success value that leaves the target untouched.
type Outcome string

const (
	OutcomeChanged   Outcome = "changed"
	OutcomeUnchanged Outcome = "unchanged"
	OutcomeFailed    Outcome = "failed"
	OutcomeCanceled  Outcome = "canceled"
	OutcomeUnknown   Outcome = "unknown"
	OutcomeAbandoned Outcome = "abandoned"
)

func (o Outcome) Settled() bool { return o == OutcomeChanged || o == OutcomeUnchanged }

func ValidOperationState(value OperationState) bool {
	switch value {
	case OperationRunning, OperationPaused, OperationFailed, OperationUnknown, OperationDone:
		return true
	}
	return false
}

func ValidBlockState(value BlockState) bool {
	switch value {
	case BlockPending, BlockRunning, BlockFailed, BlockUnknown, BlockDone:
		return true
	}
	return false
}

func ValidEffectState(value EffectState) bool {
	switch value {
	case EffectNoEffect, EffectPartial, EffectCompleted, EffectInconclusive, EffectUnknown:
		return true
	}
	return false
}

func ValidOutcome(value Outcome) bool {
	switch value {
	case OutcomeChanged, OutcomeUnchanged, OutcomeFailed, OutcomeCanceled, OutcomeUnknown, OutcomeAbandoned:
		return true
	}
	return false
}

// AttemptTransition maps one reported outcome to the durable effect and block
// states it justifies. Only positive evidence reaches completed or no-effect.
func AttemptTransition(outcome Outcome) (EffectState, BlockState, error) {
	switch outcome {
	case OutcomeChanged, OutcomeUnchanged:
		return EffectCompleted, BlockDone, nil
	case OutcomeAbandoned:
		return EffectNoEffect, BlockDone, nil
	case OutcomeFailed:
		return EffectUnknown, BlockFailed, nil
	case OutcomeCanceled, OutcomeUnknown:
		return EffectUnknown, BlockUnknown, nil
	}
	return "", "", stateError("lifecycle attempt outcome is not recognized")
}

func RenewalTransition() (Outcome, EffectState, BlockState) {
	return OutcomeFailed, EffectNoEffect, BlockPending
}

// ResolutionTransition applies the resolution table: only durable positive
// evidence moves an unknown attempt. Positive absence and a positive partial
// realization are both failures, because each names a target the capability
// may converge; only an observation that proves neither stays unknown. The
// operation state follows from its blocks under NextOperationState.
func ResolutionTransition(observed EffectState) (EffectState, BlockState, error) {
	switch observed {
	case EffectCompleted:
		return EffectCompleted, BlockDone, nil
	case EffectNoEffect:
		return EffectNoEffect, BlockFailed, nil
	case EffectPartial:
		return EffectPartial, BlockFailed, nil
	case EffectInconclusive:
		return EffectInconclusive, BlockFailed, nil
	case EffectUnknown:
		return EffectUnknown, BlockUnknown, nil
	}
	return "", "", stateError("lifecycle resolution evidence is not recognized")
}

func UnreadResolution() (EffectState, BlockState, Outcome) {
	return EffectUnknown, BlockFailed, OutcomeFailed
}

func RecordedResolution(effect EffectState, outcome Outcome) (EffectState, BlockState, error) {
	if unread, state, failed := UnreadResolution(); effect == unread && outcome == failed {
		return unread, state, nil
	}
	return ResolutionTransition(effect)
}

// ResolutionOutcome is the outcome a resolution records beside the effect it
// resolved. A completed effect records the outcome its capability proves it
// had, and changed when it proves neither, because the attempt it completed
// may have changed the target; an effect a retry must converge records failed,
// and an unproved one unknown, whatever the capability said.
func ResolutionOutcome(resolved EffectState, proved Outcome) Outcome {
	switch resolved {
	case EffectCompleted:
		if proved == OutcomeChanged || proved == OutcomeUnchanged {
			return proved
		}
		return OutcomeChanged
	case EffectNoEffect, EffectPartial, EffectInconclusive:
		return OutcomeFailed
	}
	return OutcomeUnknown
}

// Pause is whether an execution stopped cleanly at a boundary, the one pause fact no block record holds.
type Pause bool

const (
	NotPaused        Pause = false
	PausedAtBoundary Pause = true
)

// NextOperationState derives the operation from its blocks. An unknown block
// dominates, because nothing may start while one effect remains unproved. A
// pause holds only while no block is running, an effect no record proves.
func NextOperationState(states []BlockState, pause Pause) (OperationState, error) {
	done, unknown, failed, running := 0, false, false, false
	for _, state := range states {
		if !ValidBlockState(state) {
			return "", stateError("lifecycle block state is not recognized")
		}
		switch state {
		case BlockDone:
			done++
		case BlockUnknown:
			unknown = true
		case BlockFailed:
			failed = true
		case BlockRunning:
			running = true
		}
	}
	switch {
	case unknown:
		return OperationUnknown, nil
	case failed:
		return OperationFailed, nil
	case done == len(states):
		return OperationDone, nil
	case pause == PausedAtBoundary && !running:
		return OperationPaused, nil
	}
	return OperationRunning, nil
}

func stateError(message string) error {
	return recordsStateUnrecognized.Fail(message, "")
}

func planError(message string) error {
	return recordsPlanInvalid.Fail(message, "")
}
