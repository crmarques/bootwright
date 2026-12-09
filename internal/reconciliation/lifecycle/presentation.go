package lifecycle

import (
	"context"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func (s engine) present(ctx context.Context, name string, decided operationPlan) error {
	if s.options.Presenter == nil {
		return engineRequestDefect.Fail("lifecycle plan presentation is not configured", "")
	}
	result, err := s.presentation(ctx, decided)
	if err != nil {
		return err
	}
	result.Context, result.Bound = ContextIdentity{Name: name}, s.concurrency()
	result.Receipt = Receipt{Operation: "none", Verb: string(decided.verb), State: "preview", Next: string(decided.verb)}
	if !decided.fresh {
		result.Receipt.Operation = decided.operation.ID
		result.Receipt.Next = "continue-" + string(decided.verb)
	}
	return s.options.Presenter.PresentLifecyclePlan(ctx, result)
}

// presentation is the plan a transition shows: what apply and destroy present
// before they confirm, and what plan previews of the same transition.
func (s engine) presentation(ctx context.Context, decided operationPlan) (PlanResult, error) {
	result := planPreview(decided.plan, decided.executionProof.ordered(decided.plan), decided.states, decided.selection, s.ThrottleCapacity)
	s.namePlanSites(decided, result.Steps)
	digest, err := decided.plan.Digest()
	if err != nil {
		return PlanResult{}, err
	}
	result.Plan = digest
	result.Verb, result.Warnings = string(decided.verb), append(slices.Clone(decided.binding.warnings), s.removalWarnings(decided.removed())...)
	result.KeepGoing = s.command.keepGoing && decided.verb == reconciliation.Destroy
	if result.KeepGoing && decided.basis.record.Verb == reconciliation.Apply {
		markSourceProofs(result.Steps, decided.basis.blocks, abandonedBlocks(decided.plan))
	}
	result.Continuation = !decided.fresh
	result.Warnings = append(result.Warnings, s.startedRemovalWarnings(decided)...)
	if !decided.fresh {
		result.Warnings = append(result.Warnings, s.unremovableWarnings(decided.removed())...)
	} else if decided.verb == reconciliation.Apply {
		result.External = slices.Clone(decided.binding.external)
	}
	result.AddsTo, result.Restores, result.Scope, result.Widens = decided.predecessor, decided.restores, decided.scope(), decided.widening()
	result.Remains = decided.remains
	result.Releases = slices.Clone(decided.releases)
	if decided.restores != "" {
		result.AddsTo = ""
	}
	powers, err := s.powersOn(decided)
	if err != nil {
		return PlanResult{}, err
	}
	result.PowersOn = powers
	if decided.verb == reconciliation.Destroy && len(decided.takes) > 1 {
		result.TakesBack = slices.Clone(decided.takes)
	}
	// Ordinary removal keeps its pre-registration gate. An online removal's
	// later Machine boundary is re-proved on each continuation that needs it.
	result.PowerOff = s.stopsBeforeRunning(decided)
	if decided.verb == reconciliation.Destroy {
		result.PowerOffAfterOnline, result.StartsKeptOn = s.restartedMachines(decided)
		s.nameStartAccounts(ctx, decided, result.Steps)
	}
	if result.Continuation && !result.Finalizes && decided.operation.ID != "" && s.otherBuild(decided.operation) && decided.executionProof.proved {
		result.AnotherBuild = anotherBuildOf(decided.operation, result.Steps)
	}
	return result, nil
}

func (s engine) restartedMachines(decided operationPlan) ([]string, []string) {
	keptOn := map[string]bool{}
	stage := decided.stage
	if stage == nil && !decided.fresh {
		stage = decided.operation.Stage
	}
	if stage != nil {
		for _, kept := range stage.KeptPower {
			keptOn[kept.Machine] = keptOn[kept.Machine] || kept.Power == operationstore.PoweredOn
		}
	}
	var again, keeps []string
	for _, machine := range powerOffAfterOnline(decided.plan, decided.phases, decided.states) {
		if keptOn[machine] {
			keeps = append(keeps, machine)
		} else {
			again = append(again, machine)
		}
	}
	if s.startsFlow(decided) {
		return again, keeps
	}
	abandoned := frozenLoci(decided.plan)
	for _, machine := range decided.intents {
		if !slices.Contains(abandoned[machine], Abandon) && !slices.Contains(again, machine) {
			again = append(again, machine)
		}
	}
	return again, keeps
}

func (s Service) stopsBeforeRunning(decided operationPlan) []string {
	var stops []string
	if decided.fresh && decided.verb == reconciliation.Destroy {
		stops = s.stopsFirst(decided.plan, decided.phases)
	}
	for _, block := range decided.entry {
		stops = append(stops, block.Object)
	}
	if len(stops) == 0 {
		return nil
	}
	return slices.Compact(slices.Sorted(slices.Values(stops)))
}

func anotherBuildOf(operation operationstore.Operation, steps []PlanStep) *AnotherBuild {
	var running []int
	for index, step := range steps {
		if step.State != string(reconciliation.BlockDone) && step.Selection != StepNotSelected && step.Selection != StepBlocked {
			running = append(running, index+1)
		}
	}
	if len(running) == 0 {
		return nil
	}
	return &AnotherBuild{RegisteredBy: operationstore.BuildIdentity(operation.Executable), Steps: running}
}
