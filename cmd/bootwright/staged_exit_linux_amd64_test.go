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

// Over the frozen environment-ha plan each kept-host refusal names the take-back
// the exit search computes, as a dry-run with its step count and impact: the
// add-ons floor the clusters floor of the clusters its add-ons belong to, and
// the machines floor, whose Ceph hosts it would partly delete (B1895), both
// commands in order. A refusal no smaller seed resolves names none.
func TestEveryKeptHostRefusalNamesTheComputedExit(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	found := false
	for _, input := range plannedCorpus(t) {
		if input.name != "env-ha-shape" {
			continue
		}
		found = true
		for name, test := range map[string]struct {
			floor    reconciliation.Stage
			clusters []string
			want     []string
		}{
			"the add-ons floor": {floor: reconciliation.StageAddOns,
				want: []string{"; the least harmful take-back admitted over these records is bootwright destroy --dry-run --context corpus --from-stage clusters --clusters ocp-east,ocp-west (6 steps, impact none)"}},
			"one cluster's add-ons": {floor: reconciliation.StageAddOns, clusters: []string{"ocp-east"},
				want: []string{"; the least harmful take-back admitted over these records is bootwright destroy --dry-run --context corpus --from-stage clusters --clusters ocp-east (3 steps, impact none)"}},
			"the machines floor (B1895)": {floor: reconciliation.StageMachines,
				want: []string{"; or take back in two steps: first bootwright destroy --dry-run --context corpus --from-stage clusters (37 steps, impact erase: the removal of ceph-cluster-ceph-shape needs data-loss", "), then bootwright destroy --dry-run --context corpus --from-stage machines"}},
		} {
			kept := lifecycle.ContractStagedScope(context.Background(), resolver, input.plan.Plan, test.floor, test.clusters, true)
			reported := diagnostics.Of(kept.Refusal)
			if len(reported) != 1 || !inOrder(reported[0].Remediation, test.want) {
				t.Errorf("%s returned %+v, want the remedy to hold %q in order", name, reported, test.want)
			}
		}
	}
	if !found {
		t.Fatal("the planning corpus plans no env-ha-shape")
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
	for _, input := range plannedCorpus(t) {
		if input.name != "env-ha-shape" {
			continue
		}
		for _, clusters := range [][]string{{"ocp-east"}, {"ceph-shape"}, {"ocp-east", "ocp-west"}} {
			for _, exits := range []bool{false, true} {
				kept := lifecycle.ContractStagedScope(context.Background(), resolver, input.plan.Plan, reconciliation.StageSubstrates, clusters, exits)
				if reported := diagnostics.Of(kept.Refusal); len(reported) != 1 || reported[0].Code != "engine.input-invalid" || len(kept.Scope) != 0 {
					t.Errorf("--stage substrates --clusters %v returned %v over %v", clusters, reported, kept.Scope)
				}
			}
		}
	}
}
