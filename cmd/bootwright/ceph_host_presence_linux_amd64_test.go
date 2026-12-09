package main

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/hardware"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
)

func TestACephHostNeedsItsPeersHostPresent(t *testing.T) {
	t.Parallel()
	forCephHostPresence(t, func(t *testing.T, plan lifecycle.OfflinePlan, host reconciliation.BlockDefinition, request ceph.HostRequest) {
		provisions := reconciliation.ProvisionsOf(plan.Definitions)
		for _, peer := range request.Cluster.Hosts {
			if peer.Name == request.Host || !peer.Physical && !peer.Provided {
				continue
			}
			need := reconciliation.ObjectRef{Kind: "Machine", Object: peer.Machine, Family: "host-present/" + peer.Machine}
			if !slices.Contains(host.Requires, need) {
				t.Errorf("%s lacks the presence need on %s", host.ID, peer.Machine)
			}
			want := baremetal.BlockID(peer.Machine)
			if peer.Provided {
				want = hardware.BlockID(peer.Machine)
			}
			ids, _ := provisions.Providers(need)
			if !slices.Equal(ids, []string{want}) {
				t.Errorf("%s's presence is provided by %v, want %s", peer.Machine, ids, want)
			}
			install := reconciliation.ObjectRef{Kind: "Machine", Object: peer.Machine, Family: machine.InstallFamily}
			if _, installed := provisions.Providers(install); peer.Physical && installed && !slices.Contains(host.Requires, install) {
				t.Errorf("%s can overlap %s's OS installation", host.ID, peer.Machine)
			}
		}
	})
}

func TestACephHostsApplyProvedHoldsEveryPhysicalPeerPresence(t *testing.T) {
	t.Parallel()
	forCephHostPresence(t, func(t *testing.T, plan lifecycle.OfflinePlan, host reconciliation.BlockDefinition, request ceph.HostRequest) {
		proofs, err := lifecycle.ApplyEvidence(plan.Plan, host.ID, func(block reconciliation.Block) (lifecycle.BlockEvidence, error) {
			return lifecycle.BlockEvidence{Block: block}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, peer := range request.Cluster.Hosts {
			if !peer.Physical {
				continue
			}
			if !slices.ContainsFunc(proofs, func(proof lifecycle.BlockEvidence) bool {
				return proof.Block.ID == baremetal.BlockID(peer.Machine)
			}) {
				t.Errorf("%s cannot read original physical presence for %s", host.ID, peer.Machine)
			}
		}
	})
}

func forCephHostPresence(t *testing.T, check func(*testing.T, lifecycle.OfflinePlan, reconciliation.BlockDefinition, ceph.HostRequest)) {
	t.Helper()
	for _, name := range []string{"env-ha-shape", "physical-tiebreaker-signon"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, plan := frozenGraph(t, name)
			hosts := 0
			for _, definition := range plan.Definitions {
				if definition.Implementation != ceph.HostImplementation {
					continue
				}
				request, err := ceph.DecodeHostRequest(definition.Request)
				if err != nil {
					t.Fatal(err)
				}
				check(t, plan, definition, request)
				hosts++
			}
			if hosts == 0 {
				t.Fatal("the example has no Ceph host blocks")
			}
		})
	}
}
