package providers

import (
	"encoding/json"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func libvirtPortGuest(t *testing.T, os api.MachineOS) (*hypervisor, *api.MachineHardware) {
	t.Helper()
	active := workspace.Context{Name: "lab", ID: "ctx-" + strings.Repeat("0", 32)}
	rt := &runtime{active: active, op: &engine.Operation{ID: "op-" + strings.Repeat("c", 32)}, index: map[string]api.Object{
		"Machine/controller": {Spec: &api.MachineSpec{Access: &api.MachineAccess{Local: &struct{}{}}}},
	}}
	profile := api.MachineProfile{Name: "node", CPU: 4, MemoryMiB: 8192, DiskGiB: 60, DataDisks: []api.ProfileDisk{{Name: "data", SizeGiB: 20}}}
	hw := &api.MachineHardware{ProviderRef: "local", ProfileRef: "node", NICs: []api.MachineNIC{{Name: "eth0"}}}
	rt.index["Machine/guest"] = api.Object{Spec: &api.MachineSpec{Hardware: hw, OS: os}}
	spec := &api.LibvirtProvider{MachineRef: "controller", MachineProfiles: []api.MachineProfile{profile},
		NetworkAttachments: []api.LibvirtAttachment{{NetworkAttachment: api.NetworkAttachment{Name: "lab"}, Bridge: "br-lab"}}}
	h, err := rt.libvirt(&libvirtFixture{}, "local", spec)
	if err != nil {
		t.Fatal(err)
	}
	return h, hw
}

// A guest recorded by the current build keeps the request its record names.
func TestLibvirtRecordedGuestRequestUnchanged(t *testing.T) {
	h, hw := libvirtPortGuest(t, api.MachineOS{Uninstalled: &struct{}{}})
	d, err := h.machine("guest", hw)
	if err != nil {
		t.Fatal(err)
	}
	const recorded = "7899a3cbafd3471371c89f9851c86c562a25bb4cf622c15cf03d4c64e87758a3"
	if got := digest(d.guest); got != recorded {
		t.Fatalf("the frozen request of an uninstalled guest moved: %s", got)
	}
}

// Proves: MACHINES-72
func TestLibvirtMachinePort(t *testing.T) {
	h, hw := libvirtPortGuest(t, api.MachineOS{ClusterInstalled: &struct{}{}})
	d, err := h.machine("guest", hw)
	if err != nil {
		t.Fatal(err)
	}
	id := textField(d.guest, "uuid")
	creator := "op-" + strings.Repeat("a", 32)
	r := engine.Record{Outcome: "done", Creator: creator, Identity: id, Receipts: []engine.Receipt{{Kind: "LibvirtDomain", Name: textField(d.guest, "domain"), UID: id, Basis: digest(d.guest)}}}
	pin, err := d.pin(r)
	if err != nil {
		t.Fatal(err)
	}
	var serial struct {
		Request object
		Creator string
	}
	if json.Unmarshal([]byte(pin.Serial), &serial) != nil || serial.Creator != creator || digest(serial.Request) != digest(d.guest) {
		t.Fatal("the serial does not carry the frozen domain request and its creator", pin.Serial)
	}
	if pin.Arm != "libvirt" || pin.UUID != id || pin.Endpoint != "libvirt:"+textField(d.guest, "domain") || pin.MediaVolume != textField(d.guest, "poolPath") || !pin.LoginOnly || portArm(d, r) != "libvirt" {
		t.Fatal(pin)
	}
	secret, err := d.credentials(t.Context(), installPurpose, true)
	if err != nil || string(secret.User) != "qemu:///system" || secret.Password != nil {
		t.Fatal(secret, err)
	}
	for name, bad := range map[string]func(*engine.Record){
		"pending":      func(r *engine.Record) { r.Outcome = "" },
		"other basis":  func(r *engine.Record) { r.Receipts = []engine.Receipt{{UID: id, Basis: "other"}} },
		"other domain": func(r *engine.Record) { r.Identity = "other" },
		"no creator":   func(r *engine.Record) { r.Creator = "" },
		"two receipts": func(r *engine.Record) { r.Receipts = append(r.Receipts, r.Receipts[0]) },
	} {
		changed := r
		changed.Receipts = append([]engine.Receipt(nil), r.Receipts...)
		bad(&changed)
		if _, err := d.pin(changed); err == nil {
			t.Fatal("pinned a domain its record does not prove:", name)
		}
	}
	d.guest["placement"] = object{"connection": "ssh", "machine": "hypervisor"}
	if _, err := d.pin(r); err == nil {
		t.Fatal("pinned a guest of a hypervisor reached over SSH")
	}
}
