package providers

import (
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestBlankInventoryBoundToClaim(t *testing.T) {
	now := time.Now()
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{Discover: &api.DiskDiscovery{}}, DataDisks: []api.DataDisk{{SerialNumber: "data", SizeBytes: 512}}}
	root := inspectedDisk{Serial: "root", Size: 1024, Blank: true}
	data := inspectedDisk{Serial: "data", Size: 512}
	proof := rootInspection{Claim: "owner", Inspected: now.Add(-time.Second), Expires: now.Add(time.Minute), Disks: []inspectedDisk{root, data}}
	if got, err := proof.selectRoot(now, "owner", hw); err != nil || got != root {
		t.Fatal(got, err)
	}
	if _, err := proof.selectRoot(now, "other", hw); err == nil {
		t.Fatal("different claim")
	}
	if _, err := proof.selectRoot(proof.Expires, "owner", hw); err == nil {
		t.Fatal("expired inspection")
	}
	for _, disks := range [][]inspectedDisk{
		{root}, {data, root, root}, {root, data, {Serial: "extra", Size: 1024, Blank: true}},
		{{Serial: "root", Size: 1024}, data}, {{Serial: "root", WWN: "data", Size: 1024, Blank: true}},
	} {
		proof.Disks = disks
		if _, err := proof.selectRoot(now, "owner", hw); err == nil {
			t.Fatal("unsafe selection", disks)
		}
	}
}

func TestDiskConsent(t *testing.T) {
	claim := workspace.MachineClaim{Context: "ctx", Machine: "Machine/node", UUID: "example", Addresses: []string{"example"}}
	root := inspectedDisk{Serial: "first", Size: 2048, WWN: "disk", Blank: true}
	p := physical{proof: claim}
	effect := p.approveRoot(root, "OpenShiftCluster/test")
	if effect["class"] != "data-loss" || effect["machineUUID"] != claim.UUID || effect["serialNumber"] != "first" {
		t.Fatal(effect)
	}
	if !p.acceptsRoot(claim.Identity(), root) {
		t.Fatal("reviewed root refused")
	}
	if p.acceptsRoot("different", root) {
		t.Fatal("swapped machine")
	}
	root.Serial = "second"
	if p.acceptsRoot(claim.Identity(), root) {
		t.Fatal("swapped root")
	}
}
