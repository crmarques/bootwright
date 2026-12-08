package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

type powerClusterNodes struct{ Capability }

func (powerClusterNodes) Contract() capability.Contract { return capability.Contract{} }

func (powerClusterNodes) nodeMachines(reconciliation.Block) ([]string, error) {
	return []string{"node-b", "node-a"}, nil
}

type powerCephHosts struct {
	Capability
	hosts []string
}

func (powerCephHosts) Contract() capability.Contract { return capability.Contract{} }

func (c powerCephHosts) hostMachines(reconciliation.Block) ([]string, error) {
	return c.hosts, nil
}

type powerEntry struct {
	Capability
	entry capability.EntryPower
}

func (c powerEntry) Contract() capability.Contract { return capability.Contract{EntryPower: c.entry} }

type reachMachineCapability struct{ Capability }

func (reachMachineCapability) Contract() capability.Contract { return capability.Contract{} }

func reachBlock(id, kind, implementation, object string, stage reconciliation.Stage, owners []string, dependencies ...string) reconciliation.Block {
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: id, Kind: kind, Implementation: implementation, Object: object, Stage: stage, ClusterOwners: owners, Dependencies: dependencies}}
}

// reachFixture is an add-on of cluster edge, whose installation runs on
// node-a and node-b, using a consumer of the Ceph cluster ceph hosted on
// ceph-1, and a sign-on of that Ceph cluster, ordered after the add-on when it
// needs ceph-1 off. With converged, node-a is also a Ceph host.
func reachFixture(addon, signon capability.EntryPower, converged bool) (Service, reconciliation.Plan) {
	hosts := []string{"ceph-1"}
	if converged {
		hosts = append(hosts, "node-a")
	}
	resolver := keptResolver{
		{Kind: "Machine", Implementation: "node-machine-v1", Family: reconciliation.ManagedMachineFamily}: reachMachineCapability{},
		{Kind: "OpenShiftCluster", Implementation: "install-v1"}:                                          powerClusterNodes{},
		{Kind: "CephCluster", Implementation: "ceph-host-v1"}:                                             powerCephHosts{hosts: hosts},
		{Kind: "CephConsumer", Implementation: "consumer-v1"}:                                             powerEntry{entry: capability.EntryRunning},
		{Kind: "ClusterAddonBinding", Implementation: "addon-v1"}:                                         powerEntry{entry: addon},
		{Kind: "CephSignOn", Implementation: "signon-v1"}:                                                 powerEntry{entry: signon},
	}
	plan := reconciliation.Plan{Blocks: []reconciliation.Block{
		reachBlock("machine-node-a", "Machine", "node-machine-v1", "node-a", reconciliation.StageMachines, nil),
		reachBlock("machine-node-b", "Machine", "node-machine-v1", "node-b", reconciliation.StageMachines, nil),
		reachBlock("machine-ceph-1", "Machine", "node-machine-v1", "ceph-1", reconciliation.StageMachines, nil),
		reachBlock("install", "OpenShiftCluster", "install-v1", "edge", reconciliation.StageClusters, nil, "machine-node-a", "machine-node-b"),
		reachBlock("ceph-host", "CephCluster", "ceph-host-v1", "ceph", reconciliation.StageClusters, nil, "machine-ceph-1"),
		reachBlock("consumer", "CephConsumer", "consumer-v1", "edge-storage", reconciliation.StageClusters, []string{"ceph"}, "ceph-host"),
		reachBlock("addon", "ClusterAddonBinding", "addon-v1", "fdf", reconciliation.StageAddOns, []string{"edge"}, "install", "consumer"),
		reachBlock("signon", "CephSignOn", "signon-v1", "sso", reconciliation.StageClusters, []string{"ceph"}, "ceph-host"),
	}}
	if converged {
		plan.Blocks[4].Dependencies = append(plan.Blocks[4].Dependencies, "machine-node-a")
	}
	if signon == capability.EntryOff {
		plan.Blocks[7].Dependencies = append(plan.Blocks[7].Dependencies, "addon")
	}
	service := Service{capabilities: resolver}
	return service, frozenReach(service, plan)
}

func frozenReach(service Service, plan reconciliation.Plan) reconciliation.Plan {
	plan.Verb = reconciliation.Apply
	frozen, err := service.withApplyColumn(plan, plan)
	if err != nil {
		panic(diagnostics.Of(err))
	}
	return frozen
}

// An add-on lands only on its own cluster's nodes and uses the Ceph hosts of
// the consumer another cluster owns; it reaches both. A converged node that is
// also a Ceph host is where the Ceph steps land, and still where the add-on
// lands through its own installation.
func TestPlacementStopsAtAStepOfAnotherCluster(t *testing.T) {
	t.Parallel()
	for _, converged := range []bool{false, true} {
		_, plan := reachFixture(capability.EntryRunning, capability.EntryRunning, converged)
		addon, _ := plan.Block("addon")
		placement, err := landsOn(addon)
		if err != nil || !slices.Equal(placement, []string{"node-a", "node-b"}) {
			t.Fatalf("converged %v: the add-on lands on %v (%v)", converged, placement, err)
		}
		reach, err := reachedBy(addon)
		if err != nil || !slices.Equal(reach, []string{"ceph-1", "node-a", "node-b"}) {
			t.Fatalf("converged %v: the add-on reaches %v (%v)", converged, reach, err)
		}
		consumer, _ := plan.Block("consumer")
		want := []string{"ceph-1"}
		if converged {
			want = []string{"ceph-1", "node-a"}
		}
		if placement, err := landsOn(consumer); err != nil || !slices.Equal(placement, want) {
			t.Fatalf("converged %v: the consumer lands on %v (%v)", converged, placement, err)
		}
	}
}

func reachExecution(service Service, plan reconciliation.Plan, id, current string, started *[]string) Execution {
	block, _ := plan.Block(id)
	execution := Execution{Context: "lab", Block: block, PowerMachine: func(_ context.Context, name string, on bool) error {
		if !on {
			panic("an added step stopped a Machine")
		}
		*started = append(*started, name)
		return nil
	}}
	for _, proved := range plan.Blocks {
		if proved.ID == id {
			continue
		}
		operation := "apply-1"
		if proved.Object == "node-b" {
			operation = current
		}
		execution.ApplyProved = append(execution.ApplyProved, BlockEvidence{Operation: operation, Block: proved, Kind: proved.Kind, Object: proved.Object, Implementation: proved.Implementation, State: reconciliation.BlockDone})
	}
	return execution
}

// An added step that needs its Machines running starts, before it runs, each
// kept managed Machine it reaches: an fdf binding its cluster's nodes and the
// Ceph hosts behind its consumer, a sign-on its Ceph hosts. A Machine this
// operation itself proved is left to its own steps, a step that powers its
// Machines itself or declares nothing starts none, and a Machine that does not
// start refuses lifecycle.start-power naming it and the step.
func TestAnAddedStepStartsTheKeptMachinesItReaches(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		block string
		entry capability.EntryPower
		want  []string
	}{
		"an fdf binding":             {block: "addon", entry: capability.EntryRunning, want: []string{"ceph-1", "node-a"}},
		"a sign-on":                  {block: "signon", entry: capability.EntryRunning, want: []string{"ceph-1"}},
		"an off step":                {block: "addon", entry: capability.EntryOff},
		"an undeclared":              {block: "addon"},
		"an off sign-on":             {block: "signon", entry: capability.EntryOff},
		"an undeclared installation": {block: "install", entry: capability.EntryRunning},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			service, plan := reachFixture(test.entry, test.entry, false)
			var started []string
			if err := service.startReach(context.Background(), reachExecution(service, plan, test.block, "apply-2", &started), "apply-2"); err != nil || !slices.Equal(started, test.want) {
				t.Fatalf("started %v, error %v; want %v", started, err, test.want)
			}
		})
	}

	service, plan := reachFixture(capability.EntryRunning, capability.EntryRunning, false)
	var started []string
	execution := reachExecution(service, plan, "addon", "apply-2", &started)
	execution.PowerMachine = func(_ context.Context, name string, _ bool) error {
		if name == "ceph-1" {
			return errors.New("management controller unreachable")
		}
		return nil
	}
	err := service.startReach(context.Background(), execution, "apply-2")
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != startPowerRefused.Code ||
		!strings.Contains(reported[0].Message, "Machine/ceph-1, which addon needs running") || !strings.Contains(reported[0].Message, "management controller unreachable") {
		t.Fatalf("a Machine that does not start returned %v", reported)
	}
}

// The restore and the addition read one reach table: the restore proves off
// every kept managed Machine an added step reaches unless the staged destroy
// froze it running, and an addition shows the kept Machines it starts for
// each step that needs them running.
func TestRestoreAndAdditionShareOneReachTable(t *testing.T) {
	t.Parallel()
	service, lineage := reachFixture(capability.EntryRunning, capability.EntryOff, false)
	added := reconciliation.Plan{Blocks: []reconciliation.Block{}}
	for _, id := range []string{"addon", "signon"} {
		block, _ := lineage.Block(id)
		added.Blocks = append(added.Blocks, block)
	}
	restore := operationPlan{verb: reconciliation.Apply, fresh: true, predecessor: "apply-1", restores: "destroy-1", plan: added, lineagePlan: lineage, running: []string{"node-b"}}
	targets, err := service.powerTargets(restore)
	var proved []string
	for _, target := range targets {
		proved = append(proved, target.Object)
	}
	if err != nil || !slices.Equal(proved, []string{"ceph-1", "node-a"}) {
		t.Fatalf("the restore proves off %v (%v)", proved, err)
	}
	addition := restore
	addition.restores, addition.running = "", nil
	lines, err := service.powersOn(addition)
	if err != nil || !slices.Equal(lines, []string{"Machine/ceph-1 for addon", "Machine/node-a for addon", "Machine/node-b for addon"}) {
		t.Fatalf("the addition shows %v (%v)", lines, err)
	}
	if restored, err := service.powersOn(restore); err != nil || !slices.Equal(restored, lines) {
		t.Fatalf("the restore shows %v, the addition %v (%v)", restored, lines, err)
	}
	destroy := addition
	destroy.verb = reconciliation.Destroy
	if lines, err := service.powersOn(destroy); err != nil || len(lines) != 0 {
		t.Fatalf("a destroy shows %v (%v)", lines, err)
	}
}

// A provided Machine the added step reaches is no managed power target, so
// the start set never names it, even when an earlier apply proved it.
func TestAnAddedStepNeverStartsAProvidedMachine(t *testing.T) {
	t.Parallel()
	service, plan := reachFixture(capability.EntryRunning, capability.EntryRunning, false)
	resolver := service.capabilities.(keptResolver)
	resolver[CapabilityBinding{Kind: "Machine", Implementation: "provided-machine-v1"}] = providedReachMachine{}
	resolver[CapabilityBinding{Kind: "CephCluster", Implementation: "ceph-host-v1"}] = powerCephHosts{hosts: []string{"ceph-1", "provided-1"}}
	plan.Blocks = append(plan.Blocks, reachBlock("machine-provided-1", "Machine", "provided-machine-v1", "provided-1", reconciliation.StageMachines, nil))
	for index := range plan.Blocks {
		if plan.Blocks[index].ID == "ceph-host" {
			plan.Blocks[index].Dependencies = append(plan.Blocks[index].Dependencies, "machine-provided-1")
		}
	}
	plan = frozenReach(service, plan)
	if reach, err := reachedBy(plan.Blocks[6]); err != nil || !slices.Contains(reach, "provided-1") {
		t.Fatalf("the add-on reaches %v (%v), want the provided Machine among them", reach, err)
	}
	var started []string
	if err := service.startReach(context.Background(), reachExecution(service, plan, "addon", "apply-2", &started), "apply-2"); err != nil ||
		!slices.Equal(started, []string{"ceph-1", "node-a"}) {
		t.Fatalf("started %v (%v), want only the managed Machines", started, err)
	}
}

func (c powerClusterNodes) Facts(block reconciliation.Block) (Facts, error) {
	return doubleFacts(c, block)
}

func (c powerCephHosts) Facts(block reconciliation.Block) (Facts, error) {
	return doubleFacts(c, block)
}

func (c powerEntry) Facts(block reconciliation.Block) (Facts, error) { return ownFacts(c, block), nil }

func (c reachMachineCapability) Facts(block reconciliation.Block) (Facts, error) {
	return ownFacts(c, block), nil
}

func (reachMachineCapability) hostRelation() HostRelation { return Realizes }

// providedReachMachine is a provided Machine's step, which prepares its host and realizes none.
type providedReachMachine struct{ reachMachineCapability }

func (c providedReachMachine) Facts(block reconciliation.Block) (Facts, error) {
	return ownFacts(c, block), nil
}

func (providedReachMachine) hostRelation() HostRelation { return Prepares }
