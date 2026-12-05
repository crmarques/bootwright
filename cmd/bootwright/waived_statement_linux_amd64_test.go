//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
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

// The same waiver makes the run power every physical host on for the manager
// round and stop the data hosts only after it, so the cluster step's facts,
// its frozen power column, proved again from the frozen plan, and the
// retirement stop groups name that round exactly when the run performs it.
func TestAPlanWideRootWaiverFreezesTheManagerRoundPowerAndOrdersTheHostsAfterIt(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	applied := physicalCephRetirementPlan(t, false)
	clusterID := ceph.ClusterBlockID("ceph-lab")
	for _, relaxations := range []map[string]string{nil, {"metal-01": lifecycle.EraseRetain}} {
		retires := relaxations != nil
		preview, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, relaxations)
		if err != nil {
			t.Fatalf("the removal %v refuses: %v", relaxations, diagnostics.Of(err))
		}
		cluster, _ := preview.Plan.Block(clusterID)
		stops, err := lifecycle.ContractRetirementStops(resolver, preview.Plan)
		if err != nil {
			t.Fatalf("the stop groups under %v refuse: %v", relaxations, diagnostics.Of(err))
		}
		facts, _, err := lifecycle.ContractFacts(context.Background(), resolver, applied, preview.Plan)
		if err != nil {
			t.Fatalf("the facts under %v refuse: %v", relaxations, diagnostics.Of(err))
		}
		for _, fact := range facts {
			if fact.Block == clusterID && (len(fact.OnlineRetirement) != 0) != retires {
				t.Fatalf("under %v the cluster step's facts wait for %v while its run retires the managers: %v", relaxations, fact.OnlineRetirement, retires)
			}
		}
		for _, machine := range []string{"metal-01", "metal-02", "metal-03"} {
			on := cluster.Inverse != nil && slices.Contains(cluster.Inverse.Hosts, reconciliation.HostNeed{Machine: machine, Power: reconciliation.PowerOn})
			if on != retires {
				t.Fatalf("under %v the cluster step froze the column %+v, powering %s on: %v, while its run retires the managers: %v", relaxations, cluster.Inverse, machine, on, retires)
			}
			ordered := false
			for _, block := range preview.Plan.Blocks {
				if block.Object == machine && slices.Equal(stops[block.ID], []string{clusterID}) {
					ordered = true
				}
			}
			if ordered != retires {
				t.Fatalf("under %v the Machine steps of %s follow the cluster retirement: %v, while its run retires the managers: %v (stops %v)", relaxations, machine, ordered, retires, stops)
			}
		}
		if !retires && len(stops) != 0 {
			t.Fatalf("with no waiver the destroy orders Machine steps after a retirement its run never performs: %v", stops)
		}
	}
}

// The waived host's Ceph host step cleans the kept root as a declared retained
// root's does, and its quiescence admits that cleanup only when the step
// retires with its hosts, so its frozen needs and leavesWith are those of a
// declared retained root and its probe at the gate passes; the waived root
// stays a waived coverage, never an erased one.
func TestAPlanWideRootWaiverRetiresTheWaivedHostStepAsADeclaredKeptRoot(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	declared := physicalCephPlanOf(t, editedExample(t, "physical-3-nodes-ceph", exampleEdit{"infra/machines/metal-01.yaml", "      onRemoval: logicalOverwrite\n", ""}))
	waived := physicalCephRetirementPlan(t, false)
	hostID := ceph.HostBlockID("ceph-lab", "metal-01")
	kept, err := lifecycle.RemovalPreview(context.Background(), resolver, declared, nil)
	if err != nil {
		t.Fatalf("the declared retained root refuses: %v", diagnostics.Of(err))
	}
	want, _ := kept.Plan.Block(hostID)
	for _, relaxations := range []map[string]string{nil, {"metal-01": lifecycle.EraseRetain}} {
		preview, err := lifecycle.RemovalPreview(context.Background(), resolver, waived, relaxations)
		if err != nil {
			t.Fatalf("the removal %v refuses: %v", relaxations, diagnostics.Of(err))
		}
		host, _ := preview.Plan.Block(hostID)
		retired := slices.Contains(preview.Retired, hostID)
		if relaxations == nil {
			if retired || host.Inverse == nil || host.Inverse.Needs != "" {
				t.Fatalf("with no waiver the host step froze %+v, retired %v", host.Inverse, retired)
			}
			continue
		}
		if !retired || host.Inverse == nil || want.Inverse == nil || host.Inverse.Needs != want.Inverse.Needs ||
			!slices.Equal(host.Inverse.LeavesWith, want.Inverse.LeavesWith) || !slices.Equal(host.Inverse.Hosts, want.Inverse.Hosts) ||
			!slices.Equal(host.Inverse.Influence, want.Inverse.Influence) || host.Inverse.Phase != want.Inverse.Phase ||
			host.Inverse.OnKept != want.Inverse.OnKept || host.Inverse.OnReleased != want.Inverse.OnReleased || host.Inverse.KeptReason != want.Inverse.KeptReason {
			t.Fatalf("under %v the waived host step froze %+v (retired %v), while a declared retained root froze %+v", relaxations, host.Inverse, retired, want.Inverse)
		}
		if err := lifecycle.ContractProvedRemoval(context.Background(), resolver, preview.Plan); err != nil {
			t.Fatalf("under %v a continuation refuses the frozen plan: %v", relaxations, diagnostics.Of(err))
		}
		erase, _ := preview.Plan.Block(physicalerase.EraseBlockID("metal-01"))
		if erase.Inverse == nil || erase.Inverse.Covers != reconciliation.CoverageWaived {
			t.Fatalf("the waived erase froze %+v, want covers %s", erase.Inverse, reconciliation.CoverageWaived)
		}
		quiet, err := ceph.HostCapability{}.Quiescent(context.Background(), lifecycle.Probe{Block: host, RetiredWithHosts: retired, Relaxations: map[string][]string{"metal-01": {lifecycle.EraseRetain}}})
		if err != nil || quiet.Refused || quiet.State != lifecycle.Quiescent {
			t.Fatalf("under %v the waived host step's gate answers %+v (%v), while its run cleans the kept root", relaxations, quiet, err)
		}
	}
}
