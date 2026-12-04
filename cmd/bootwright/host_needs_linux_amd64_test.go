//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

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
			bound, _ := resolver.Resolve(block.Kind, block.Implementation)
			facts, _ := bound.Facts(block)
			if own, owns := ownLink(facts); owns && facts.PreStopRemoval {
				require(input.name, block, "pre-stop", []string{own.Machine})
			}
			if facts.OnlineRemoval && !retires(block) {
				require(input.name, block, "online", facts.Machines(lifecycle.RunsOn))
			}
			if facts.KeptOnline && !retires(block) {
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
	for _, rule := range []string{"pre-stop", "online", "kept-online", "online-retirement", "power-on impact"} {
		if counted[rule] == 0 {
			t.Errorf("no corpus removal holds an on need by the %s rule", rule)
		}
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
