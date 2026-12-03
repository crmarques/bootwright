package lifecycle

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type releasingNodeMachine struct{ *keptNodeMachine }

func (releasingNodeMachine) ReleasesMachine(reconciliation.Block) bool { return true }

type cephHostLanding struct {
	*testCapability
	hosts []string
}

func (c cephHostLanding) HostMachines(reconciliation.Block) ([]string, error) { return c.hosts, nil }

// physicalClusterHarness holds cluster edge on two physical nodes it owns,
// which their own steps release, its booted installation and an add-on using
// the consumer of Ceph cluster ceph on its own host ceph-1. With converged,
// the Ceph host step also lands on node-1.
func physicalClusterHarness(t *testing.T, converged bool) keptCluster {
	t.Helper()
	cluster := keptClusterHarness(t, true, "")
	cluster.install.boots = true
	for index := range cluster.machine.definitions {
		cluster.machine.definitions[index].ClusterOwners = []string{"edge"}
	}
	cluster.machine.definitions = append(cluster.machine.definitions, reachMachine("ceph-1", reconciliation.StageMachines, "host"))
	resolver := cluster.h.service.capabilities.(keptResolver)
	resolver[CapabilityBinding{Kind: "Machine", Implementation: "node-machine-v1", Family: reconciliation.ManagedMachineFamily}] = releasingNodeMachine{cluster.machine}
	host := keptBlock("ceph-host", "CephCluster", "ceph-host-v1", reconciliation.StageClusters, "ceph-1")
	host.Object = "ceph"
	landing := []string{"ceph-1"}
	if converged {
		landing = append(landing, "node-1")
	}
	resolver[CapabilityBinding{Kind: "CephCluster", Implementation: "ceph-host-v1"}] = cephHostLanding{testCapability: &testCapability{definitions: []reconciliation.BlockDefinition{host}}, hosts: landing}
	consumer := keptBlock("consumer", "StorageConsumer", "consumer-v1", reconciliation.StageClusters, "ceph-host")
	consumer.Object, consumer.ClusterOwners = "edge-storage", []string{"ceph"}
	cluster.bind("StorageConsumer", "consumer-v1", consumer)
	cluster.addon.definitions[0].Dependencies = []string{"consumer", "install"}
	cluster.addon.definitions[0].Requires = []reconciliation.ObjectRef{{Kind: "OpenShiftCluster", Object: "edge"}}
	return cluster
}

// OD18: destroy --stage machines --clusters edge takes back the cluster's
// add-on, installation, media and the node Machines only it owns, releasing
// them as the whole destroy does (D293), after a recorded boot; the Ceph host,
// its step and the consumer stay kept and untouched, no kept power target is
// frozen, the record carries the machines floor with its cluster and
// validates, the entry proves the released nodes off, and the restore
// re-creates exactly the taken-back set.
func TestOneClustersTakeBackReleasesTheNodesOnlyItOwns(t *testing.T) {
	t.Parallel()
	cluster := physicalClusterHarness(t, false)
	h := cluster.h
	completeApply(t, h)
	cluster.resetPower()
	if _, err := clusterDestroy(h, reconciliation.StageMachines, "edge"); err != nil {
		t.Fatalf("destroy --stage machines --clusters edge: %+v", diagnostics.Of(err))
	}
	removal, plan := currentRecord(t, h)
	taken := []string{"addon", "install", "media", "node-1", "node-2"}
	if removal.Stage == nil || removal.Stage.Floor != reconciliation.StageMachines || !slices.Equal(removal.Stage.Clusters, []string{"edge"}) ||
		!slices.Equal(removal.Stage.TakenBack, taken) || len(removal.Stage.KeptPower) != 0 {
		t.Fatalf("the take-back recorded %+v", removal.Stage)
	}
	if got := slices.Sorted(slices.Values(planIDs(plan))); !slices.Equal(got, taken) {
		t.Fatalf("the take-back planned %v", got)
	}
	if powered := slices.Sorted(slices.Values(cluster.powered())); !slices.Equal(powered, []string{"node-1", "node-2"}) {
		t.Fatalf("the entry read the power of %v, want the released nodes", powered)
	}
	if destroyed := cluster.machine.destroys; slices.Contains(destroyed, "ceph-1") {
		t.Fatalf("the take-back removed %v", destroyed)
	}
	cluster.machine.applies, cluster.install.applies = nil, nil
	restoreWith(t, h)
	if reapplied := slices.Concat(cluster.machine.applies, cluster.install.applies); !slices.Equal(slices.Sorted(slices.Values(reapplied)), []string{"install", "node-1", "node-2"}) {
		t.Fatalf("the restore re-created %v", reapplied)
	}
}

// A node that still runs refuses lifecycle.start-power before anything
// registers (the D293 entry proof), and
// a kept Ceph step landing on a node only the cluster owns, as on a converged
// node, refuses naming that step: the node is not released under it.
func TestOneClustersTakeBackRefusesARunningOrConvergedNode(t *testing.T) {
	t.Parallel()
	running := physicalClusterHarness(t, false)
	completeApply(t, running.h)
	running.power("node-2", true)
	before := untouchedOf(running.h)
	if _, err := clusterDestroy(running.h, reconciliation.StageMachines, "edge"); firstCode(err) != startPowerRefused.Code || !strings.Contains(diagnostics.Of(err)[0].Message, "Machine/node-2") {
		t.Fatalf("a running node returned %v", diagnostics.Of(err))
	}
	before.require(t, running.h)

	converged := physicalClusterHarness(t, true)
	completeApply(t, converged.h)
	before = untouchedOf(converged.h)
	_, err := clusterDestroy(converged.h, reconciliation.StageMachines, "edge")
	if reported := diagnostics.Of(err); firstCode(err) != destroyStageKeepsHost.Code || !strings.Contains(reported[0].Message, "the step ceph-host") || !strings.Contains(reported[0].Message, "Machine/node-1") {
		t.Fatalf("a converged node returned %v", reported)
	}
	before.require(t, converged.h)
}
