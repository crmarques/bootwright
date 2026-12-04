//go:build linux && amd64

package main

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Over the frozen environment-ha plan a staged destroy from the machines stage
// narrowed to one OpenShift cluster takes back that cluster's node releases,
// media, installation and add-on, and keeps every Ceph host and step, the
// consumer, the arbiter and the other cluster; its scope matches its golden.
func TestOneClustersTakeBackReachesItsOwnMachines(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	found := false
	for _, input := range plannedCorpus(t) {
		if input.name != "env-ha-shape" {
			continue
		}
		found = true
		kept := lifecycle.ContractStagedScope(context.Background(), resolver, input.plan.Plan, reconciliation.StageMachines, []string{"ocp-east"}, false)
		golden := factsGolden(nil, []lifecycle.StagedKept{kept})
		matchesTextGolden(t, filepath.Join("staged", input.name+"-machines-ocp-east"), []byte(strings.TrimPrefix(golden, "# facts\n")))
		if kept.Refusal != nil {
			t.Fatalf("destroy --from-stage machines --clusters ocp-east refuses: %v", refusalCodes(kept.Refusal))
		}
		want := []string{"addon-fdf-ocp-east", "cluster-install-ocp-east", "cluster-media-ocp-east", "machine-ocp-east-01", "machine-ocp-east-02", "machine-ocp-east-03"}
		if got := slices.Sorted(slices.Values(kept.Scope)); !slices.Equal(got, want) {
			t.Errorf("the scope is %v, want %v", got, want)
		}
		if len(kept.Power) != 0 {
			t.Errorf("the scope keeps power targets %+v", kept.Power)
		}
		if west := lifecycle.ContractStagedScope(context.Background(), resolver, input.plan.Plan, reconciliation.StageMachines, []string{"ocp-west"}, false); west.Refusal != nil || slices.ContainsFunc(west.Scope, func(id string) bool { return strings.Contains(id, "ocp-east") }) {
			t.Errorf("--stage machines --clusters ocp-west took back %v (%v)", west.Scope, west.Refusal)
		}
		if ceph := lifecycle.ContractStagedScope(context.Background(), resolver, input.plan.Plan, reconciliation.StageMachines, []string{"ceph-shape"}, false); ceph.Refusal == nil {
			t.Errorf("--stage machines --clusters ceph-shape is admitted over %v", ceph.Scope)
		}
	}
	if !found {
		t.Fatal("the planning corpus plans no env-ha-shape")
	}
}
