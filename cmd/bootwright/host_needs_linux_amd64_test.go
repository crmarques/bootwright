//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type corpusRemoval struct {
	name    string
	removal lifecycle.PreviewedRemoval
}

func corpusRemovals(t *testing.T, resolver lifecycle.CapabilityResolver) []corpusRemoval {
	t.Helper()
	var removals []corpusRemoval
	for _, input := range plannedCorpus(t) {
		removal, err := lifecycle.RemovalPreview(context.Background(), resolver, input.plan.Plan, nil)
		if err != nil {
			t.Fatalf("%s: the removal refuses: %v", input.name, diagnostics.Of(err))
		}
		removals = append(removals, corpusRemoval{name: input.name, removal: removal})
	}
	return removals
}

func needsOf(block reconciliation.Block, power string) []string {
	var machines []string
	if block.Inverse != nil {
		for _, need := range block.Inverse.Hosts {
			if need.Power == power {
				machines = append(machines, need.Machine)
			}
		}
	}
	return machines
}

func ownLink(facts lifecycle.Facts) (lifecycle.HostLink, bool) {
	for _, link := range facts.Hosts {
		if link.Relation.Own() {
			return link, true
		}
	}
	return lifecycle.HostLink{}, false
}

func retires(block reconciliation.Block) bool {
	return block.Inverse != nil && len(block.Inverse.LeavesWith) != 0
}

// TestEveryMachineBlockDeclaresOffOnItself holds every corpus removal step
// whose binding realizes its Machine, and every step that covers its own
// Machine other than by a waiver, to a frozen off need on that Machine, and
// every frozen on need on a Machine to an order against each off need there.
func TestEveryMachineBlockDeclaresOffOnItself(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	realized, covered := 0, 0
	for _, input := range corpusRemovals(t, resolver) {
		for _, block := range input.removal.Plan.Blocks {
			if reconciliation.IsStopGate(block.BlockDefinition) {
				continue
			}
			bound, _ := resolver.Resolve(block.Kind, block.Implementation)
			off := needsOf(block, reconciliation.PowerOff)
			if bound.Contract().Role == capability.RealizesMachine {
				realized++
				if !slices.Contains(off, block.Object) {
					t.Errorf("%s: the Machine step %s needs %v off, not its Machine %s", input.name, block.ID, off, block.Object)
				}
			}
			facts, _ := bound.Facts(block)
			coverer, covers := bound.(lifecycle.HostCoverage)
			own, owns := ownLink(facts)
			if !covers || !owns || lifecycle.RecordedNoAction(block) {
				continue
			}
			if coverage := coverer.Coverage(block); reconciliation.KnownCoverage(coverage) && coverage != reconciliation.CoverageWaived {
				covered++
				if !slices.Contains(off, own.Machine) {
					t.Errorf("%s: the step %s covers %s of %s and needs %v off", input.name, block.ID, coverage, own.Machine, off)
				}
			}
		}
	}
	if realized == 0 || covered == 0 {
		t.Fatalf("the corpus holds %d realizing and %d covering steps", realized, covered)
	}
}

// TestEveryPoweringRemovalDeclaresItsOnNeed holds every corpus removal step
// that runs before the stop, online on hosts it does not retire with, keeps
// hosts online or retires managers online to a frozen on need on those
// Machines, and every power-on impact to an on need of its step.
func TestEveryPoweringRemovalDeclaresItsOnNeed(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	counted := map[string]int{}
	require := func(input string, block reconciliation.Block, rule string, machines []string) {
		on := needsOf(block, reconciliation.PowerOn)
		for _, machine := range machines {
			counted[rule]++
			if !slices.Contains(on, machine) {
				t.Errorf("%s: the step %s (%s) needs %v on, not %s", input, block.ID, rule, on, machine)
			}
		}
	}
	for _, input := range corpusRemovals(t, resolver) {
		for _, block := range input.removal.Plan.Blocks {
			if reconciliation.IsStopGate(block.BlockDefinition) {
				continue
			}
			bound, _ := resolver.Resolve(block.Kind, block.Implementation)
			facts, _ := bound.Facts(block)
			if own, owns := ownLink(facts); owns && facts.PreStopRemoval {
				require(input.name, block, "pre-stop", []string{own.Machine})
			}
			if facts.OnlineRemoval && !retires(block) {
				require(input.name, block, "online", facts.Machines(lifecycle.RunsOn))
			}
			if facts.KeptOnline && !retires(block) && len(block.Inverse.KeptHosts) != 0 {
				require(input.name, block, "kept-online", facts.OnlineKept)
			}
			require(input.name, block, "online-retirement", facts.OnlineRetirement)
			for _, impact := range block.Impacts {
				if machine, found := strings.CutPrefix(impact, "power-on "); found {
					require(input.name, block, "power-on impact", []string{machine})
				}
			}
		}
	}
	for _, rule := range []string{"pre-stop", "online", "online-retirement", "power-on impact"} {
		if counted[rule] == 0 {
			t.Errorf("no corpus removal holds an on need by the %s rule", rule)
		}
	}
}

// TestAWholeDestroyStepKeepsNoHostOnline holds a corpus removal step that
// keeps no host, which a whole destroy never does, to an on need only on
// Machines another rule of the column states: a Ceph host step whose root is
// erased never touches its host, so it needs it on for nothing.
func TestAWholeDestroyStepKeepsNoHostOnline(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	checked := 0
	for _, input := range corpusRemovals(t, resolver) {
		for _, block := range input.removal.Plan.Blocks {
			if reconciliation.IsStopGate(block.BlockDefinition) || block.Inverse == nil || len(block.Inverse.KeptHosts) != 0 {
				continue
			}
			bound, _ := resolver.Resolve(block.Kind, block.Implementation)
			facts, _ := bound.Facts(block)
			if !facts.KeptOnline || retires(block) {
				continue
			}
			stated := slices.Concat(facts.Machines(lifecycle.RunsOn), facts.OnlineRetirement)
			if retained, scoped := bound.(lifecycle.RetainedRootRelease); scoped {
				if releases, err := retained.ReleasesRetainedRoots(block); err == nil && releases {
					stated = append(stated, facts.OnlineKept...)
				}
			}
			if own, owns := ownLink(facts); owns && facts.PreStopRemoval {
				stated = append(stated, own.Machine)
			}
			for _, impact := range block.Impacts {
				if machine, found := strings.CutPrefix(impact, "power-on "); found {
					stated = append(stated, machine)
				}
			}
			for _, machine := range facts.OnlineKept {
				if checked++; slices.Contains(needsOf(block, reconciliation.PowerOn), machine) && !slices.Contains(stated, machine) {
					t.Errorf("%s: the step %s keeps no host and needs %s on for nothing its run does", input.name, block.ID, machine)
				}
			}
		}
	}
	if checked == 0 {
		t.Error("no corpus removal holds a kept-online step that keeps no host")
	}
}

// TestEnvHaWholeDestroyAddOnAndRetiredRemovalsNeedNoPower pins the column of
// environment-ha's whole destroy: add-on removals and the retired Ceph
// consumer, host and pool steps need no power, the Ceph cluster needs only
// its online-retirement hosts running, and the removal raises no power
// conflict.
func TestEnvHaWholeDestroyAddOnAndRetiredRemovalsNeedNoPower(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	corpus := plannedCorpus(t)
	index := slices.IndexFunc(corpus, func(p plannedExample) bool { return p.name == "env-ha-shape" })
	if index < 0 {
		t.Fatal("env-ha-shape does not plan")
	}
	removal, err := lifecycle.RemovalPreview(context.Background(), resolver, corpus[index].plan.Plan, nil)
	if err != nil {
		t.Fatalf("the whole destroy refuses: %v", diagnostics.Of(err))
	}
	quiet, firewalls := 0, 0
	for _, block := range removal.Plan.Blocks {
		on := needsOf(block, reconciliation.PowerOn)
		switch {
		case strings.HasPrefix(block.ID, "addon-"), retires(block) && (strings.HasPrefix(block.ID, "ceph-consumer-") || strings.HasPrefix(block.ID, "ceph-host-") || strings.HasPrefix(block.ID, "ceph-pool-")):
			quiet++
			if len(on) != 0 {
				t.Errorf("the step %s needs %v on", block.ID, on)
			}
		case block.ID == "ceph-cluster-ceph-shape":
			bound, _ := resolver.Resolve(block.Kind, block.Implementation)
			facts, _ := bound.Facts(block)
			if len(facts.OnlineRetirement) != 6 || !slices.Equal(on, slices.Sorted(slices.Values(facts.OnlineRetirement))) {
				t.Errorf("the Ceph cluster needs %v on, want its online-retirement hosts %v", on, facts.OnlineRetirement)
			}
		case strings.HasPrefix(block.ID, "os-firewall-") && !strings.HasPrefix(block.ID, "os-firewall-prepare-"):
			firewalls++
			if len(on) == 0 {
				t.Errorf("the firewall step %s needs no Machine on", block.ID)
			}
		}
	}
	if quiet == 0 || firewalls != 8 {
		t.Fatalf("env-ha-shape holds %d quiet add-on or retired steps and %d firewall steps, want some and eight", quiet, firewalls)
	}
}

// TestTheLargestRemovalFitsItsHostColumnInOnePlan freezes the removal of the
// largest corpus plan and holds its encoding, host column included, within
// the plan record's bound.
func TestTheLargestRemovalFitsItsHostColumnInOnePlan(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	largest, rows := 0, 0
	for _, input := range corpusRemovals(t, resolver) {
		encoded, err := json.Marshal(input.removal.Plan)
		if err != nil {
			t.Fatal(err)
		}
		largest = max(largest, len(encoded))
		for _, block := range input.removal.Plan.Blocks {
			if block.Inverse != nil {
				rows += len(block.Inverse.Hosts) + len(block.Inverse.Influence)
			}
		}
	}
	if rows == 0 || largest > operationstore.MaxPlanBytes {
		t.Fatalf("the largest corpus removal encodes %d bytes over %d host column rows, against a bound of %d", largest, rows, operationstore.MaxPlanBytes)
	}
}

// TestAContainedMachineNeedsItsContainerNodesOnNotItself pins the online
// removal of lab-kubevirt-nested's virtual machines: each needs the node
// Machines of the cluster containing it on, and never itself, which it
// deletes.
func TestAContainedMachineNeedsItsContainerNodesOnNotItself(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	contained := 0
	for _, input := range corpusRemovals(t, resolver) {
		if input.name != "lab-kubevirt-nested" {
			continue
		}
		for _, block := range input.removal.Plan.Blocks {
			if !strings.HasPrefix(block.ID, "machine-child-") {
				continue
			}
			contained++
			if on := needsOf(block, reconciliation.PowerOn); !slices.Equal(on, []string{"host-01", "host-02", "host-03"}) {
				t.Errorf("the contained Machine step %s needs %v on, want its container's nodes host-01 to host-03", block.ID, on)
			}
		}
	}
	if contained != 3 {
		t.Fatalf("lab-kubevirt-nested holds %d contained Machine steps, want three", contained)
	}
}

// fortyEightPhysicalNodes is lab-physical grown to the forty-eight physical
// nodes of the agent installation's state envelope: three control-plane and
// forty-five worker nodes, each on its own Redfish Machine.
func fortyEightPhysicalNodes(t *testing.T) desiredstate.Sources {
	t.Helper()
	sources := exampleDirectory(t, "lab-physical")
	var nodes strings.Builder
	nodes.WriteString("  nodes:\n")
	for index := 1; index <= 48; index++ {
		role, name := "worker", fmt.Sprintf("worker-%d", index-4)
		if index <= 3 {
			role, name = "controlPlane", fmt.Sprintf("master-%d", index-1)
		}
		fmt.Fprintf(&nodes, "    - name: %s\n      role: %s\n      machineRef: physical-%02d\n\n", name, role, index)
	}
	var template desiredstate.SourceFile
	for index, file := range sources.Files {
		switch filepath.Base(file.Path()) {
		case "cluster.yaml":
			body := string(file.Bytes())
			at := strings.Index(body, "  nodes:\n")
			if at < 0 {
				t.Fatalf("%s names no nodes", file.Path())
			}
			sources.Files[index] = desiredstate.NewSourceFile(file.Path(), []byte(body[:at]+nodes.String()))
		case "physical-05.yaml":
			template = file
		}
	}
	if template.Size() == 0 {
		t.Fatal("lab-physical holds no physical-05 Machine")
	}
	for index := 6; index <= 48; index++ {
		body := string(template.Bytes())
		for _, swap := range [][2]string{
			{"physical-05", fmt.Sprintf("physical-%02d", index)},
			{"bmc-05", fmt.Sprintf("bmc-%02d", index)},
			{"52:54:00:9a:1b:05", fmt.Sprintf("52:54:00:9a:1b:%02x", index)},
			{"0x500000000000f005", fmt.Sprintf("0x500000000000f%03x", index)},
			{"198.51.100.25", fmt.Sprintf("198.51.100.%d", 20+index)},
		} {
			body = strings.ReplaceAll(body, swap[0], swap[1])
		}
		sources.Files = append(sources.Files, desiredstate.NewSourceFile(filepath.Join(filepath.Dir(template.Path()), fmt.Sprintf("physical-%02d.yaml", index)), []byte(body)))
	}
	return sources
}

// TestAFortyEightNodePhysicalRemovalFitsItsHostColumnInOnePlan freezes the
// whole destroy of a forty-eight-node physical cluster through the real
// resolver and holds its plan, host column included, within the plan
// record's bound, with every Machine needed off by its own step.
func TestAFortyEightNodePhysicalRemovalFitsItsHostColumnInOnePlan(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	state, _, err := compiledAcceptance(fortyEightPhysicalNodes(t))
	if err != nil {
		t.Fatalf("the forty-eight-node input does not compile: %v", diagnostics.Of(err))
	}
	frozen, err := lifecycle.PlanOffline(context.Background(), resolver, offlineOptions(), lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: "lab-physical-48"}, state, nil)
	if err != nil {
		t.Fatalf("the forty-eight-node input does not plan: %v", diagnostics.Of(err))
	}
	removal, err := lifecycle.RemovalPreview(context.Background(), resolver, frozen.Plan, nil)
	if err != nil {
		t.Fatalf("the forty-eight-node destroy refuses: %v", diagnostics.Of(err))
	}
	off := map[string]bool{}
	for _, block := range removal.Plan.Blocks {
		for _, machine := range needsOf(block, reconciliation.PowerOff) {
			if block.Object == machine {
				off[machine] = true
			}
		}
	}
	encoded, err := json.Marshal(removal.Plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(off) != 48 || len(encoded) > operationstore.MaxPlanBytes {
		t.Fatalf("the forty-eight-node destroy needs %d Machines off by their own step and encodes %d bytes, against a bound of %d", len(off), len(encoded), operationstore.MaxPlanBytes)
	}
	t.Logf("the forty-eight-node destroy encodes %d of %d bytes", len(encoded), operationstore.MaxPlanBytes)
}

// Every corpus apply block carries its host column: a realizing Machine step
// needs its own Machine off, a step that declares off entry power needs off
// only Machines it boots (its own Machine, one its groups name or one a
// Machine step it depends on realizes), a running
// step never needs one off, and only a Machine a step of the plan realizes is
// ever an on target.
func TestEveryMachineBlockDeclaresOffOnItselfInItsApplyColumn(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	realized, started := 0, 0
	for _, input := range plannedCorpus(t) {
		managed := map[string]bool{}
		for _, block := range input.plan.Plan.Blocks {
			if bound, _ := resolver.Resolve(block.Kind, block.Implementation); bound.Contract().Role == capability.RealizesMachine {
				managed[block.Object] = true
			}
		}
		for _, block := range input.plan.Plan.Blocks {
			if block.Hosts == nil {
				t.Errorf("%s: the apply block %s carries no host column", input.name, block.ID)
				continue
			}
			bound, _ := resolver.Resolve(block.Kind, block.Implementation)
			entry := bound.Contract().EntryPower
			boots := []string{block.Object}
			for _, group := range block.Groups {
				boots = append(boots, group.Machines...)
			}
			for _, id := range block.Dependencies {
				if dependency, found := input.plan.Plan.Block(id); found && dependency.Kind == "Machine" {
					boots = append(boots, dependency.Object)
				}
			}
			for _, row := range *block.Hosts {
				switch {
				case row.Power == reconciliation.PowerOff && !slices.Contains(boots, row.Machine):
					t.Errorf("%s: the step %s needs Machine/%s off, which it does not boot", input.name, block.ID, row.Machine)
				case entry == capability.EntryRunning && row.Power == reconciliation.PowerOff:
					t.Errorf("%s: the running step %s needs Machine/%s off", input.name, block.ID, row.Machine)
				case row.Power == reconciliation.PowerOn && !managed[row.Machine]:
					t.Errorf("%s: the step %s starts Machine/%s, which no step of the plan realizes", input.name, block.ID, row.Machine)
				case row.Power == reconciliation.PowerOn:
					started++
				}
			}
			if bound.Contract().Role == capability.RealizesMachine {
				realized++
				if !slices.Contains(*block.Hosts, reconciliation.ApplyHost{Machine: block.Object, Power: reconciliation.PowerOff, Placed: true}) {
					t.Errorf("%s: the Machine step %s freezes %v, not its Machine %s off", input.name, block.ID, *block.Hosts, block.Object)
				}
			}
		}
	}
	if realized == 0 || started == 0 {
		t.Fatalf("the corpus holds %d realizing steps and %d on needs", realized, started)
	}
}

// A step that boots its own Machines needs only those off: a child Machine
// and the child cluster's installation on lab-kubevirt-nested need the
// child Machines off and never the hosting cluster's nodes, which run the
// child virtual machines.
func TestANestedStepNeedsOnlyItsBootHostsOff(t *testing.T) {
	t.Parallel()
	checked := 0
	for _, input := range plannedCorpus(t) {
		if input.name != "lab-kubevirt-nested" {
			continue
		}
		hosting := []string{"host-01", "host-02", "host-03"}
		for id, booted := range map[string][]string{
			"machine-child-01":      {"child-01"},
			"machine-child-02":      {"child-02"},
			"machine-child-03":      {"child-03"},
			"cluster-install-child": {"child-01", "child-02", "child-03"},
		} {
			block, found := input.plan.Plan.Block(id)
			if !found || block.Hosts == nil {
				t.Fatalf("the nested plan holds no frozen %s", id)
			}
			checked++
			for _, row := range *block.Hosts {
				switch {
				case slices.Contains(booted, row.Machine) && row.Power != reconciliation.PowerOff:
					t.Errorf("%s needs its boot host %s %s", id, row.Machine, row.Power)
				case slices.Contains(hosting, row.Machine) && row.Power == reconciliation.PowerOff:
					t.Errorf("%s needs the hosting node %s %s", id, row.Machine, row.Power)
				}
			}
		}
	}
	if checked != 4 {
		t.Fatalf("checked %d nested steps", checked)
	}
}

// Every corpus input and every discovery input planned in full freezes, and
// its apply order puts each step needing a Machine on and each step needing
// that Machine off one before the other.
func TestNoCorpusApplyPlanHasAPowerConflict(t *testing.T) {
	t.Parallel()
	plans := map[string]reconciliation.Plan{}
	for _, input := range plannedCorpus(t) {
		plans[input.name] = input.plan.Plan
	}
	discovery := preparationInputs(t)
	discovery["env-ha-shape+discovery"] = envHaShapeDiscovery(t)
	for name, state := range discovery {
		plans[name] = fullDiscoveryPlan(t, name, state)
	}
	pairs := 0
	for name, plan := range plans {
		for _, conflict := range unorderedPowerNeeds(plan, &pairs) {
			t.Errorf("%s: %s", name, conflict)
		}
	}
	if pairs == 0 {
		t.Fatal("no plan holds an on and an off need on one Machine")
	}
}

func unorderedPowerNeeds(plan reconciliation.Plan, pairs *int) []string {
	ancestors := map[string]map[string]bool{}
	var visit func(string) map[string]bool
	visit = func(id string) map[string]bool {
		if found, done := ancestors[id]; done {
			return found
		}
		found := map[string]bool{}
		ancestors[id] = found
		block, _ := plan.Block(id)
		for _, dependency := range block.Dependencies {
			found[dependency] = true
			for ancestor := range visit(dependency) {
				found[ancestor] = true
			}
		}
		return found
	}
	needs := map[string]map[string][]string{}
	for _, block := range plan.Blocks {
		if block.Hosts == nil {
			continue
		}
		for _, row := range *block.Hosts {
			if needs[row.Machine] == nil {
				needs[row.Machine] = map[string][]string{}
			}
			needs[row.Machine][row.Power] = append(needs[row.Machine][row.Power], block.ID)
		}
	}
	var conflicts []string
	for machine, byPower := range needs {
		for _, on := range byPower[reconciliation.PowerOn] {
			for _, off := range byPower[reconciliation.PowerOff] {
				*pairs++
				if on != off && !visit(on)[off] && !visit(off)[on] {
					conflicts = append(conflicts, fmt.Sprintf("%s needs Machine/%s on and %s needs it off, unordered", on, machine, off))
				}
			}
		}
	}
	slices.Sort(conflicts)
	return conflicts
}
