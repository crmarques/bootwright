package lifecycle

import (
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type unplannedBinding struct {
	bound CapabilityBinding
	err   error
}

// preparationClosure keeps every block the roots wait for in the full graph.
func (s Service) preparationClosure(definitions []reconciliation.BlockDefinition, roots map[string]bool, unplanned []unplannedBinding, external func(reconciliation.ObjectRef) bool, scope *reconciliation.PreparationScope, retry string) ([]reconciliation.BlockDefinition, error) {
	graph := make([]reconciliation.BlockDefinition, len(definitions))
	for index, definition := range definitions {
		definition.Requires, definition.Dependencies = slices.Clone(definition.Requires), slices.Clone(definition.Dependencies)
		definition.Exclusive = slices.Clone(definition.Exclusive)
		graph[index] = definition
	}
	graph = dependOnProvidedUpdates(dependOnEnrollment(graph))
	graph, err := s.dependOnStageTails(graph)
	if err != nil {
		return nil, err
	}
	if graph, err = s.dependOnProducedInputs(graph); err != nil {
		return nil, err
	}
	byID := map[string]reconciliation.BlockDefinition{}
	realized := map[reconciliation.ObjectRef][]string{}
	var controllers []string
	for _, definition := range graph {
		byID[definition.ID] = definition
		realized[reconciliation.ObjectRef{Kind: definition.Kind, Object: definition.Object}] = append(realized[reconciliation.ObjectRef{Kind: definition.Kind, Object: definition.Object}], definition.ID)
		if definition.Family != "" {
			realized[reconciliation.ObjectRef{Kind: definition.Kind, Object: definition.Object, Family: definition.Family}] = append(realized[reconciliation.ObjectRef{Kind: definition.Kind, Object: definition.Object, Family: definition.Family}], definition.ID)
		}
		if definition.Stage == reconciliation.StageController {
			controllers = append(controllers, definition.ID)
		}
	}
	pending := slices.Sorted(func(yield func(string) bool) {
		for id := range roots {
			if !yield(id) {
				return
			}
		}
	})
	kept := map[string]bool{}
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		definition, found := byID[id]
		if kept[id] || !found {
			continue
		}
		kept[id] = true
		pending = append(pending, definition.Dependencies...)
		for _, requirement := range definition.Requires {
			ids, found := realized[reconciliation.ObjectRef{Kind: requirement.Kind, Object: requirement.Object, Family: requirement.Family}]
			if !found && !external(reconciliation.ObjectRef{Kind: requirement.Kind, Object: requirement.Object}) {
				if failed := unplannedFor(unplanned, requirement); failed != nil {
					return nil, unpreparableNeed(scope, definition, requirementOrigin(requirement)+", which cannot be planned before the preparation completes ("+firstMessage(failed.err)+")", retry)
				}
			}
			pending = append(pending, ids...)
		}
		capability, _ := s.capabilities.Resolve(definition.Kind, definition.Implementation)
		if independent, ok := capability.(ControllerIndependent); definition.Stage != reconciliation.StageController && (!ok || !independent.IndependentOfController(definition)) {
			pending = append(pending, controllers...)
		}
	}
	return slices.DeleteFunc(slices.Clone(definitions), func(definition reconciliation.BlockDefinition) bool { return !kept[definition.ID] }), nil
}

func (s Service) awaitsPreparation(scope *reconciliation.PreparationScope, err error) bool {
	definition, _ := s.preparationDefinition(scope.Kind)
	return definition.Awaits != nil && definition.Awaits(err)
}

func unplannedFor(unplanned []unplannedBinding, requirement reconciliation.ObjectRef) *unplannedBinding {
	for index, candidate := range unplanned {
		if candidate.bound.Kind == requirement.Kind && (requirement.Family == "" || requirement.Family == candidate.bound.family()) {
			return &unplanned[index]
		}
	}
	return nil
}

func refuseUnpreparable(plan reconciliation.Plan, definitions []reconciliation.BlockDefinition, scope *reconciliation.PreparationScope, retry string) error {
	for _, block := range plan.Blocks {
		index := slices.IndexFunc(definitions, func(definition reconciliation.BlockDefinition) bool { return definition.ID == block.ID })
		if index < 0 {
			continue
		}
		what := ""
		switch {
		case definitions[index].Family == machine.InstallFamily:
			what = "installs the operating system of"
		case len(definitions[index].Consumes) != 0:
			what = "consumes the data of"
		default:
			continue
		}
		for _, needing := range plan.Blocks {
			if slices.Contains(needing.Dependencies, block.ID) {
				return unpreparableNeed(scope, needing.BlockDefinition, "waits for block "+block.ID+", which "+what+" "+block.Kind+"/"+block.Object+", and a preparation neither installs nor consumes data", retry)
			}
		}
		return prepareRefused.Fail("the preparation of "+strings.Join(scope.Targets, ", ")+" would run block "+block.ID+", which "+what+" "+block.Kind+"/"+block.Object, "prepare other targets, then run "+retry)
	}
	return nil
}

func unpreparableNeed(scope *reconciliation.PreparationScope, needing reconciliation.BlockDefinition, needed, retry string) error {
	return prepareRefused.Fail("the preparation of "+strings.Join(scope.Targets, ", ")+" needs block "+needing.ID+" of "+needing.Kind+"/"+needing.Object+", which "+needed,
		"place "+needing.Kind+"/"+needing.Object+" on the controller Machine or on a Machine that needs no installation, then run "+retry)
}
