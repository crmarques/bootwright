package lifecycle

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

type releasingNodeMachine struct{ *keptNodeMachine }

func (releasingNodeMachine) ReleasesMachine(reconciliation.Block) bool { return true }

type cephHostLanding struct {
	*testCapability
	hosts []string
}

func (c cephHostLanding) hostMachines(reconciliation.Block) ([]string, error) { return c.hosts, nil }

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
	cluster.addon.definitions[0].Requires = []reconciliation.ObjectRef{{Kind: "OpenShiftCluster", Object: "edge", Family: reconciliation.EveryBlock}}
	return cluster
}

// OD18: destroy --from-stage machines --clusters edge takes back the cluster's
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
		t.Fatalf("destroy --from-stage machines --clusters edge: %+v", diagnostics.Of(err))
	}
	removal, plan := currentRecord(t, h)
	taken := []string{"addon", "install", "media", "node-1", "node-2"}
	if removal.Stage == nil || removal.Stage.Floor != reconciliation.StageMachines || !slices.Equal(removal.Stage.Clusters, []string{"edge"}) ||
		!slices.Equal(removal.Stage.TakenBack, taken) || len(removal.Stage.KeptPower) != 0 {
		t.Fatalf("the take-back recorded %+v", removal.Stage)
	}
	if got := slices.Sorted(slices.Values(planIDs(plan))); !slices.Equal(got, []string{"addon", "gate-managed", "install", "media", "node-1", "node-2"}) {
		t.Fatalf("the take-back planned %v", got)
	}
	if powered := slices.Sorted(slices.Values(cluster.powered())); !slices.Equal(powered, []string{"node-1", "node-2"}) {
		t.Fatalf("the entry read the power of %v, want the released nodes", powered)
	}
	if destroyed := cluster.machine.destroys; slices.Contains(destroyed, "ceph-1") {
		t.Fatalf("the take-back removed %v", destroyed)
	}
	cluster.machine.applies, cluster.install.applies, cluster.media.applies, cluster.addon.applies = nil, nil, nil, nil
	restoreWith(t, h)
	if reapplied := slices.Concat(cluster.machine.applies, cluster.install.applies, cluster.media.applies, cluster.addon.applies); !slices.Equal(slices.Sorted(slices.Values(reapplied)), taken) {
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
	reported := diagnostics.Of(err)
	if firstCode(err) != destroyStageKeepsHost.Code || !strings.Contains(reported[0].Message, "the step ceph-host") || !strings.Contains(reported[0].Message, "Machine/node-1") ||
		strings.Contains(reported[0].Remediation, "--stage clusters --clusters edge,") || !strings.HasPrefix(reported[0].Remediation, "take back the whole context with bootwright destroy --dry-run --context lab") {
		t.Fatalf("a converged node returned %v", reported)
	}
	before.require(t, converged.h)
	const named = "the least harmful take-back admitted over these records is bootwright destroy --dry-run --context lab "
	if at := strings.Index(reported[0].Remediation, named); at >= 0 {
		flags := strings.Fields(strings.SplitN(reported[0].Remediation[at+len(named):], " (", 2)[0])
		floor, clusters := reconciliation.Stage(flags[1]), []string(nil)
		if len(flags) == 4 {
			clusters = strings.Split(flags[3], ",")
		}
		if _, err := converged.h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Floor: string(floor), FloorClusters: clusters}}); err != nil {
			t.Fatalf("the named exit %v refuses: %v", flags, diagnostics.Of(err))
		}
	}
}

// A take-back from the clusters stage of one cluster widens to its machines
// stage: the record keeps the cluster and the union of what both took back.
func TestATakeBackWidensFromOneClustersClustersStageToItsMachines(t *testing.T) {
	t.Parallel()
	cluster := physicalClusterHarness(t, false)
	cluster.install.boots = false
	h := cluster.h
	completeApply(t, h)
	cluster.resetPower()
	if _, err := clusterDestroy(h, reconciliation.StageClusters, "edge"); err != nil {
		t.Fatalf("destroy --from-stage clusters --clusters edge: %+v", diagnostics.Of(err))
	}
	if removal, _ := currentRecord(t, h); removal.Stage == nil || !slices.Equal(removal.Stage.TakenBack, []string{"addon", "install"}) {
		t.Fatalf("the clusters stage took back %+v", removal.Stage)
	}
	if _, err := clusterDestroy(h, reconciliation.StageMachines, "edge"); err != nil {
		t.Fatalf("destroy --from-stage machines --clusters edge: %+v", diagnostics.Of(err))
	}
	removal, _ := currentRecord(t, h)
	if removal.Stage == nil || removal.Stage.Floor != reconciliation.StageMachines || !slices.Equal(removal.Stage.Clusters, []string{"edge"}) ||
		!slices.Equal(removal.Stage.TakenBack, []string{"addon", "install", "media", "node-1", "node-2"}) {
		t.Fatalf("the widened take-back recorded %+v", removal.Stage)
	}
}

// WP4.7: the clusters floor refuses a booted installation on kept physical
// nodes, and its remedy names the computed exit, the machines floor of the
// same cluster, with the releases it makes.
func TestAKeptPhysicalNodeRefusalNamesTheClustersOwnTakeBack(t *testing.T) {
	t.Parallel()
	cluster := physicalClusterHarness(t, false)
	completeApply(t, cluster.h)
	_, err := clusterDestroy(cluster.h, reconciliation.StageClusters, "edge")
	want := "; the least harmful take-back admitted over these records is bootwright destroy --dry-run --context lab --from-stage machines --clusters edge (5 steps, impact release: releases Machine/node-1, releases Machine/node-2)"
	if reported := diagnostics.Of(err); firstCode(err) != destroyStageKeepsHost.Code || !strings.HasSuffix(reported[0].Remediation, want) {
		t.Fatalf("destroy --from-stage clusters --clusters edge returned %v", reported)
	}
}

// WP7.4: the exit search's take-back is a typed staged-destroy exit on the
// diagnostic, after the stop's declared exits, and its rendering is the
// command the remedy has always named.
func TestStageKeepsHostStillNamesItsExitSearchCommand(t *testing.T) {
	t.Parallel()
	cluster := physicalClusterHarness(t, false)
	completeApply(t, cluster.h)
	_, err := clusterDestroy(cluster.h, reconciliation.StageClusters, "edge")
	reported := diagnostics.Of(err)
	if firstCode(err) != destroyStageKeepsHost.Code {
		t.Fatalf("destroy --from-stage clusters --clusters edge returned %v", reported)
	}
	exits := reported[0].Exits
	found := diagnostics.Exit{Kind: diagnostics.ExitStagedDestroy, Args: []string{"--from-stage", "machines", "--clusters", "edge"}}
	if len(exits) != len(destroyStageKeepsHost.Exits)+1 || !reflect.DeepEqual(exits[:len(destroyStageKeepsHost.Exits)], destroyStageKeepsHost.Exits) || !reflect.DeepEqual(exits[len(exits)-1], found) {
		t.Fatalf("the refusal carries the exits %+v", exits)
	}
	command := renderExit(testContextName, found)
	if command != "bootwright destroy --dry-run --context lab --from-stage machines --clusters edge" || !strings.Contains(reported[0].Remediation, "is "+command+" (5 steps") {
		t.Fatalf("the staged exit renders %q in %q", command, reported[0].Remediation)
	}
}

// WP7.4: renderExit renders the staged-destroy and change-input arms and
// leaves every other kind to its stop's catalog remedy.
func TestRenderExitRendersOnlyItsTwoArms(t *testing.T) {
	t.Parallel()
	for _, check := range []struct {
		exit diagnostics.Exit
		want string
	}{
		{diagnostics.Exit{Kind: diagnostics.ExitStagedDestroy, Args: []string{"--from-stage", "clusters", "--clusters", "a,b"}}, "bootwright destroy --dry-run --context lab --from-stage clusters --clusters a,b"},
		{diagnostics.Exit{Kind: diagnostics.ExitChangeInput, Args: []string{inputEdit(inputRemove, "Network/lab"), inputEdit(inputRevert, "Machine/node-1 spec.sites[west]"), inputEdit(inputRestore, "ClusterAddon/gitops")}},
			"remove Network/lab from the input, revert Machine/node-1 spec.sites[west], restore ClusterAddon/gitops to the input"},
		{diagnostics.Exit{Kind: diagnostics.ExitDestroy}, ""},
		{diagnostics.Exit{Kind: diagnostics.ExitRun, Verb: "apply"}, ""},
	} {
		if got := renderExit(testContextName, check.exit); got != check.want {
			t.Errorf("renderExit(%+v) = %q, want %q", check.exit, got, check.want)
		}
	}
}

// Candidates rank by impact before step count, then a narrowed seed before
// an unnarrowed one of the same size.
func TestTheExitSearchRanksByImpactBeforeSize(t *testing.T) {
	t.Parallel()
	exits := []takeBackExit{
		{seed: stagedFloor{stage: reconciliation.StageClusters}, scope: []string{"a"}, impact: impactErase},
		{seed: stagedFloor{stage: reconciliation.StageMachines}, scope: []string{"a", "b", "c"}, impact: impactRelease},
		{seed: stagedFloor{stage: reconciliation.StageAddOns}, scope: []string{"a", "b"}},
		{seed: stagedFloor{stage: reconciliation.StageAddOns, clusters: []string{"x"}}, scope: []string{"a", "b"}},
	}
	slices.SortStableFunc(exits, exitOrder)
	var got []string
	for _, exit := range exits {
		got = append(got, exit.seed.named()+" "+exit.impact.String())
	}
	want := []string{"the add-ons stage of cluster x none", "the add-ons stage none", "the machines stage release", "the clusters stage erase"}
	if !slices.Equal(got, want) {
		t.Fatalf("the exits rank %v, want %v", got, want)
	}
}

// A candidate's impact is read from the removal the real destroy would plan:
// a step whose records prove its apply wrote nothing is removed by its
// nothing removal, which needs no data-loss, so the candidate ranks none.
func TestTheExitImpactReadsTheContextsRecords(t *testing.T) {
	t.Parallel()
	h, _ := recordedHarness(t, map[string]bool{"service": true})
	_, plan := currentRecord(t, h)
	seed := stagedFloor{stage: reconciliation.StageMachines}
	done := func(context.Context, string) (RemovalRecords, error) {
		return RemovalRecords{State: reconciliation.BlockDone}, nil
	}
	for records, want := range map[bool]takeBackImpact{false: impactErase, true: impactNone} {
		var read func(context.Context, string) (RemovalRecords, error)
		if records {
			read = done
		}
		exit, err := h.service.serving(command{}).impactOf(context.Background(), plan, seed, []string{"service"}, keptAnswer{}, read)
		if err != nil || exit.impact != want {
			t.Fatalf("with records %v the impact is %v %v (%v), want %v", records, exit.impact, exit.impacts, err, want)
		}
	}
}

// A take-back whose only loss is the withdrawal of access to an effect that
// stays ranks as a withdrawal, below an erase, and names what it withdraws.
func TestTheExitImpactNamesAWithdrawalOfAccess(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outputAt = map[string]string{"install": reconciliation.LocationController}
	h.capability.outcomes = []Result{changedWithKubeconfig()}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	_, plan := currentRecord(t, h)
	exit, err := h.service.serving(command{}).impactOf(context.Background(), plan, stagedFloor{stage: reconciliation.StageMachines}, []string{"install"}, keptAnswer{}, nil)
	want := []string{"the removal of install withdraws access to install/kubeconfig; it needs data-loss"}
	if err != nil || exit.impact != impactWithdraw || !slices.Equal(exit.impacts, want) {
		t.Fatalf("the impact is %v %v (%v), want withdraw %v", exit.impact, exit.impacts, err, want)
	}
	if impactWithdraw <= impactRelease || impactWithdraw >= impactErase || impactWithdraw.String() != "withdraw" {
		t.Fatalf("a withdrawal ranks %d (%s) between release and erase", impactWithdraw, impactWithdraw)
	}
}

// Widening the clusters of a floor that cannot narrow drops them; the search
// for foreign clusters then ends instead of widening forever.
func TestForeignClustersEndWhenTheWideningStopsNarrowing(t *testing.T) {
	t.Parallel()
	service, plan := reachFixture(capability.EntryRunning, capability.EntryRunning, false)
	var scope []string
	for _, block := range plan.Blocks {
		scope = append(scope, block.ID)
	}
	done := make(chan stagedFloor, 1)
	go func() {
		_, wider := service.foreignClusters(plan, stagedFloor{stage: reconciliation.StageSubstrates, clusters: []string{"other"}}, scope)
		done <- wider
	}()
	select {
	case wider := <-done:
		if wider.stage != reconciliation.StageSubstrates || len(wider.clusters) != 0 {
			t.Fatalf("the widening ended at %+v", wider)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the search for foreign clusters did not end")
	}
}

func (c cephHostLanding) Facts(block reconciliation.Block) (Facts, error) {
	return doubleFacts(c, block)
}
