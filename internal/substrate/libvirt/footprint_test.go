package libvirt

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// TestEveryHostFootprintRowIsPlannedAndDisposed holds each libvirt row of the
// shared host footprint on a provider the planning corpus has none of: one
// on an SSH host, so it installs its packages, whose VLAN legs need
// forwarding. Every apply impact names its row and the removal disposes of it.
func TestEveryHostFootprintRowIsPlannedAndDisposed(t *testing.T) {
	request := HostRequest{
		Identity:    Identity{Object: "lab-libvirt"},
		Provisioned: true, Packages: []string{"libvirt", "qemu-kvm"}, Services: []string{"virtqemud"},
		Networks: []Network{{Managed: true}}, RefusedPrefixes: []string{"198.51.100.0/24"},
		Routing:           &Routing{Forwarding: true},
		FirewallReadyUnit: "bootwright-lab-lab-libvirt-firewalld-ready.service", VLANRefusalUnit: "bootwright-lab-lab-libvirt-vlan-refusal.service",
		RoutingUnit: "bootwright-lab-lab-libvirt-routing.service",
	}
	effects := hostEffects(request)
	seen := map[string]bool{}
	for _, impact := range hostSettingImpacts(request) {
		row, found := reconciliation.FootprintOf(HostFootprint, HostImplementation, impact)
		if !found {
			t.Fatalf("impact %q names no footprint row", impact)
		}
		if !slices.ContainsFunc(effects, row.Disposes) {
			t.Errorf("no removal effect disposes of %q: %+v", row.Item, effects)
		}
		seen[row.Item] = true
	}
	for _, row := range HostFootprint {
		if row.Implementation == HostImplementation && !seen[row.Item] {
			t.Errorf("the footprint row %q is never planned", row.Item)
		}
	}
}
