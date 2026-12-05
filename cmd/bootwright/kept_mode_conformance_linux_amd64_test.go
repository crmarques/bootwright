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
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// keptModeRow is one frozen kept or released mode exercised over a corpus
// input on its emulated arm: the staged floor, the apply records the kept
// answer reads, the step's frozen modes and the decision keptHosts reaches.
type keptModeRow struct {
	name, input        string
	floor              reconciliation.Stage
	records            map[string]lifecycle.RemovalRecords
	step               string
	onKept, onReleased string
	hosts, blanks      []string
	power, refusal     string
}

// TestEachKeptModeConformsOnTheEmulatedArms runs each kept and released mode
// through the production bindings over the planning corpus: the staged scope
// keptHosts admits or refuses, and the removal it freezes, state the mode the
// engine derived and the decision that mode implies.
func TestEachKeptModeConformsOnTheEmulatedArms(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	inputs := map[string]reconciliation.Plan{}
	for _, input := range plannedCorpus(t) {
		inputs[input.name] = input.plan.Plan
	}
	booted := lifecycle.RemovalRecords{State: reconciliation.BlockDone, Preparations: []json.RawMessage{json.RawMessage(`{"boot":true}`)}}
	used := lifecycle.RemovalRecords{State: reconciliation.BlockDone, Completed: true}
	cephUsed := map[string]lifecycle.RemovalRecords{}
	for _, block := range inputs["libvirt-3-nodes-ceph"].Blocks {
		if strings.HasPrefix(block.ID, "ceph-") {
			cephUsed[block.ID] = used
		}
	}
	nodes := []string{"kubevirt-01", "kubevirt-02", "kubevirt-03", "kubevirt-04", "kubevirt-05"}
	cephHosts := []string{"rhel-01", "rhel-02", "rhel-03"}
	for _, row := range []keptModeRow{
		{name: "untouched", input: "lab-rhel+provided-hostname", floor: reconciliation.StageMachines, step: "os-hostname-witness",
			onKept: reconciliation.OnKeptUntouched, onReleased: reconciliation.OnReleasedLeaves},
		{name: "records", input: "lab-sno", floor: reconciliation.StageClusters, step: "cluster-install-sno",
			onKept: reconciliation.OnKeptRecords, onReleased: reconciliation.OnReleasedLeaves, hosts: []string{"sno-01"}, power: "off"},
		{name: "blank after a boot on libvirt", input: "lab-sno", floor: reconciliation.StageClusters, records: map[string]lifecycle.RemovalRecords{"cluster-install-sno": booted},
			step: "cluster-install-sno", onKept: reconciliation.OnKeptRecords, onReleased: reconciliation.OnReleasedLeaves, hosts: []string{"sno-01"}, blanks: []string{"sno-01"}, power: "off"},
		{name: "blank after a boot on kubevirt", input: "lab-kubevirt", floor: reconciliation.StageClusters, records: map[string]lifecycle.RemovalRecords{"cluster-install-kubevirt": booted},
			step: "cluster-install-kubevirt", onKept: reconciliation.OnKeptRecords, onReleased: reconciliation.OnReleasedLeaves, hosts: nodes, blanks: nodes, power: "off"},
		{name: "online", input: "libvirt-3-nodes-ceph", floor: reconciliation.StageClusters, step: "ceph-cluster-ceph-lab",
			onKept: reconciliation.OnKeptOnline, onReleased: reconciliation.OnReleasedRefuses, hosts: cephHosts, power: "on"},
		{name: "refused by the record answer", input: "libvirt-3-nodes-ceph", floor: reconciliation.StageClusters, records: cephUsed,
			step: "ceph-cluster-ceph-lab", onKept: reconciliation.OnKeptOnline, onReleased: reconciliation.OnReleasedLeaves, refusal: "(B491)"},
		{name: "with its cluster", input: "lab-sno-metallb", floor: reconciliation.StageClusters, step: "addon-metallb-sno",
			onKept: reconciliation.OnKeptWithCluster, onReleased: reconciliation.OnReleasedLeaves},
		{name: "with its cluster kept", input: "lab-sno-metallb", floor: reconciliation.StageAddOns, step: "addon-metallb-sno",
			onKept: reconciliation.OnKeptWithCluster, onReleased: reconciliation.OnReleasedLeaves, refusal: "the step addon-metallb-sno runs on Machine/sno-01"},
		{name: "released leaves", input: "lab-baremetal", floor: reconciliation.StageMachines, step: "os-install-metal-01",
			onKept: reconciliation.OnKeptRefuses, onReleased: reconciliation.OnReleasedLeaves},
		{name: "released erase", input: "physical-3-nodes-ceph", floor: reconciliation.StageMachines, step: "ceph-cluster-ceph-lab",
			onKept: reconciliation.OnKeptOnline, onReleased: reconciliation.OnReleasedErase},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			applied, found := inputs[row.input]
			if !found {
				t.Fatalf("the planning corpus plans no %s", row.input)
			}
			kept := lifecycle.ContractStagedScopeOver(ctx, resolver, applied, row.floor, nil, row.records)
			if row.refusal != "" {
				reported := diagnostics.Of(kept.Refusal)
				if len(reported) == 0 || reported[0].Code != "destroy.stage-keeps-host" || !strings.Contains(reported[0].Message, row.refusal) {
					t.Fatalf("the %s floor of %s returned %v over %v, want a refusal naming %q", row.floor, row.input, reported, kept.Scope, row.refusal)
				}
				whole, err := lifecycle.RemovalPreview(ctx, resolver, applied, nil)
				if err != nil {
					t.Fatal(diagnostics.Of(err))
				}
				requireKeptModes(t, row, whole.Plan, nil, nil)
				return
			}
			if kept.Refusal != nil {
				t.Fatalf("the %s floor of %s refuses: %v", row.floor, row.input, diagnostics.Of(kept.Refusal))
			}
			if !slices.Contains(kept.Scope, row.step) {
				t.Fatalf("the %s floor of %s takes back %v, not %s", row.floor, row.input, kept.Scope, row.step)
			}
			if !slices.Equal(kept.Hosts[row.step], row.hosts) || !slices.Equal(kept.Blanks[row.step], row.blanks) {
				t.Fatalf("%s keeps %v and blanks %v, want %v and %v", row.step, kept.Hosts[row.step], kept.Blanks[row.step], row.hosts, row.blanks)
			}
			for _, host := range row.hosts {
				if !slices.ContainsFunc(kept.Power, func(target operationstore.KeptPower) bool { return target.Machine == host && target.Power == row.power }) {
					t.Fatalf("the kept power targets %+v hold no %s %s", kept.Power, host, row.power)
				}
			}
			if len(row.hosts) == 0 && slices.ContainsFunc(kept.Power, func(target operationstore.KeptPower) bool {
				return slices.Contains(kept.Hosts[row.step], target.Machine)
			}) {
				t.Fatalf("the kept power targets %+v name a host of %s", kept.Power, row.step)
			}
			plan, err := lifecycle.ContractStagedRemoval(ctx, resolver, applied, kept)
			if err != nil {
				t.Fatalf("the admitted %s floor does not freeze: %v", row.floor, diagnostics.Of(err))
			}
			requireKeptModes(t, row, plan, row.hosts, row.blanks)
		})
	}
}

func requireKeptModes(t *testing.T, row keptModeRow, plan reconciliation.Plan, hosts, blanks []string) {
	t.Helper()
	block, found := plan.Block(row.step)
	if !found || block.Inverse == nil {
		t.Fatalf("the removal freezes no inverse for %s", row.step)
	}
	inverse := block.Inverse
	if inverse.OnKept != row.onKept || inverse.OnReleased != row.onReleased || (inverse.KeptReason != "") != (row.onKept == reconciliation.OnKeptRefuses) {
		t.Fatalf("the removal froze %s on-kept %s on-released %s (%q), want %s and %s", row.step, inverse.OnKept, inverse.OnReleased, inverse.KeptReason, row.onKept, row.onReleased)
	}
	if !slices.Equal(inverse.KeptHosts, hosts) || !slices.Equal(inverse.Blanks, blanks) {
		t.Fatalf("the removal froze %s keeping %v and blanking %v, want %v and %v", row.step, inverse.KeptHosts, inverse.Blanks, hosts, blanks)
	}
	if len(blanks) != 0 && !slices.Contains(block.Consumes, reconciliation.AuthorizationDataLoss) {
		t.Fatalf("the blanking removal of %s consumes %v, not data-loss", row.step, block.Consumes)
	}
}
