//go:build linux && amd64

package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Every capability this build binds declares the power its steps need at
// entry, for every block the corpus plans for it, and only the steps that
// power or boot their own Machines declare off.
func TestEveryCapabilityDeclaresEntryPower(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	blocks := map[lifecycle.CapabilityBinding][]reconciliation.Block{}
	for _, input := range plannedCorpus(t) {
		for _, block := range input.plan.Plan.Blocks {
			binding := lifecycle.CapabilityBinding{Kind: block.Kind, Implementation: block.Implementation}
			blocks[binding] = append(blocks[binding], block)
		}
	}
	var off []string
	for _, binding := range resolver.Bindings() {
		capability, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		declared, declares := capability.(lifecycle.EntryPowerDeclarer)
		if !declares {
			t.Errorf("%s/%s declares no entry power", binding.Kind, binding.Implementation)
			continue
		}
		block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "entry", Kind: binding.Kind, Implementation: binding.Implementation}}
		entry := declared.EntryPower(block)
		for _, planned := range blocks[lifecycle.CapabilityBinding{Kind: binding.Kind, Implementation: binding.Implementation}] {
			if got := declared.EntryPower(planned); got != entry {
				t.Errorf("%s/%s declares %q for %s but %q for its kind", binding.Kind, binding.Implementation, got, planned.ID, entry)
			}
		}
		switch entry {
		case lifecycle.EntryOff:
			off = append(off, binding.Implementation)
		case lifecycle.EntryRunning:
		default:
			t.Errorf("%s/%s declares the entry power %q", binding.Kind, binding.Implementation, entry)
		}
	}
	slices.Sort(off)
	want := []string{"cluster-install-agent-v1", "cluster-media-agent-v1", "machine-baremetal-v1", "machine-kubevirt-v1", "machine-libvirt-v1", "machine-vsphere-v1", "os-install-anaconda-v1", "physical-erase-v1"}
	if !slices.Equal(off, want) {
		t.Errorf("the steps that power their own Machines are %v, want %v", off, want)
	}
}

func reachGolden(rows []lifecycle.BlockReach) string {
	var out strings.Builder
	out.WriteString("# placement and reach\n")
	for _, row := range rows {
		fmt.Fprintf(&out, "block %s entry %s\n", row.Block, row.Entry)
		planGoldenList(&out, "placement", row.Placement)
		planGoldenList(&out, "reach", row.Reach)
	}
	return out.String()
}

// Over the frozen environment-ha plan an add-on lands only on its own
// cluster's nodes and reaches the Ceph hosts of the consumer it uses; the
// whole relation per block matches its golden.
func TestPlacementAndReachMatchTheirGolden(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	found := false
	for _, input := range plannedCorpus(t) {
		if input.name != "env-ha-shape" {
			continue
		}
		found = true
		rows, err := lifecycle.ContractReach(resolver, input.plan.Plan)
		if err != nil {
			t.Fatalf("%s: %v", input.name, diagnostics.Of(err))
		}
		matchesTextGolden(t, filepath.Join("reach", input.name), []byte(reachGolden(rows)))
		index := slices.IndexFunc(rows, func(row lifecycle.BlockReach) bool { return row.Block == "addon-fdf-ocp-east" })
		if index < 0 {
			t.Fatal("the environment-ha plan holds no addon-fdf-ocp-east")
		}
		addon := rows[index]
		if !slices.Equal(addon.Placement, []string{"ocp-east-01", "ocp-east-02", "ocp-east-03"}) {
			t.Errorf("addon-fdf-ocp-east lands on %v", addon.Placement)
		}
		for _, host := range []string{"ceph-dc1-01", "ceph-dc1-02", "ceph-dc1-03", "ceph-dc2-01", "ceph-dc2-02", "ceph-dc2-03", "ceph-dc3-arbiter"} {
			if !slices.Contains(addon.Reach, host) {
				t.Errorf("addon-fdf-ocp-east does not reach %s: %v", host, addon.Reach)
			}
		}
	}
	if !found {
		t.Fatal("the planning corpus plans no env-ha-shape")
	}
}
