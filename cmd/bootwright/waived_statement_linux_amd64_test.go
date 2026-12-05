//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// A plan-wide root waiver with no relaxed part on the cluster step still
// makes its run retire the managers of every physical host and clean the
// waived host's kept root, so the statements frozen at registration name both.
func TestAPlanWideRootWaiverStatesTheManagerRoundAndTheKeptRootCleanup(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	applied := physicalCephRetirementPlan(t, false)
	clusterID, waived := ceph.ClusterBlockID("ceph-lab"), "metal-01"
	rounds := []string{}
	for _, machine := range []string{"metal-01", "metal-02", "metal-03"} {
		rounds = append(rounds, "power on "+machine+", stop the Ceph managers on "+machine+" and power it off")
	}
	for _, relaxations := range []map[string]string{nil, {waived: lifecycle.EraseRetain}} {
		preview, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, relaxations)
		if err != nil {
			t.Fatalf("the removal %v refuses: %v", relaxations, diagnostics.Of(err))
		}
		cluster, _ := preview.Plan.Block(clusterID)
		if cluster.Relaxation != "" || cluster.Inverse != nil && len(cluster.Inverse.Relaxed) != 0 {
			t.Fatalf("under %v the cluster step froze a relaxed part %q %+v", relaxations, cluster.Relaxation, cluster.Inverse)
		}
		for _, round := range rounds {
			if named := slices.Contains(cluster.Impacts, round); named != (relaxations != nil) {
				t.Fatalf("under %v the cluster statement %v names %q: %v, while its run retires the managers: %v", relaxations, cluster.Impacts, round, named, relaxations != nil)
			}
		}
		for _, machine := range []string{"metal-01", "metal-02"} {
			host, _ := preview.Plan.Block(ceph.HostBlockID("ceph-lab", machine))
			cleans := relaxations != nil && machine == waived
			cleanup := "remove-owned-ceph-native-state " + machine
			if slices.Contains(host.Impacts, cleanup) != cleans || host.Description == "remove the owned Ceph FSID from "+machine != cleans {
				t.Fatalf("under %v the host step of %s states %q %v, while its run cleans the kept root: %v", relaxations, machine, host.Description, host.Impacts, cleans)
			}
			removed := host.Inverse != nil && slices.ContainsFunc(host.Inverse.Effects, func(effect reconciliation.LocatedEffect) bool {
				return effect.Class == reconciliation.EffectData && effect.Object == "the owned Ceph FSID state of ceph-lab" && effect.Disposition.Kind == reconciliation.DispositionRemoved
			})
			if removed != cleans {
				t.Fatalf("under %v the host step of %s froze the effects %+v, removing the FSID state: %v, want %v", relaxations, machine, host.Inverse, removed, cleans)
			}
		}
	}
}
