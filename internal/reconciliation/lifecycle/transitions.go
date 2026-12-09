package lifecycle

import (
	"maps"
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

func standingOf(operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) standing {
	return standing{
		held: true, verb: operation.Verb, state: decidedState(operation, frozen, states), pending: pendingRemains(frozen, states),
		unknown: slices.ContainsFunc(frozen.Blocks, func(block reconciliation.Block) bool { return unproved(states.Of(block.ID)) }),
	}
}

func (held standing) missingRemovalRecords() bool {
	return held.verb == reconciliation.Destroy && held.state == reconciliation.OperationDone && held.pending
}

// decidedState takes a running block no live invocation holds as unknown, so it resolves first.
func decidedState(operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) reconciliation.OperationState {
	unprovedStates := maps.Clone(states)
	for id, state := range unprovedStates {
		if state == reconciliation.BlockRunning {
			unprovedStates[id] = reconciliation.BlockUnknown
		}
	}
	return observedState(operation, frozen, unprovedStates)
}

// observedState keeps a stored done or due finalization and the pause; block precedence gives the rest.
func observedState(operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) reconciliation.OperationState {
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

type transitionRule struct {
	id      string
	kind    transitionKind
	matches func(reconciliation.Verb, standing) bool
}

// The first matching rule decides the base transition. Its caller checks the
// record, authorizations and scope before admitting that transition.
var transitionRules = [...]transitionRule{
	{"empty-destroy", transitionSettle, func(requested reconciliation.Verb, held standing) bool {
		return !held.held && requested == reconciliation.Destroy
	}},
	{"empty-start", transitionFresh, func(_ reconciliation.Verb, held standing) bool {
		return !held.held
	}},
	{"finish-settled-blocks", transitionFinalize, func(requested reconciliation.Verb, held standing) bool {
		return !held.pending && (held.finalizing || held.verb == requested && slices.Contains([]reconciliation.OperationState{
			reconciliation.OperationRunning, reconciliation.OperationUnknown, reconciliation.OperationFailed,
		}, held.state))
	}},
	{"replace-with-removal", transitionReplaceRemoval, func(requested reconciliation.Verb, held standing) bool {
		return requested == reconciliation.Destroy && replaces(held.verb, held.state)
	}},
	{"unfinished-other-verb", transitionRefuse, func(requested reconciliation.Verb, held standing) bool {
		return held.state != reconciliation.OperationDone && held.verb != requested
	}},
	{"unfinished-unproved", transitionResolve, func(_ reconciliation.Verb, held standing) bool {
		return held.state != reconciliation.OperationDone && held.unknown
	}},
	{"unfinished-continuation", transitionContinue, func(_ reconciliation.Verb, held standing) bool {
		return held.state != reconciliation.OperationDone
	}},
	{"inconsistent-finished-removal", transitionRefuse, func(_ reconciliation.Verb, held standing) bool {
		return held.missingRemovalRecords()
	}},
	{"add-to-apply", transitionAdd, func(requested reconciliation.Verb, held standing) bool {
		return held.verb == reconciliation.Apply && requested == reconciliation.Apply && held.additive
	}},
	{"repeat-completed", transitionSettle, func(requested reconciliation.Verb, held standing) bool {
		return held.verb == requested
	}},
	{"start-other-verb", transitionFresh, func(_ reconciliation.Verb, _ standing) bool { return true }},
}

func classify(requested reconciliation.Verb, held standing) transitionKind {
	return matchingTransition(requested, held).kind
}

func matchingTransition(requested reconciliation.Verb, held standing) transitionRule {
	for _, rule := range transitionRules {
		if rule.matches(requested, held) {
			return rule
		}
	}
	return transitionRule{kind: transitionRefuse}
}

func replaces(verb reconciliation.Verb, state reconciliation.OperationState) bool {
	return verb == reconciliation.Apply && state != reconciliation.OperationDone ||
		verb == reconciliation.Destroy && state == reconciliation.OperationFailed
}
