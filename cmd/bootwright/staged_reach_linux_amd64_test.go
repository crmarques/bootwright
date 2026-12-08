//go:build linux && amd64

package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	capport "github.com/crmarques/bootwright/internal/reconciliation/capability"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Every capability this build binds declares the power its steps need at
// entry, for every block the corpus plans for it, and only the steps that
// power or boot their own Machines declare off.
func TestEveryCapabilityDeclaresEntryPower(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	var off []string
	for _, binding := range resolver.Bindings() {
		capability, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		switch entry := capability.Contract().EntryPower; entry {
		case capport.EntryOff:
			off = append(off, binding.Implementation)
		case capport.EntryRunning:
		default:
			t.Errorf("%s/%s declares the entry power %q", binding.Kind, binding.Implementation, entry)
		}
	}
	slices.Sort(off)
	want := []string{"cluster-install-agent-v1", "cluster-media-agent-v1", "machine-baremetal-v1", "machine-kubevirt-v1", "machine-libvirt-v1", "machine-vsphere-v1", "os-disk-discovery-v1", "os-install-anaconda-v1", "physical-erase-v1"}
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

// Over the frozen HA reference plan an add-on lands only on its own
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
			t.Fatal("the HA reference plan holds no addon-fdf-ocp-east")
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

// Every corpus input pins each block's placement and reach in
// testdata/apply-column/<input>.golden, so a change in how the engine finds
// the Machines a step lands on or reaches shows as a reviewed difference.
func TestEveryApplyColumnEqualsTodaysPlacementAndReach(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	planned := map[string]bool{}
	for _, input := range plannedCorpus(t) {
		planned[input.name] = true
		rows, err := lifecycle.ContractReach(resolver, input.plan.Plan)
		if err != nil {
			t.Errorf("%s: %v", input.name, diagnostics.Of(err))
			continue
		}
		matchesTextGolden(t, filepath.Join("apply-column", input.name), []byte(reachGolden(rows)))
	}
	goldens, err := filepath.Glob(filepath.Join("testdata", "apply-column", "*.golden"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range goldens {
		if name := strings.TrimSuffix(filepath.Base(path), ".golden"); !planned[name] {
			t.Errorf("%s pins %s, which no planning corpus input plans; delete it", path, name)
		}
	}
}

// A step that reaches Machines beyond those it lands on and those hosting
// them retires offline: its removal needs none of them running, since the
// kept-power freeze reads placement and would name no power-on for them.
func TestAStepReachingBeyondItsPlacementRetiresOffline(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, input := range plannedCorpus(t) {
		rows, err := lifecycle.ContractReach(resolver, input.plan.Plan)
		if err != nil {
			t.Fatalf("%s: %v", input.name, err)
		}
		hosting := map[string][]string{}
		for _, row := range rows {
			if block, _ := input.plan.Plan.Block(row.Block); block.Kind == "Machine" {
				hosting[block.Object] = row.Reach
			}
		}
		for _, row := range rows {
			allowed := slices.Clone(row.Placement)
			for _, machine := range row.Placement {
				allowed = append(allowed, hosting[machine]...)
			}
			if !slices.ContainsFunc(row.Reach, func(machine string) bool { return !slices.Contains(allowed, machine) }) {
				continue
			}
			block, _ := input.plan.Plan.Block(row.Block)
			capability, _ := resolver.Resolve(block.Kind, block.Implementation)
			if capability.Contract().RetiresOffline == "" {
				t.Errorf("%s: %s reaches %v beyond its placement %v and does not retire offline", input.name, row.Block, row.Reach, row.Placement)
			}
		}
	}
}
