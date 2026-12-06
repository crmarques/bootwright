package lifecycle

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func unscoped(scope *reconciliation.PreparationScope, pendable []string) []string {
	if scope != nil {
		return nil
	}
	return slices.Clone(pendable)
}

func admitPending(claimed *claims, shapes []reconciliation.BlockDefinition, state *compilation.State, bound CapabilityBinding, pending []reconciliation.BlockDefinition, members map[string][]string) ([]reconciliation.BlockDefinition, error) {
	claimed.record(bound, pending)
	return admitDefinitions(shapes, state, bound, pending, false, members, nil, false)
}

func (s Service) pendingClosure(definitions, shapes []reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, error) {
	if len(shapes) == 0 {
		return definitions, nil
	}
	cut := map[string]bool{}
	var machines, next []string
	for _, shape := range shapes {
		cut[shape.ID] = true
		next = append(next, shape.ID)
		if shape.Kind == string(api.Machine) && !slices.Contains(machines, shape.Object) {
			machines = append(machines, shape.Object)
		}
	}
	dependants := map[string][]string{}
	for _, definition := range definitions {
		for _, dependency := range definition.Dependencies {
			dependants[dependency] = append(dependants[dependency], definition.ID)
		}
		if cut[definition.ID] {
			continue
		}
		waits, err := s.waitsOnHost(definition, machines)
		if err != nil {
			return nil, err
		}
		if waits {
			cut[definition.ID] = true
			next = append(next, definition.ID)
		}
	}
	for len(next) != 0 {
		id := next[len(next)-1]
		next = next[:len(next)-1]
		for _, dependant := range dependants[id] {
			if !cut[dependant] {
				cut[dependant] = true
				next = append(next, dependant)
			}
		}
	}
	return slices.DeleteFunc(definitions, func(definition reconciliation.BlockDefinition) bool { return cut[definition.ID] }), nil
}

func (s Service) waitsOnHost(definition reconciliation.BlockDefinition, machines []string) (bool, error) {
	if definition.Kind == string(api.Machine) && slices.Contains(machines, definition.Object) {
		return true, nil
	}
	facts, err := s.factsOf(reconciliation.Block{BlockDefinition: definition})
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(facts.Hosts, func(link HostLink) bool { return slices.Contains(machines, link.Machine) }), nil
}
