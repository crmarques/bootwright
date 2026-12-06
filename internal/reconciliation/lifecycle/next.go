package lifecycle

import (
	"context"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func (s engine) nextCommand(name string, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, selection reconciliation.Selection) string {
	if nextAction(operation, frozen, states) == "none" {
		return ""
	}
	if operation.Verb == reconciliation.Apply && !selection.Empty() && operation.State != reconciliation.OperationPaused {
		return selectedContinuation(name, frozen, states, selection)
	}
	command := continuationCommand(name, operation, frozen, states)
	if command != "" && operation.Verb == reconciliation.Apply {
		command = s.preparationRetry(name, command)
	}
	return command
}

func selectedContinuation(name string, frozen reconciliation.Plan, states reconciliation.BlockStates, selection reconciliation.Selection) string {
	bound, _ := selection.Bind(frozen)
	return contextCommand(name, string(reconciliation.Apply), invocationFlags(stagedFloor{}, selection, authorizing(authorizationPlan(frozen, states, bound)))...)
}

func remainingSteps(frozen reconciliation.Plan, states reconciliation.BlockStates) *RemainingSteps {
	remaining := RemainingSteps{Stages: []string{}}
	for _, block := range frozen.Blocks {
		if states.Of(block.ID) == reconciliation.BlockDone {
			continue
		}
		remaining.Count++
		if !slices.Contains(remaining.Stages, string(block.Stage)) {
			remaining.Stages = append(remaining.Stages, string(block.Stage))
		}
	}
	return &remaining
}

func invokedSelection(ctx context.Context, store OperationStore, operation operationstore.Operation) reconciliation.Selection {
	if operation.Verb != reconciliation.Apply || operation.State == reconciliation.OperationPaused || operation.State == reconciliation.OperationDone {
		return reconciliation.Selection{}
	}
	receipts, err := store.ApplyInvocations(ctx)
	if err != nil {
		return reconciliation.Selection{}
	}
	for _, receipt := range slices.Backward(receipts) {
		if receipt.Sequence != operation.ApplyInvocation && !slices.Contains(receipt.Continued, operation.ID) {
			continue
		}
		if receipt.Outcome == operationstore.InvocationSucceeded || receipt.Outcome == operationstore.InvocationPaused {
			return reconciliation.Selection{}
		}
		return reconciliation.Selection{Stages: receipt.Stages, Until: receipt.Until, Clusters: receipt.Clusters, Machines: receipt.Machines}
	}
	return reconciliation.Selection{}
}

func (s engine) statusNext(ctx context.Context, view View, store OperationStore, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) string {
	return s.nextCommand(view.Identity().Name, operation, frozen, states, invokedSelection(ctx, store, operation))
}
