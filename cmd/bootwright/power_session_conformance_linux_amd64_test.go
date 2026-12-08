//go:build linux && amd64

package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// powerImpacts are the power-on and power-off impacts of one removal step.
func powerImpacts(block reconciliation.Block) []string {
	var impacts []string
	for _, impact := range block.Impacts {
		if strings.HasPrefix(impact, "power-on ") || strings.HasPrefix(impact, "power-off ") {
			impacts = append(impacts, impact)
		}
	}
	slices.Sort(impacts)
	return impacts
}

// TestEveryPowerImpactIsRenderedFromAnOnRow holds every corpus removal step's
// power impacts to exactly one power-on and one power-off impact per on row of
// its frozen column: the engine renders them, and a step with no on row
// carries none.
func TestEveryPowerImpactIsRenderedFromAnOnRow(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	rendered := 0
	for _, input := range corpusRemovals(t, resolver) {
		for _, block := range input.removal.Plan.Blocks {
			var want []string
			for _, machine := range needsOf(block, reconciliation.PowerOn) {
				want = append(want, "power-on "+machine, "power-off "+machine)
			}
			slices.Sort(want)
			want = slices.Compact(want)
			rendered += len(want)
			if got := powerImpacts(block); !slices.Equal(got, want) {
				t.Errorf("%s: the step %s carries the power impacts %v, want %v from its on rows", input.name, block.ID, got, want)
			}
		}
	}
	if rendered == 0 {
		t.Fatal("no corpus removal renders a power impact")
	}
}

// powerReason names why a removal step's column needs a Machine on, by the
// fact that states it, so the reviewed golden says which rule each start
// comes from.
func powerReason(resolver lifecycle.CapabilityResolver, plan reconciliation.Plan, block reconciliation.Block, machine string) string {
	bound, _ := resolver.Resolve(block.Kind, block.Implementation)
	facts, _ := bound.Facts(block)
	switch own, owns := ownLink(facts); {
	case owns && own.Machine == machine && facts.PreStopRemoval:
		return "pre-stop"
	case facts.OnlineRemoval && slices.Contains(facts.Machines(lifecycle.RunsOn), machine):
		return "online"
	case slices.Contains(facts.OnlineRetirement, machine):
		return "online-retirement"
	case slices.Contains(facts.OnlineKept, machine):
		return "kept-online"
	}
	for _, candidate := range plan.Blocks {
		if candidate.ID != block.ID && slices.Contains(candidate.Dependencies, block.ID) {
			return "follows"
		}
	}
	return "other"
}

// TestTheSessionStartsWhatTheBracketsStarted pins, for every corpus destroy,
// each step's Machines the power session holds on and the rule that needs
// each, in a reviewed golden. It replaces the four capability power brackets
// and the hosted start: each start the brackets did not make is a named
// difference there (B2344, B2347, sign-on, SMB, consumer and replication
// rows).
func TestTheSessionStartsWhatTheBracketsStarted(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	var lines []string
	for _, input := range corpusRemovals(t, resolver) {
		for _, block := range input.removal.Plan.Blocks {
			for _, machine := range needsOf(block, reconciliation.PowerOn) {
				lines = append(lines, fmt.Sprintf("%s %s %s %s", input.name, block.ID, machine, powerReason(resolver, input.removal.Plan, block, machine)))
			}
		}
	}
	if len(lines) == 0 {
		t.Fatal("no corpus destroy holds a Machine on")
	}
	matchesTextGolden(t, filepath.Join("power", "session-starts"), []byte(strings.Join(lines, "\n")+"\n"))
}

// TestTheStartAgainLinesAreTheColumn holds the destroy preview's Machines that
// Bootwright powers on and off again to the on rows of its unfinished steps,
// in plan order, for a walked input with online removals.
func TestTheStartAgainLinesAreTheColumn(t *testing.T) {
	t.Parallel()
	input := "libvirt-3-nodes-ceph"
	walkSkip(t, input)
	engine := walkOf(t, input)
	engine.applyWhole()
	planned, preview := engine.previewDestroy()
	var want []string
	for _, block := range preview.Plan.Blocks {
		for _, machine := range needsOf(block, reconciliation.PowerOn) {
			if !slices.Contains(want, machine) {
				want = append(want, machine)
			}
		}
	}
	if len(want) == 0 {
		t.Fatalf("%s: the destroy holds no Machine on", input)
	}
	if !slices.Equal(planned.PowerOffAfterOnline, want) {
		t.Errorf("%s: the preview powers on and off again %v, want the column's %v", input, planned.PowerOffAfterOnline, want)
	}
}

// TestEveryApplyPowerImpactIsTheStepsOwnBoot holds every corpus apply step's
// power impact to a Machine its frozen apply host column needs off: the
// step boots that Machine itself, as an installation or a disk discovery
// does. A kept Machine an on row needs is started only by the engine's power
// session, which the preview lists under powersOn, never by an impact.
func TestEveryApplyPowerImpactIsTheStepsOwnBoot(t *testing.T) {
	t.Parallel()
	boots := 0
	for _, input := range plannedCorpus(t) {
		for _, block := range input.plan.Plan.Blocks {
			for _, impact := range powerImpacts(block) {
				machine := strings.Fields(impact)[1]
				boots++
				if block.Hosts == nil || !slices.Contains(*block.Hosts, reconciliation.ApplyHost{Machine: machine, Power: reconciliation.PowerOff, Placed: true}) &&
					!slices.Contains(*block.Hosts, reconciliation.ApplyHost{Machine: machine, Power: reconciliation.PowerOff}) {
					t.Errorf("%s: the apply step %s carries %q, but its frozen column does not need %s off", input.name, block.ID, impact, machine)
				}
			}
		}
	}
	if boots == 0 {
		t.Fatal("no corpus apply step boots a Machine")
	}
}
