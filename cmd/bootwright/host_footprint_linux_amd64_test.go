package main

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/clients"
	"github.com/crmarques/bootwright/internal/infrastructureservices/mirrorfill"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

// hostFootprint is the shared host footprint each owning domain declares
// (state-reconciliation.md "Shared host footprint"), in the table's order.
func hostFootprint() []reconciliation.FootprintRow {
	return slices.Concat(libvirt.HostFootprint, clients.HostFootprint, mirrorfill.HostFootprint, ceph.HostFootprint)
}

// TestEveryApplyHostImpactHasADispositionInEveryCorpusPlan holds the shared
// host footprint (state-reconciliation.md "Shared host footprint"): every
// apply impact that leaves something on a host names a declared row, the
// block's removal declares that row's disposition, and every declared row
// with a verb is exercised by some corpus plan. A row owed to another item
// is never matched here, so its block's impacts fail until it is declared.
// footprintBeyondTheCorpus names the test holding each row no corpus input
// plans: no corpus provider sits on an SSH host or routes VLAN legs.
var footprintBeyondTheCorpus = map[string]string{
	"substrate-host-libvirt-v1 virtualization packages": "libvirt.TestEveryHostFootprintRowIsPlannedAndDisposed",
	"substrate-host-libvirt-v1 net.ipv4.ip_forward":     "libvirt.TestEveryHostFootprintRowIsPlannedAndDisposed",
}

func TestEveryApplyHostImpactHasADispositionInEveryCorpusPlan(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	exercised := map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		if planned.plan.Plan.Verb != reconciliation.Apply {
			continue
		}
		for _, block := range planned.plan.Plan.Blocks {
			var rows []reconciliation.FootprintRow
			for _, impact := range block.Impacts {
				verb, _, _ := strings.Cut(impact, " ")
				if !slices.Contains(reconciliation.HostImpactVerbs, verb) {
					continue
				}
				row, found := reconciliation.FootprintOf(hostFootprint(), block.Implementation, impact)
				if !found || row.Owed != "" {
					t.Errorf("%s: %s (%s) impact %q names no declared host footprint row", planned.name, block.ID, block.Implementation, impact)
					continue
				}
				rows = append(rows, row)
			}
			if len(rows) == 0 {
				continue
			}
			capability, ok := resolver.Resolve(block.Kind, block.Implementation)
			if !ok {
				t.Fatalf("%s: %s resolves no capability", planned.name, block.ID)
			}
			removal, err := capability.Removal(context.Background(), block)
			if err != nil {
				t.Fatalf("%s: %s: %v", planned.name, block.ID, err)
			}
			for _, row := range rows {
				exercised[row.Implementation+" "+row.Item] = true
				if !slices.ContainsFunc(removal.Effects, row.Disposes) {
					t.Errorf("%s: %s removal declares no %s effect for %q: %+v", planned.name, block.ID, row.Disposition, row.Item, removal.Effects)
				}
			}
		}
	}
	for _, row := range hostFootprint() {
		key := row.Implementation + " " + row.Item
		_, beyond := footprintBeyondTheCorpus[key]
		if row.Verb != "" && row.Owed == "" && exercised[key] == beyond {
			t.Errorf("the host footprint row %s %q is exercised by a corpus plan %v, but footprintBeyondTheCorpus lists it %v", row.Implementation, row.Item, exercised[key], beyond)
		}
	}
}

func footprintCell(value string, code bool) string {
	switch {
	case value == "":
		return "-"
	case code:
		return "`" + value + "`"
	}
	return value
}

// TestTheSharedHostFootprintTableMatchesTheDeclaration holds the table of
// state-reconciliation.md "Shared host footprint" to the rows the domains
// declare, row for row, so the spec and the pairing test read one list.
func TestTheSharedHostFootprintTableMatchesTheDeclaration(t *testing.T) {
	const spec = "../../specs/state-reconciliation.md"
	data, err := os.ReadFile(spec)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	start := slices.Index(lines, "## Shared host footprint")
	if start < 0 {
		t.Fatalf("%s holds no Shared host footprint heading", spec)
	}
	var got []string
	for _, line := range lines[start+1:] {
		if strings.HasPrefix(line, "#") {
			break
		}
		if strings.HasPrefix(line, "| ") && !strings.HasPrefix(line, "| Implementation") && !strings.HasPrefix(line, "| ---") {
			got = append(got, line)
		}
	}
	var want []string
	for _, row := range hostFootprint() {
		cells := []string{footprintCell(row.Implementation, true), row.Item, footprintCell(row.Verb, true), row.Class, row.Disposition,
			footprintCell(row.Reason, true), footprintCell(row.Record, false), footprintCell(row.Owed, false)}
		want = append(want, "| "+strings.Join(cells, " | ")+" |")
		if row.Disposition == reconciliation.DispositionRetained && row.Reason == "" || row.Disposition == reconciliation.DispositionRemoved && row.Reason != "" {
			t.Errorf("row %s %q pairs disposition %s with reason %q", row.Implementation, row.Item, row.Disposition, row.Reason)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the Shared host footprint table holds\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
