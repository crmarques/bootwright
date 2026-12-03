package lifecycle

import (
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type unplannedBinding struct {
	bound CapabilityBinding
	err   error
}

// preparationClosure keeps every block the roots wait for in the full graph.
func (s Service) preparationClosure(definitions []reconciliation.BlockDefinition, roots, owned map[string]bool, unplanned []unplannedBinding, external func(reconciliation.ObjectRef) bool, scope *reconciliation.PreparationScope, retry string) ([]reconciliation.BlockDefinition, error) {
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
	type edge struct{ id, from string }
	var pending []edge
	for _, id := range slices.Sorted(maps.Keys(roots)) {
		pending = append(pending, edge{id: id})
	}
	kept := map[string]bool{}
	for len(pending) != 0 {
		next := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		definition, found := byID[next.id]
		if kept[next.id] || !found {
			continue
		}
		if err := unpreparable(definition, byID[next.from], owned, scope, retry); err != nil {
			return nil, err
		}
		kept[next.id] = true
		follow := func(ids ...string) {
			for _, id := range ids {
				pending = append(pending, edge{id: id, from: next.id})
			}
		}
		follow(definition.Dependencies...)
		for _, requirement := range definition.Requires {
			ids, found := realized[reconciliation.ObjectRef{Kind: requirement.Kind, Object: requirement.Object, Family: requirement.Family}]
			if !found && !external(reconciliation.ObjectRef{Kind: requirement.Kind, Object: requirement.Object}) {
				if failed := unplannedFor(unplanned, requirement); failed != nil {
					return nil, unpreparableNeed(scope, definition, requirementOrigin(requirement)+", which cannot be planned before the preparation completes ("+firstMessage(failed.err)+")", retry)
				}
			}
			follow(ids...)
		}
		capability, _ := s.capabilities.Resolve(definition.Kind, definition.Implementation)
		if independent, ok := capability.(ControllerIndependent); definition.Stage != reconciliation.StageController && (!ok || !independent.IndependentOfController(definition)) {
			follow(controllers...)
		}
	}
	return slices.DeleteFunc(slices.Clone(definitions), func(definition reconciliation.BlockDefinition) bool { return !kept[definition.ID] }), nil
}

func (s Service) awaitsPreparation(scope *reconciliation.PreparationScope, state *compilation.State, err error) bool {
	definition, _ := s.preparationDefinition(scope.Kind)
	return definition.Awaits != nil && definition.Awaits(*scope, state.Effective(), err)
}

func pendingFailure(refusal Refusal) error {
	failure := unsupportedFailure([]Refusal{refusal}).(*diagnostics.Failure)
	if refusal.Pending != "" {
		failure.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: refusal.Pending}
	}
	return failure
}

func unplannedFor(unplanned []unplannedBinding, requirement reconciliation.ObjectRef) *unplannedBinding {
	for index, candidate := range unplanned {
		if candidate.bound.Kind == requirement.Kind && (requirement.Family == "" || requirement.Family == candidate.bound.family()) {
			return &unplanned[index]
		}
	}
	return nil
}

func unpreparable(block, needing reconciliation.BlockDefinition, owned map[string]bool, scope *reconciliation.PreparationScope, retry string) error {
	what := ""
	switch {
	case owned[block.ID] || needing.ID == "":
		return nil
	case block.Family == machine.InstallFamily:
		what = "installs the operating system of"
	case len(block.Consumes) != 0:
		what = "consumes the data of"
	default:
		return nil
	}
	return unpreparableNeed(scope, needing, "waits for block "+block.ID+", which "+what+" "+block.Kind+"/"+block.Object+", and a preparation neither installs nor consumes data", retry)
}

func unpreparableNeed(scope *reconciliation.PreparationScope, needing reconciliation.BlockDefinition, needed, retry string) error {
	return prepareRefused.Fail("the preparation of "+strings.Join(scope.Targets, ", ")+" needs block "+needing.ID+" of "+needing.Kind+"/"+needing.Object+", which "+needed,
		"place "+needing.Kind+"/"+needing.Object+" on the controller Machine or on a Machine that needs no installation, then run "+retry)
}
