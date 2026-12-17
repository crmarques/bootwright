package providers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/diskid"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

func libvirtPortGuest(t *testing.T, os api.MachineOS, f *libvirtFixture) (*hypervisor, *api.MachineHardware) {
	t.Helper()
	active, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	op := &engine.Operation{ID: "op-" + strings.Repeat("c", 32), Plan: &plan.Plan{}}
	rt := &runtime{active: active, op: op, index: map[string]api.Object{
		"Machine/controller": {Spec: &api.MachineSpec{Access: &api.MachineAccess{Local: &struct{}{}}}},
	}}
	profile := api.MachineProfile{Name: "node", CPU: 4, MemoryMiB: 8192, DiskGiB: 60, DataDisks: []api.ProfileDisk{{Name: "data", SizeGiB: 20}}}
	hw := &api.MachineHardware{ProviderRef: "local", ProfileRef: "node", NICs: []api.MachineNIC{{Name: "eth0"}}}
	rt.index["Machine/guest"] = api.Object{Spec: &api.MachineSpec{Hardware: hw, OS: os}}
	spec := &api.LibvirtProvider{MachineRef: "controller", MachineProfiles: []api.MachineProfile{profile},
		NetworkAttachments: []api.LibvirtAttachment{{NetworkAttachment: api.NetworkAttachment{Name: "lab"}, Bridge: "br-lab"}}}
	h, err := rt.libvirt(preparedLibvirt{f}, "local", spec)
	if err != nil {
		t.Fatal(err)
	}
	host := engine.Record{Creator: op.ID, Outcome: "done", Identity: textField(h.request, "poolUUID"), Receipts: h.receipts()}
	if err = active.Save(&engine.State{Last: op, Records: map[string]engine.Record{"MachineProvider/local": host}}); err != nil {
		t.Fatal(err)
	}
	f.pool, f.memory, f.disk = true, 65536, 1024
	return h, hw
}

type preparedLibvirt struct{ *libvirtFixture }

func (preparedLibvirt) Prepared(context.Context, runner.Book, any, func([]byte) error) ([]byte, error) {
	return nil, errors.New("no installer runs in this test")
}

// Proves: MACHINES-73, MACHINES-74
func TestLibvirtInstallAllocation(t *testing.T) {
	f := &libvirtFixture{}
	install := api.MachineOS{Install: &api.MachineInstall{ProfileRef: "rhel"}}
	h, hw := libvirtPortGuest(t, install, f)
	m := &api.MachineSpec{Hardware: hw, OS: install}
	allocate := plan.Step{ID: "Machine/guest/allocate", Object: "Machine/guest", Action: "allocate"}
	bound, err := h.guest(allocate, "guest", m, &api.MachineInstallProfileSpec{})
	if err != nil {
		t.Fatal(err)
	}
	vm, ok := bound.(*domain)
	if !ok {
		t.Fatalf("the allocation step bound %T", bound)
	}
	disks := vm.guest["disks"].([]object)
	if root := disks[0]; root["bus"] != "scsi" || root["target"] != "sda" || !diskid.ValidWWN(textField(root, "wwn")) || disks[1]["target"] != "vdb" {
		t.Fatal("an installed guest's root is not the SCSI disk its installer selects by WWN", disks)
	}
	installed, err := h.guest(plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "provision"}, "guest", m, &api.MachineInstallProfileSpec{})
	if err != nil {
		t.Fatal(err)
	}
	d, ok := installed.(osInstall)
	if !ok || d.domain != vm || !d.vm() || d.port() != machinePort(vm) {
		t.Fatalf("the install step does not drive the allocated domain: %T", installed)
	}
	uninstalled, hw2 := libvirtPortGuest(t, api.MachineOS{Uninstalled: &struct{}{}}, &libvirtFixture{})
	plain, err := uninstalled.machine("guest", hw2)
	if err != nil || plain.guest["disks"].([]object)[0]["target"] != "vda" {
		t.Fatal("an uninstalled guest's root moved off virtio", err)
	}
	f.created, f.running = true, true
	r := engine.Record{Outcome: "done", Creator: h.op.ID, Identity: textField(vm.guest, "uuid")}
	if _, err := vm.Observe(t.Context(), allocate, r); !errors.Is(err, diagnostics.ErrMachineOn) {
		t.Fatal("a running domain no installation owns was accepted", err)
	}
	state, err := h.active.Records()
	if err != nil {
		t.Fatal(err)
	}
	state.Records["Machine/guest"] = engine.Record{Creator: h.op.ID, Attempt: 1}
	if err = h.active.Save(state); err != nil {
		t.Fatal(err)
	}
	if o, err := vm.Observe(t.Context(), allocate, r); err != nil || o.State != "present" || o.Receipts[0].Basis != digest(vm.guest) {
		t.Fatal("an installed guest that runs did not observe present", o, err)
	}
	allocate.Action = "provision"
	if _, err := vm.Observe(t.Context(), allocate, engine.Record{Creator: h.op.ID}); err == nil {
		t.Fatal("a running domain was offered for a new installation")
	}
}

// A guest recorded by the current build keeps the request its record names.
func TestLibvirtRecordedGuestRequestUnchanged(t *testing.T) {
	f := &libvirtFixture{}
	h, hw := libvirtPortGuest(t, api.MachineOS{Uninstalled: &struct{}{}}, f)
	d, err := h.machine("guest", hw)
	if err != nil {
		t.Fatal(err)
	}
	root := d.guest["disks"].([]object)[0]
	if len(root) != 4 || root["target"] != "vda" || len(d.guest) != 14 {
		t.Fatal("the request an uninstalled guest froze gained a field", d.guest)
	}
	s := plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "provision"}
	f.created = true
	o, err := d.Observe(t.Context(), s, engine.Record{Creator: h.op.ID})
	if err != nil {
		t.Fatal(err)
	}
	done := engine.Record{Outcome: "done", Creator: h.op.ID, Identity: o.Identity, Receipts: o.Receipts}
	again, err := h.guest(s, "guest", &api.MachineSpec{Hardware: hw, OS: api.MachineOS{Uninstalled: &struct{}{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	seen, err := again.Observe(t.Context(), s, done)
	if err != nil || seen.State != "present" || !slices.Equal(seen.Receipts, done.Receipts) {
		t.Fatal("a done record from this build does not observe unchanged", seen, err)
	}
}

// Proves: MACHINES-72
func TestLibvirtMachinePort(t *testing.T) {
	h, hw := libvirtPortGuest(t, api.MachineOS{ClusterInstalled: &struct{}{}}, &libvirtFixture{})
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

// Proves: OPENSHIFT-62, OPENSHIFT-66, MACHINES-70
func TestLibvirtClusterNode(t *testing.T) {
	h, hw := libvirtPortGuest(t, api.MachineOS{ClusterInstalled: &struct{}{}}, &libvirtFixture{})
	bound, err := h.guest(plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "provision"}, "guest", &api.MachineSpec{Hardware: hw, OS: api.MachineOS{ClusterInstalled: &struct{}{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, ok := bound.(*domain)
	if !ok {
		t.Fatalf("a cluster-installed libvirt guest bound %T", bound)
	}
	id := textField(d.guest, "uuid")
	r := engine.Record{Outcome: "done", Creator: "op-" + strings.Repeat("a", 32), Identity: id, Receipts: []engine.Receipt{{Kind: "LibvirtDomain", UID: id, Basis: digest(d.guest)}}}
	n := installNode{spec: api.OpenShiftNode{MachineRef: "guest"}, machine: &api.MachineSpec{Hardware: hw}, host: "guest",
		net: nodeNetwork{Install: "192.0.2.13", Interfaces: []map[string]string{{"name": "eth0", "macAddress": "02:00:00:00:00:01"}}}}
	job := func(kind string) installJob {
		return installJob{media: object{"deliveryKind": kind}, roots: map[string]inspectedDisk{}, installParts: map[string][]byte{}, installValues: map[string]string{}}
	}
	ci := clusterInstall{runtime: h.runtime}
	if _, err := ci.node(t.Context(), ptr(job("fetch")), n, 0, d, r, true); err == nil {
		t.Fatal("a libvirt node was offered media to fetch")
	}
	j := job("push")
	node, err := ci.node(t.Context(), &j, n, 0, d, r, true)
	if err != nil {
		t.Fatal(err)
	}
	port := node["machinePort"].(object)
	if node["substrate"] != "libvirt" || node["controllerKind"] != "libvirt" || node["physical"] != false || port["mediaVolume"] != textField(d.guest, "poolPath") || port["passwordVariable"] != nil || string(j.installParts["controllerUserNode0"]) != "qemu:///system" {
		t.Fatal("the libvirt node does not carry its own port", node, j.installParts)
	}
	budgets, err := installBudgets([]object{node}, 1)
	bounds, _ := api.InstallBoundsOf("libvirt")
	if err != nil || budgets != api.NewInstallBudgets([]api.InstallBounds{bounds}, 1) {
		t.Fatal("the libvirt node does not take the libvirt install budget", budgets, err)
	}
}

func ptr[T any](v T) *T { return &v }
