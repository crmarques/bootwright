//go:build linux && amd64

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Over the frozen HA reference plan each kept-host refusal names the take-back
// the exit search computes, as a dry-run with its step count and impact: the
// machines floor, whose Ceph hosts it would partly delete (B1895), first the
// add-ons floor, whose instances leave their running clusters online (OD62),
// then itself. The add-ons floor, alone or for one cluster, is admitted. A
// refusal no smaller seed resolves names none.
func TestEveryKeptHostRefusalNamesTheComputedExit(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	plan := stagedExitPlan(t, resolver)
	for name, test := range map[string]struct {
		floor    reconciliation.Stage
		clusters []string
		want     []string
	}{
		"the add-ons floor":     {floor: reconciliation.StageAddOns},
		"one cluster's add-ons": {floor: reconciliation.StageAddOns, clusters: []string{"ocp-east"}},
		"the machines floor (B1895)": {floor: reconciliation.StageMachines,
			want: []string{"; or take back in two steps: first bootwright destroy --dry-run --context corpus --from-stage add-ons (2 steps, impact erase: the removal of addon-fdf-ocp-east needs data-loss", "), then bootwright destroy --dry-run --context corpus --from-stage machines"}},
	} {
		kept := lifecycle.ContractStagedScope(context.Background(), resolver, plan, test.floor, test.clusters, true)
		reported := diagnostics.Of(kept.Refusal)
		if test.want == nil && (len(reported) != 0 || len(kept.Scope) == 0) {
			t.Errorf("%s returned %+v over %v, want it admitted", name, reported, kept.Scope)
			continue
		}
		if test.want != nil && (len(reported) != 1 || !inOrder(reported[0].Remediation, test.want)) {
			t.Errorf("%s returned %+v, want the remedy to hold %q in order", name, reported, test.want)
		}
	}
}

func inOrder(text string, fragments []string) bool {
	for _, fragment := range fragments {
		at := strings.Index(text, fragment)
		if at < 0 {
			return false
		}
		text = text[at+len(fragment):]
	}
	return text == ""
}

// A floor that no cluster narrows refuses a cluster list at once, and the
// exit search over the env-ha plan ends for every narrowing it tries.
func TestAClusterListOnAFloorItCannotNarrowRefuses(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	plan := stagedExitPlan(t, resolver)
	for _, clusters := range [][]string{{"ocp-east"}, {"ceph-shape"}, {"ocp-east", "ocp-west"}} {
		for _, exits := range []bool{false, true} {
			kept := lifecycle.ContractStagedScope(context.Background(), resolver, plan, reconciliation.StageSubstrates, clusters, exits)
			if reported := diagnostics.Of(kept.Refusal); len(reported) != 1 || reported[0].Code != "engine.input-invalid" || len(kept.Scope) != 0 {
				t.Errorf("--stage substrates --clusters %v returned %v over %v", clusters, reported, kept.Scope)
			}
		}
	}
}

func stagedExitPlan(t *testing.T, resolver lifecycle.CapabilityResolver) reconciliation.Plan {
	t.Helper()
	const name = "env-ha-shape"
	input, found := focusedInput(t, name)
	if !found {
		t.Fatalf("the planning corpus holds no %s input", name)
	}
	planned, failures := planCorpus(resolver, []planningInput{input})
	if len(failures) != 0 || len(planned) != 1 {
		t.Fatalf("%s did not plan: %v", name, failures)
	}
	return planned[0].plan.Plan
}
