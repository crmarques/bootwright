package lifecycle

import (
	"context"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type executionProof struct {
	proved  bool
	refusal error
	// takesBack says a fresh removal replaces the operation, by the state its block records give.
	takesBack bool
	edges     *reconciliation.Plan
}

func (p executionProof) ordered(plan reconciliation.Plan) reconciliation.Plan {
	if p.edges == nil || !slices.EqualFunc(p.edges.Blocks, plan.Blocks, func(merged, frozen reconciliation.Block) bool { return merged.ID == frozen.ID }) {
		return plan
	}
	return *p.edges
}

func (s Service) otherBuild(operation operationstore.Operation) bool {
	current := s.options.Executable
	return operation.AutomationDigest != s.automation.CatalogDigest() || !operationstore.SameBinary(operation.Executable, current)
}

func (s Service) proveExecution(ctx context.Context, view View, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) executionProof {
	proof := s.provedExecution(ctx, view, operation, frozen, states)
	proof.takesBack = supersedable(operation, frozen, states)
	return proof
}

func (s Service) provedExecution(ctx context.Context, view View, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) executionProof {
	if err := s.proveContracts(frozen, operation.Contracts); err != nil {
		return executionProof{refusal: engineOtherBuild.Fail(contractMessage(err), remediationFor(view, operation, s.canTakeBack(ctx, operation, frozen, states)))}
	}
	// Removal strictly reads every frozen request through its owning capability.
	// For a continued destroy it also proves the saved authorization and inverse.
	fresh := frozen
	var err error
	if operation.Verb == reconciliation.Destroy {
		if _, err = proveContinued(ctx, s.capabilities, s.proveEffects, s.proveKeptContracts, s.store(view), frozen, s.computePhases(frozen), operation); err != nil {
			return executionProof{refusal: err}
		}
		fresh, err = s.removalOf(ctx, frozen, operation.Executable, frozenInputs(frozen))
	} else {
		for _, block := range frozen.Blocks {
			capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
			if !ok {
				err = engineOtherBuild.Fail("this executable provides no "+block.Implementation+" to read block "+block.ID, removeWith(operation.Executable))
				break
			}
			_, why := capability.Removal(ctx, block)
			if why == nil {
				_, why = capability.Facts(block)
			}
			if why != nil {
				err = unreadable(block, operation.Executable, why)
				break
			}
		}
	}
	if ctx.Err() != nil {
		return executionProof{refusal: ctx.Err()}
	}
	if err != nil {
		if s.canTakeBack(ctx, operation, frozen, states) {
			err = engineOtherBuild.Fail(firstMessage(err), remediationFor(view, operation, true))
		}
		return executionProof{refusal: err}
	}
	if operation.Verb == reconciliation.Apply {
		fresh = s.freshApply(ctx, view, operation, frozen)
	}
	delta := reconciliation.Compare(frozen, fresh)
	if index := slices.IndexFunc(delta, requestChange); index >= 0 {
		if operation.Verb == reconciliation.Apply {
			return executionProof{proved: true}
		}
		return executionProof{refusal: engineOtherBuild.Fail("this executable would remove block "+delta[index].Block+" differently from its frozen removal", remediationFor(view, operation, false))}
	}
	return s.mergedContinuation(view, operation, frozen, fresh, states)
}

func requestChange(change reconciliation.BlockChange) bool {
	return reconciliation.Delta{change}.RequestChanged()
}

func (s Service) freshApply(ctx context.Context, view View, operation operationstore.Operation, frozen reconciliation.Plan) reconciliation.Plan {
	if frozen.Preparation != nil || !s.otherBuild(operation) || inputDrift(view, operation) != "" {
		return frozen
	}
	state, err := s.compile(ctx, view)
	if err == nil {
		err = s.refuseUnsupported(state, nil)
	}
	if err != nil {
		return frozen
	}
	fresh, _, err := s.serving(command{}).planFrom(ctx, view, state, nil, nil)
	if err != nil {
		return frozen
	}
	return fresh
}

func (s Service) mergedContinuation(view View, operation operationstore.Operation, frozen, fresh reconciliation.Plan, states reconciliation.BlockStates) executionProof {
	admission := admitChange(frozen, changeOwnership{states: states}, fresh, desiredstate.FieldDelta{}, changeContinuation)
	if len(admission.unclaimed) != 0 {
		return executionProof{refusal: engineEdgesMoved.Fail(movedEdges(admission.unclaimed[0], states), remediationFor(view, operation, false))}
	}
	if len(admission.claims) == 0 {
		return executionProof{proved: true}
	}
	merged, cycle := reconciliation.MergedEdges(frozen, fresh, func(id string) bool { return states.Of(id) == reconciliation.BlockPending })
	if len(cycle) != 0 {
		return executionProof{refusal: engineEdgesMoved.Fail("this executable's order, merged with the order the operation froze, makes a cycle: "+strings.Join(cycle, " after "), remediationFor(view, operation, false))}
	}
	if operation.Verb != reconciliation.Apply {
		return executionProof{proved: true, edges: &merged}
	}
	merged, err := s.withMergedColumns(frozen, merged)
	if err != nil {
		return executionProof{refusal: err}
	}
	return executionProof{proved: true, edges: &merged}
}

func movedEdges(change reconciliation.BlockChange, states reconciliation.BlockStates) string {
	for _, edge := range change.Edges {
		switch edge.Kind {
		case reconciliation.EdgeDependency:
			for _, id := range edge.Added {
				if states.Of(id) != reconciliation.BlockDone {
					return "this executable orders the step " + change.Block + ", which this operation started, after the step " + id + ", which has not completed"
				}
			}
		case reconciliation.EdgeExclusive:
			if len(edge.Added) != 0 {
				return "this executable gives the step " + change.Block + " the exclusive key " + edge.Added[0] + ", which the order this operation froze does not hold"
			}
			return "this executable changes the exclusive edges of the step " + change.Block
		default:
			return "this executable changes the " + string(edge.Kind) + " edges of the step " + change.Block
		}
	}
	return "this executable orders the step " + change.Block + " differently"
}

func (s Service) canTakeBack(ctx context.Context, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) bool {
	if !supersedable(operation, frozen, states) {
		return false
	}
	owned, startedNothing := reconciliation.RemainingSubset(frozen, states), false
	if operation.Verb == reconciliation.Apply {
		owned, startedNothing = reconciliation.OwnedSubset(frozen, states), mayHaveStartedNothing(operation)
	}
	if len(owned.Blocks) == 0 && !startedNothing {
		return false
	}
	if s.proveContracts(owned, operation.Contracts) != nil {
		return false
	}
	_, err := s.removalOf(ctx, owned, operation.Executable, removalInputs{})
	return err == nil
}

func otherBuildRemediation(view View, operation operationstore.Operation, takesBack bool) string {
	return remediationFor(view, operation, takesBack)
}

func remediationFor(view View, operation operationstore.Operation, takeBack bool) string {
	registered := registeredWith(operation.Executable)
	if takeBack {
		return takeBackUnder(view.Identity().Name, "this executable") + ", or install " + registered + ", which registered it"
	}
	return "install " + registered + ", which registered this operation, and run bootwright install"
}
