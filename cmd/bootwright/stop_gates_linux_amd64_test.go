//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// The template's destroy freezes D293's group as the gate-managed step: every
// OpenShift node of both clusters, which every first removal step waits on,
// and each Ceph data host stops at its retirement gate instead. Every stopped
// Machine's step states off for it in its frozen power column, and every
// online step states on for a Machine.
func TestTheTemplateDestroyFreezesTheConsumerStopGroup(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	corpus := plannedCorpus(t)
	index := slices.IndexFunc(corpus, func(p plannedExample) bool { return p.name == "env-ha-shape" })
	if index < 0 {
		t.Fatal("env-ha-shape does not plan")
	}
	removal, err := lifecycle.RemovalPreview(context.Background(), resolver, corpus[index].plan.Plan, nil)
	if err != nil {
		t.Fatalf("the removal refuses: %v", diagnostics.Of(err))
	}
	members := map[string][]string{}
	for _, block := range removal.Plan.Blocks {
		request, err := reconciliation.StopGateMembers(block.BlockDefinition)
		if err != nil {
			continue
		}
		members[block.ID] = request.Machines
		for _, id := range request.Blocks {
			member, _ := removal.Plan.Block(id)
			if member.Inverse == nil || !slices.Contains(member.Inverse.Hosts, reconciliation.HostNeed{Machine: member.Object, Power: reconciliation.PowerOff}) {
				t.Errorf("the stop step %s stops %s, whose frozen power column states no off for Machine/%s", block.ID, id, member.Object)
			}
		}
	}
	for _, block := range removal.Plan.Blocks {
		if block.Inverse != nil && block.Inverse.Phase == reconciliation.PhaseOnline && !slices.ContainsFunc(block.Inverse.Hosts, func(need reconciliation.HostNeed) bool {
			return need.Power == reconciliation.PowerOn
		}) {
			t.Errorf("the online step %s states no Machine on in its frozen power column %v", block.ID, block.Inverse.Hosts)
		}
	}
	var nodes []string
	for _, cluster := range []string{"ocp-east", "ocp-west"} {
		for _, node := range []string{"01", "02", "03"} {
			nodes = append(nodes, cluster+"-"+node)
		}
	}
	if !slices.Equal(members["gate-managed"], nodes) {
		t.Fatalf("the frozen managed stop step holds %v, want every node %v (gates %v)", members["gate-managed"], nodes, members)
	}
	retired := members["gate-retirement-1"]
	if len(retired) == 0 || slices.ContainsFunc(retired, func(machine string) bool {
		return !strings.HasPrefix(machine, "ceph-") || slices.Contains(members["gate-managed"], machine)
	}) {
		t.Fatalf("the Ceph data hosts stop at %v", retired)
	}
	for _, block := range removal.Plan.Blocks {
		if reconciliation.IsStopGate(block.BlockDefinition) {
			continue
		}
		if len(block.Dependencies) == 0 {
			t.Errorf("the removal step %s waits on no step, not on gate-managed", block.ID)
		}
		if block.Inverse != nil && block.Inverse.Phase == reconciliation.PhasePreStop && !slices.Equal(block.Dependencies, []string{"gate-managed"}) {
			t.Errorf("the pre-stop installation %s waits on %v, want gate-managed", block.ID, block.Dependencies)
		}
	}
}
