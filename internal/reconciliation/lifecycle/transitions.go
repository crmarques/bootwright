package lifecycle

import (
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type transitionKind string

const (
	transitionFresh          transitionKind = "fresh"
	transitionContinue       transitionKind = "continue"
	transitionResolve        transitionKind = "resolve"
	transitionFinalize       transitionKind = "finalize"
	transitionReplaceRemoval transitionKind = "replace-removal"
	transitionSettle         transitionKind = "settle"
	transitionAdd            transitionKind = "add"
	transitionRefuse         transitionKind = "refuse"
)

type standing struct {
	finalizing bool
	held       bool
	verb       reconciliation.Verb
	state      reconciliation.OperationState
	pending    bool
	unknown    bool
	additive   bool
}

func standingOf(operation operationstore.Operation, frozen reconciliation.Plan, states map[string]reconciliation.BlockState) standing {
	return standing{
		held: true, verb: operation.Verb, state: observedState(operation, frozen, states), pending: pendingRemains(frozen, states),
		unknown: slices.ContainsFunc(frozen.Blocks, func(block reconciliation.Block) bool { return unproved(states[block.ID]) }),
	}
}

// observedState keeps a stored done or due finalization and the pause; block precedence gives the rest.
func observedState(operation operationstore.Operation, frozen reconciliation.Plan, states map[string]reconciliation.BlockState) reconciliation.OperationState {
	if operation.State == reconciliation.OperationDone || !pendingRemains(frozen, states) {
		return operation.State
	}
	pause := reconciliation.NotPaused
	if operation.State == reconciliation.OperationPaused {
		pause = reconciliation.PausedAtBoundary
	}
	state, err := reconciliation.NextOperationState(orderedStates(frozen, states), pause)
	if err != nil {
		return operation.State
	}
	return state
}

// classify is the state machine's one transition rule, over the verb asked for
// and the standing it meets; a completed operation's finalization also reads the context.
func classify(requested reconciliation.Verb, held standing) transitionKind {
	if !held.held {
		if requested == reconciliation.Destroy {
			return transitionSettle
		}
		return transitionFresh
	}
	incomplete := held.state != reconciliation.OperationDone
	if !held.pending && held.finalizing || !held.pending && held.verb == requested && slices.Contains([]reconciliation.OperationState{
		reconciliation.OperationRunning, reconciliation.OperationUnknown, reconciliation.OperationFailed,
	}, held.state) {
		return transitionFinalize
	}
	switch {
	case requested == reconciliation.Destroy && replaces(held.verb, held.state):
		return transitionReplaceRemoval
	case incomplete && held.verb != requested:
		return transitionRefuse
	case incomplete && held.unknown:
		return transitionResolve
	case incomplete:
		return transitionContinue
	case held.verb == reconciliation.Destroy && held.pending:
		return transitionRefuse
	case held.verb == requested && requested == reconciliation.Apply && held.additive:
		return transitionAdd
	case held.verb == requested:
		return transitionSettle
	}
	return transitionFresh
}

func replaces(verb reconciliation.Verb, state reconciliation.OperationState) bool {
	return verb == reconciliation.Apply && state != reconciliation.OperationDone ||
		verb == reconciliation.Destroy && state == reconciliation.OperationFailed
}
