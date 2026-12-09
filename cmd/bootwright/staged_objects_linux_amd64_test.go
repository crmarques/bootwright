//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func haReferencePlan(t *testing.T) reconciliation.Plan {
	t.Helper()
	for _, input := range plannedCorpus(t) {
		if input.name == "env-ha-shape" {
			return input.plan.Plan
		}
	}
	t.Fatal("the planning corpus plans no env-ha-shape")
	return reconciliation.Plan{}
}

// Over the frozen HA reference plan the seed Machine/ocp-east-01 takes back
// that node's install closure, the node, its cluster's installation and the
// add-on built on it, and keeps the cluster's other nodes off, its media, Ceph
// and the other cluster.
func TestAnObjectSeedTakesBackOneMachinesInstallClosure(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	kept := lifecycle.ContractObjectScope(context.Background(), resolver, haReferencePlan(t), []string{"Machine/ocp-east-01"}, false)
	if kept.Refusal != nil {
		t.Fatalf("destroy --object Machine/ocp-east-01 refuses: %+v", diagnostics.Of(kept.Refusal))
	}
	if got, want := slices.Sorted(slices.Values(kept.Scope)), []string{"addon-fdf-ocp-east", "cluster-install-ocp-east", "machine-ocp-east-01"}; !slices.Equal(got, want) {
		t.Errorf("the scope is %v, want %v", got, want)
	}
	var power []string
	for _, target := range kept.Power {
		power = append(power, target.Block+" "+target.Power)
	}
	if want := []string{"machine-ocp-east-02 off", "machine-ocp-east-03 off"}; !slices.Equal(power, want) {
		t.Errorf("the kept power targets are %v, want %v", power, want)
	}
}

// The seed of one Ceph host reaches the serving cluster's steps through its
// dependents and refuses, since the cluster's teardown would run on the hosts
// it keeps while it releases this one; a service seed whose controller
// consumer stays below it refuses destroy.stage-below-floor naming it.
func TestAnObjectSeedOfACephHostRefusesWithTheServingClusterReason(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	plan := haReferencePlan(t)
	host := lifecycle.ContractObjectScope(context.Background(), resolver, plan, []string{"Machine/ceph-dc1-01"}, false)
	if reported := diagnostics.Of(host.Refusal); len(reported) != 1 || reported[0].Code != "destroy.stage-keeps-host" ||
		!strings.HasPrefix(reported[0].Message, "the step ceph-host-ceph-shape-") ||
		!strings.Contains(reported[0].Message, "is taken back from Machine/ceph-dc1-02") ||
		!strings.Contains(reported[0].Message, "deletes or releases its other hosts") {
		t.Errorf("destroy --object Machine/ceph-dc1-01 returned %+v", reported)
	}
	service := lifecycle.ContractObjectScope(context.Background(), resolver, plan, []string{"ArtifactServer/artifact-server"}, false)
	if reported := diagnostics.Of(service.Refusal); len(reported) != 1 || reported[0].Code != "destroy.stage-below-floor" ||
		!strings.Contains(reported[0].Message, "controller-mirrored-clients") {
		t.Errorf("destroy --object ArtifactServer/artifact-server returned %+v", reported)
	}
}
