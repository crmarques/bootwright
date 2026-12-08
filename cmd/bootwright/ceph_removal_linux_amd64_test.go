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
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// The Ceph core's removal of a stretch cluster on physical hosts with a
// provided tiebreaker names what its retirement does, from the predicates
// the run reads: the manager round on each physical data host and the
// teardown of the provided tiebreaker, whose effect it removes; the cluster
// itself leaves with the erasures of its hosts, and every Ceph step says it
// retires with the hosts of its cluster (C14-F03, C17-F05).
func TestACephCoreRemovalNamesItsManagerRoundAndTiebreakerTeardown(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, planned := range plannedCorpus(t) {
		if planned.name != "physical-tiebreaker-signon" {
			continue
		}
		preview, err := lifecycle.RemovalPreview(context.Background(), resolver, planned.plan.Plan, nil)
		if err != nil {
			t.Fatalf("the removal refuses: %v", diagnostics.Of(err))
		}
		cluster, found := preview.Plan.Block(ceph.ClusterBlockID("ceph-shape"))
		if !found {
			t.Fatal("the removal holds no cluster step")
		}
		description := "retire Ceph cluster ceph-shape with the hosts of ceph-shape"
		want := []string{description}
		hosts := []string{"ceph-dc1-01", "ceph-dc1-02", "ceph-dc2-01", "ceph-dc2-02"}
		for _, machine := range hosts {
			want = append(want, "stop the Ceph managers on "+machine)
		}
		teardown := "remove every part of the footprint of ceph-shape from provided ceph-dc3-arbiter but Bootwright's records (sshd reload)"
		want = append(want, teardown)
		for _, machine := range hosts {
			want = append(want, "power-on "+machine, "power-off "+machine)
		}
		if cluster.Description != description || !slices.Equal(cluster.Impacts, want) {
			t.Fatalf("the cluster step reads %q with impacts %q, want %q", cluster.Description, cluster.Impacts, want)
		}
		monitor := slices.IndexFunc(cluster.Inverse.Effects, func(effect reconciliation.LocatedEffect) bool {
			return effect.Location == "machine/ceph-dc3-arbiter/root" && strings.HasPrefix(effect.Object, "the tiebreaker monitor of ceph-shape")
		})
		service := slices.IndexFunc(cluster.Inverse.Effects, func(effect reconciliation.LocatedEffect) bool { return effect.Location == "service/ceph/ceph-shape" })
		if monitor < 0 || cluster.Inverse.Effects[monitor].Disposition.Kind != reconciliation.DispositionRemoved ||
			service < 0 || !slices.Equal(cluster.Inverse.Effects[service].Disposition.Blocks, cluster.Inverse.LeavesWith) {
			t.Fatalf("the cluster step froze %v leaving with %v", cluster.Inverse.Effects, cluster.Inverse.LeavesWith)
		}
		for _, block := range preview.Plan.Blocks {
			if !strings.HasPrefix(block.Implementation, "storage-ceph-") && block.Implementation != ceph.ConsumerImplementation || block.Implementation == ceph.HostImplementation ||
				block.Implementation == ceph.ImageImplementation || block.Implementation == ceph.PhysicalRetirementImplementation {
				continue
			}
			if !strings.HasPrefix(block.Description, "retire Ceph ") || !strings.HasSuffix(block.Description, " with the hosts of ceph-shape") || block.Impacts[0] != block.Description {
				t.Errorf("the Ceph step %s reads %q with impacts %q", block.ID, block.Description, block.Impacts)
			}
		}
		return
	}
	t.Fatal("the corpus plans no physical-tiebreaker-signon")
}
