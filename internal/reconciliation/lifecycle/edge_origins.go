package lifecycle

import (
	"cmp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// EdgeOrigin names why a frozen dependency exists; it is computed, never stored.
type EdgeOrigin struct {
	Block      string
	Dependency string
	Origins    []string
}

const (
	OriginDeclared      = "declared"
	OriginEnrollment    = "engine:enrollment"
	OriginProvidedWait  = "engine:provided-wait"
	OriginStageTail     = "engine:stage-tail"
	OriginProducedInput = "engine:produced-input"
	OriginController    = "engine:controller"
)

func requirementOrigin(requirement reconciliation.ObjectRef) string {
	origin := "requires " + requirement.Kind + "/" + requirement.Object
	if requirement.Family != "" {
		origin += " from " + requirement.Family
	}
	return origin
}

type graphTrace struct {
	origins  map[[2]string][]string
	edges    map[string][]string
	requires map[string][]string
}

func newGraphTrace(definitions []reconciliation.BlockDefinition) *graphTrace {
	trace := &graphTrace{origins: map[[2]string][]string{}, edges: map[string][]string{}, requires: map[string][]string{}}
	for _, definition := range definitions {
		for _, dependency := range definition.Dependencies {
			trace.add(definition.ID, dependency, OriginDeclared)
		}
		for _, requirement := range definition.Requires {
			trace.requires[definition.ID] = append(trace.requires[definition.ID], requirementOrigin(requirement))
		}
	}
	return trace
}

func (t *graphTrace) add(block, dependency, origin string) {
	if t == nil || block == dependency {
		return
	}
	key := [2]string{block, dependency}
	if !slices.Contains(t.origins[key], origin) {
		t.origins[key] = append(t.origins[key], origin)
	}
	if !slices.Contains(t.edges[block], dependency) {
		t.edges[block] = append(t.edges[block], dependency)
	}
}

func (t *graphTrace) passed(origin string, definitions []reconciliation.BlockDefinition) {
	if t == nil {
		return
	}
	for _, definition := range definitions {
		for _, dependency := range definition.Dependencies {
			if !slices.Contains(t.edges[definition.ID], dependency) {
				t.add(definition.ID, dependency, origin)
			}
		}
		for len(t.requires[definition.ID]) < len(definition.Requires) {
			t.requires[definition.ID] = append(t.requires[definition.ID], origin)
		}
	}
}

func (t *graphTrace) resolved(definitions []reconciliation.BlockDefinition) {
	if t == nil {
		return
	}
	realized := map[reconciliation.ObjectRef][]string{}
	for _, definition := range definitions {
		reference := reconciliation.ObjectRef{Kind: definition.Kind, Object: definition.Object}
		realized[reference] = append(realized[reference], definition.ID)
		if definition.Family != "" {
			reference.Family = definition.Family
			realized[reference] = append(realized[reference], definition.ID)
		}
	}
	for _, definition := range definitions {
		for index, requirement := range definition.Requires {
			origin := t.requires[definition.ID][index]
			if origin == OriginEnrollment || origin == OriginProvidedWait {
				origin += " (" + requirementOrigin(requirement) + ")"
			}
			for _, id := range realized[reconciliation.ObjectRef{Kind: requirement.Kind, Object: requirement.Object, Family: requirement.Family}] {
				t.add(definition.ID, id, origin)
			}
		}
	}
}

func (t *graphTrace) of(plan reconciliation.Plan) []EdgeOrigin {
	if t == nil {
		return nil
	}
	var origins []EdgeOrigin
	for _, block := range plan.Blocks {
		for _, dependency := range block.Dependencies {
			origins = append(origins, EdgeOrigin{Block: block.ID, Dependency: dependency, Origins: slices.Clone(t.origins[[2]string{block.ID, dependency}])})
		}
	}
	slices.SortFunc(origins, func(a, b EdgeOrigin) int {
		return cmp.Or(strings.Compare(a.Block, b.Block), strings.Compare(a.Dependency, b.Dependency))
	})
	return origins
}
