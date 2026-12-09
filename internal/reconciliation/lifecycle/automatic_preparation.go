package lifecycle

import (
	"context"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (d PreparationDefinition) admitsCommand(command string) bool {
	return command == d.Command || command == string(reconciliation.Apply) && d.Automatic != nil
}

func (s Service) automaticPreparation(ctx context.Context, name string, selection reconciliation.Selection, preview bool) (*reconciliation.PreparationScope, bool, error) {
	if len(s.options.Preparations) == 0 {
		return nil, false, nil
	}
	var scope *reconciliation.PreparationScope
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		if !preview {
			if err := checkMutationLease(ctx, view); err != nil {
				return err
			}
		}
		store := s.store(view)
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		if index.Current != "" {
			operation, err := store.ReadOperation(ctx, index.Current)
			if err != nil {
				return err
			}
			if operation.State != reconciliation.OperationDone {
				frozen, err := store.ReadPlan(ctx, operation.ID)
				if err != nil {
					return err
				}
				if operation.Verb == reconciliation.Apply && frozen.Preparation != nil && (preview || frozen.Preparation.Command == string(reconciliation.Apply)) {
					scope = frozen.Preparation
				}
				return nil
			}
		}
		scope, _, err = s.automaticScope(ctx, view, selection)
		return err
	})
	if err != nil || scope == nil {
		return nil, false, err
	}
	if selection.Until != "" {
		return nil, false, applyUntilBeforePreparation.Fail("the add-on boundary cannot be planned before preparation completes", "run "+contextCommand(name, "apply")+" to complete preparation and review the resolved installation plan before selecting --until")
	}
	prepared, err := s.admitPreparation(*scope)
	return prepared, err == nil, err
}

func (s Service) automaticScope(ctx context.Context, view View, selection reconciliation.Selection) (*reconciliation.PreparationScope, []string, error) {
	state, err := s.compile(ctx, view)
	if err != nil {
		return nil, nil, err
	}
	controller, err := controllerMachine(state)
	if err != nil {
		return nil, nil, err
	}
	input := s.planInput(view, state, controller, nil)
	members := clusterMachineOwners(state.Effective())
	var scope *reconciliation.PreparationScope
	var outside []string
	for _, definition := range s.options.Preparations {
		if definition.Automatic == nil {
			continue
		}
		targets, err := definition.Automatic(ctx, input, selection)
		if err != nil {
			return nil, nil, err
		}
		if len(targets) == 0 {
			continue
		}
		if scope != nil {
			return nil, nil, engineRequestDefect.Fail("multiple preparations compete for the next apply phase", "run each owner's explicit preparation command")
		}
		targets = slices.Clone(targets)
		slices.Sort(targets)
		if selection.Targeted() {
			outside = outsideOf(slices.Compact(targets), selection, members)
		}
		scope = &reconciliation.PreparationScope{Kind: definition.Kind, Command: string(reconciliation.Apply), PreparePrerequisites: true,
			Targets: slices.DeleteFunc(slices.Compact(targets), func(target string) bool { return slices.Contains(outside, target) })}
	}
	if scope != nil && len(scope.Targets) == 0 {
		return nil, outside, nil
	}
	return scope, outside, nil
}

func outsideOf(targets []string, selection reconciliation.Selection, members map[string][]string) []string {
	var outside []string
	for _, target := range targets {
		if !slices.Contains(selection.Machines, target) && !slices.ContainsFunc(members[target], func(owner string) bool { return slices.Contains(selection.Clusters, owner) }) {
			outside = append(outside, target)
		}
	}
	return outside
}

func (s engine) pendable(ctx context.Context, view View, state *compilation.State, selection reconciliation.Selection, every bool, owned []reconciliation.BlockDefinition) ([]string, error) {
	if len(s.options.Preparations) == 0 || !every && !selection.Targeted() {
		return nil, nil
	}
	controller, err := controllerMachine(state)
	if err != nil {
		return nil, err
	}
	return s.pendableIn(ctx, s.planInput(view, state, controller, nil), selection, owned)
}

func (s Service) pendableIn(ctx context.Context, input PlanInput, selection reconciliation.Selection, owned []reconciliation.BlockDefinition) ([]string, error) {
	members := clusterMachineOwners(input.State.Effective())
	var pendable []string
	for _, definition := range s.options.Preparations {
		if definition.Automatic == nil {
			continue
		}
		targets, err := definition.Automatic(ctx, input, selection)
		if err != nil {
			return nil, err
		}
		pendable = append(pendable, outsideOf(targets, selection, members)...)
	}
	pendable = slices.DeleteFunc(pendable, func(machine string) bool {
		return slices.ContainsFunc(owned, func(block reconciliation.BlockDefinition) bool {
			return block.Kind == string(api.Machine) && block.Object == machine
		})
	})
	slices.Sort(pendable)
	return slices.Compact(pendable), nil
}

func (s engine) applyPrepared(ctx context.Context, request ApplyRequest, selection reconciliation.Selection, scope *reconciliation.PreparationScope) (*OperationResult, error) {
	if s.options.BeginPrompts != nil {
		var end func()
		ctx, end = s.options.BeginPrompts(ctx)
		defer end()
	}
	prepared, automatic := scope, false
	if prepared == nil {
		var err error
		if prepared, automatic, err = s.automaticPreparation(ctx, request.ContextName, selection, false); err != nil {
			return nil, err
		}
	}
	continueToInstall := s.command.expectPlan == "" && automatic && selection.Stages.Selects(reconciliation.StageMachines)
	s.deferSettledJournal = continueToInstall
	result, err := s.mutate(ctx, reconciliation.Apply, request.ContextName, selection, request.Authorizations, request.SkipConfirmation, request.Unattended, request.SSH.Borrowed(), prepared)
	if err != nil || !continueToInstall || result == nil || result.Recovered == RecoveredBeforeStart || result.Receipt.State != string(reconciliation.OperationDone) {
		return result, err
	}
	installation := engine{Service: s.Service, command: s.command.afterPreparation(result.Receipt.Operation), journal: s.journal, removals: s.removals}
	next, err := installation.mutate(ctx, reconciliation.Apply, request.ContextName, selection, request.Authorizations, request.SkipConfirmation, request.Unattended, request.SSH.Borrowed(), nil)
	if next == nil && err != nil {
		return result, err
	}
	return next, err
}
