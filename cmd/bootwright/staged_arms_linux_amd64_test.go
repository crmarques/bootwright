//go:build linux && amd64

package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Every capability that answers a staged destroy for its kept hosts answers
// one of the closed verdicts, under every host fate, for every block the
// planning corpus plans for it and for a block whose request cannot be read:
// a refusal always names its reason and no other verdict carries one.
func TestEveryKeptHostAnswerIsClosed(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	blocks := map[lifecycle.CapabilityBinding][]reconciliation.Block{}
	for _, input := range plannedCorpus(t) {
		for _, block := range input.plan.Plan.Blocks {
			binding := lifecycle.CapabilityBinding{Kind: block.Kind, Implementation: block.Implementation}
			blocks[binding] = append(blocks[binding], block)
		}
	}
	answered := 0
	for _, binding := range resolver.Bindings() {
		capability, found := resolver.Resolve(binding.Kind, binding.Implementation)
		answerer, answers := capability.(lifecycle.KeptHostAnswerer)
		if !found || !answers {
			continue
		}
		answered++
		key := lifecycle.CapabilityBinding{Kind: binding.Kind, Implementation: binding.Implementation}
		unreadable := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "unreadable", Kind: binding.Kind, Implementation: binding.Implementation, Request: []byte(`{}`)}}
		for _, block := range append(slices.Clone(blocks[key]), unreadable) {
			for _, fate := range []lifecycle.HostFate{lifecycle.HostsKept, lifecycle.HostsBlanked, lifecycle.HostsReleased} {
				for _, state := range []reconciliation.BlockState{reconciliation.BlockDone, reconciliation.BlockFailed, reconciliation.BlockUnknown, reconciliation.BlockPending} {
					answer := answerer.KeptHostsRefusal(block, lifecycle.RemovalRecords{State: state}, fate)
					closed := answer.Verdict == lifecycle.KeptRefused && answer.Reason != "" ||
						answer.Verdict == lifecycle.KeptAdmitted && answer.Reason == ""
					if !closed {
						t.Errorf("%s/%s answers %+v for %s, %s, %s", binding.Kind, binding.Implementation, answer, block.ID, fate, state)
					}
				}
			}
		}
	}
	if answered == 0 {
		t.Fatal("no capability answers for its kept hosts")
	}
}

// stagedArms renders what each Machine arm does in a staged scope, derived
// from the capabilities this build binds: whether its own step deletes or
// releases the Machine, and whether a kept Machine's root disk can be blanked.
func stagedArms(t *testing.T) string {
	t.Helper()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	var out strings.Builder
	out.WriteString("# staged destroy Machine arms\n")
	for _, binding := range resolver.Bindings() {
		capability, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "machine", Kind: binding.Kind, Implementation: binding.Implementation}}
		deletion, deletes := capability.(lifecycle.MachineDeletion)
		release, releases := capability.(lifecycle.MachineRelease)
		fate := ""
		switch {
		case deletes && deletion.DeletesMachine(block):
			fate = "deleted by its own step"
		case releases && release.ReleasesMachine(block):
			fate = "released by its own step"
		default:
			continue
		}
		reset := "kept virtual root disk refuses destroy.stage-keeps-host: no root disk reset"
		if _, resets := capability.(lifecycle.RootDiskReset); resets {
			reset = "kept virtual root disk blanked by " + capability.Contract().RootReset.Implementation
		} else if releases {
			reset = "kept physical disks refuse destroy.stage-keeps-host: no step blanks them"
		}
		fmt.Fprintf(&out, "%s %s\n  %s\n  %s\n", binding.Kind, binding.Implementation, fate, reset)
	}
	return out.String()
}

// The staged destroy's Machine arms, derived from this build's capabilities,
// match their golden, and every virtual arm whose kept root disk refuses has a
// row in the staged-destroy page's table of what a staged scope still refuses,
// and a kept vSphere Machine's root VMDK is blanked (B2117).
func TestTheStagedDestroyMachineArmsMatchTheirGolden(t *testing.T) {
	t.Parallel()
	arms := stagedArms(t)
	matchesTextGolden(t, "staged-arms", []byte(arms))
	page, err := os.ReadFile("../../specs/deferred/staged-destroy.md")
	if err != nil {
		t.Fatal(err)
	}
	const refusals = "## What a staged scope still refuses"
	start := strings.Index(string(page), refusals)
	if start < 0 {
		t.Fatalf("the staged-destroy page has no %q section", refusals)
	}
	var rows []string
	for _, line := range strings.Split(string(page)[start:], "\n") {
		if cells := strings.Split(line, "|"); len(cells) > 2 {
			rows = append(rows, cells[1]+"|"+cells[2])
		}
	}
	names := map[string]string{"machine-libvirt-v1": "libvirt", "machine-kubevirt-v1": "KubeVirt", "machine-vsphere-v1": "vSphere"}
	lines := strings.Split(arms, "\n")
	for index, line := range lines {
		arm, virtual := names[strings.TrimPrefix(line, "Machine ")]
		if !virtual || index+2 >= len(lines) || !strings.Contains(lines[index+2], "refuses destroy.stage-keeps-host") {
			continue
		}
		if !slices.ContainsFunc(rows, func(row string) bool {
			return strings.Contains(row, arm) && strings.Contains(row, "`destroy.stage-keeps-host`")
		}) {
			t.Errorf("the table of what a staged scope still refuses gives the %s arm's refusal no row", arm)
		}
	}
	if !strings.Contains(arms, "Machine machine-vsphere-v1\n  deleted by its own step\n  kept virtual root disk blanked by machine-vsphere-root-reset-v1\n") {
		t.Errorf("the derived arms do not blank a kept vSphere root VMDK:\n%s", arms)
	}
}
