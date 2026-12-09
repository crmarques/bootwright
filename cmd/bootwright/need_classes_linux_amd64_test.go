package main

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Planning checks a capability's needs against the classes it declares, so
// every capability this build composes declares them.
func TestEveryProductionCapabilityDeclaresItsNeedClasses(t *testing.T) {
	t.Parallel()
	for _, bound := range inventoriedCapabilities(t) {
		if _, declares := bound.capability.(lifecycle.NeedDeclarer); !declares {
			t.Errorf("the %s %s capability declares no need classes", bound.kind, bound.implementation)
		}
	}
}

// Planning refuses a capability's identity dependency on another family's
// block, but the engine's own passes run after that check: each still joins
// blocks of two families in some pinned graph.
func TestTheEnginePassesStillJoinFamilies(t *testing.T) {
	t.Parallel()
	joined := map[string]bool{}
	for _, name := range frozenGraphExamples {
		_, planned := frozenGraph(t, name)
		families := map[string]string{}
		for _, definition := range planned.Definitions {
			families[definition.ID] = definition.Family
		}
		for _, edge := range planned.Origins {
			if families[edge.Block] == families[edge.Dependency] {
				continue
			}
			for _, origin := range edge.Origins {
				joined[strings.Fields(origin)[0]] = true
			}
		}
	}
	for _, origin := range []string{lifecycle.OriginEnrollment, lifecycle.OriginProvidedWait, lifecycle.OriginHostReadiness, lifecycle.OriginProducedInput, lifecycle.OriginController} {
		if !joined[origin] {
			t.Errorf("no pinned graph holds an edge of %s between two families", origin)
		}
	}
}
