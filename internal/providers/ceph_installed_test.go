package providers

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativegate"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// A bare-metal cluster that the current build recorded keeps its step
// digests, its core request and its host proof.
// Proves: CEPH-S33
func TestPhysicalCephRecordPlansUnchanged(t *testing.T) {
	rt := platformRuntime(t)
	recorded := map[string][3]string{
		"CephCluster/ceph-stretch": {"2ea0630a3b43ad7ccb144f4f1bf5e61edf0bf3bf83b62da7285da46e2e29200e", "3ab5ab2f5ca0a8666c68aa5e4439717e82382bc2dfd90c1a2bd98797fa9264d7", "da31b251310c5c7ff5da02d321d50ee03832ad1244bd52526f78c76dce32f48f"},
		"Machine/ceph-dc1-01":      {"0e93ac92f34286cfb77c3943caa2303639716724c4adebb40e3c1e6b6c18ceb5", "ee49d18928ad82616495a2caf2be1e5dfeed152be069544b14ebb9b5c18b56df", "9b1cd0d24a5b4a2e00b33af26326272833bfa3acf0290d1c20f2c70379a60239"},
		"Machine/ceph-dc2-03":      {"2f5380b57290c1797a549ddc727422dd6d02b13f82d5f658d47a9de1893e83da", "5582286a7d5f73aded56f01a120680c82178ef640818ea97a4b8a54e1957cc94", "db933299219288c45b9883bc9b80044a7a7ee3933f0bf130a0b14ac31477d499"},
		"Machine/ceph-dc3-arbiter": {"2316e99c60fafcfbc419769e39fe5d09077afbd3eca1fe29594260aefd95b0aa", "6e70f6006fa8880a04821b3d95cce679d73d54d83f6cdb5eddfcdeea719372b3", ""},
	}
	for id, want := range recorded {
		s := rt.steps[id]
		r := engine.Record{Outcome: "done", Request: want[0], Immutable: want[1], Initial: want[2]}
		if s.Request != r.Request || s.Immutable != r.Immutable || s.Initial != r.Initial {
			t.Errorf("%s moved: request %s immutable %s initial %s", id, s.Request, s.Immutable, s.Initial)
		}
	}
	d := storage{runtime: rt, cluster: "ceph-stretch"}
	layout, err := d.layout("op-" + strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	if got := digest(layout.core); got != "cfdf95de50534e0c0393f9872cb0895fa3e65857d69534947892fe790f653538" {
		t.Fatal("the core request of a bare-metal cluster moved", got)
	}
	host := layout.core["hosts"].([]object)[0]
	if host["physical"] != true || len(host["devices"].([]object)) == 0 {
		t.Fatal("a bare-metal host lost its physical proof", host)
	}
	nw, err := d.network(textField(host, "machine"))
	if err != nil {
		t.Fatal(err)
	}
	id := "proof"
	record := engine.Record{Outcome: "done", Identity: id, Receipts: []engine.Receipt{
		{Kind: "BareMetalHost", Name: "m", UID: "259218dd-3233-4a47-9232-000000000001", Basis: id},
		{Kind: "RootDisk", Name: "root-serial", UID: "0x5000c500a1b2c3d4", Basis: id},
		{Kind: "HostKey", Name: "m", UID: "SHA256:key", Basis: id},
	}}
	if err = physicalHost(host, record, "SHA256:key", nw); err != nil {
		t.Fatal(err)
	}
	if host["rootSerial"] != "root-serial" || host["rootWWN"] != "0x5000c500a1b2c3d4" || textField(host, "hardware.uuid") != "259218dd-3233-4a47-9232-000000000001" || len(host["hardware"].(object)["macs"].([]string)) == 0 {
		t.Fatal("a bare-metal host's receipts no longer give its hardware proof", host)
	}
	record.Receipts[0].Basis = "other"
	if err = physicalHost(object{}, record, "SHA256:key", nw); err != unverifiedCeph {
		t.Fatal("a receipt of another identity was accepted", err)
	}
}

func cephGuestProfile() api.MachineProfile {
	return api.MachineProfile{Name: "node", CPU: 4, MemoryMiB: 8192, DiskGiB: 60, DataDisks: []api.ProfileDisk{
		{Name: "fast", SizeGiB: 10, Media: "ssd"}, {Name: "plain", SizeGiB: 5}, {Name: "slow", SizeGiB: 20, Media: "hdd"},
	}}
}

// The host request names each media disk where the domain puts it, with the
// serial the domain gives it; a virtio disk is never an OSD disk.
// Proves: CEPH-106, PROVIDERS-59
func TestCephGuestDisksAreTheDomainDisks(t *testing.T) {
	f := &libvirtFixture{}
	install := api.MachineOS{Install: &api.MachineInstall{ProfileRef: "rhel"}}
	h, hw := libvirtPortGuest(t, install, f)
	profile := cephGuestProfile()
	h.profiles["node"] = profile
	h.index["MachineProvider/local"] = api.Object{Spec: &api.MachineProviderSpec{Libvirt: &api.LibvirtProvider{MachineRef: "controller", MachineProfiles: []api.MachineProfile{profile}}}}
	bound, err := h.guest(plan.Step{ID: "Machine/guest/allocate", Object: "Machine/guest", Action: "allocate"}, "guest", &api.MachineSpec{Hardware: hw, OS: install}, &api.MachineInstallProfileSpec{})
	if err != nil {
		t.Fatal(err)
	}
	disks := bound.(*domain).guest["disks"].([]object)
	devices, err := storage{runtime: h.runtime}.guestDisks("guest", hw)
	if err != nil || len(devices) != 2 {
		t.Fatal("expected the two media disks", devices, err)
	}
	for _, device := range devices {
		i := slices.IndexFunc(disks, func(d object) bool { return "/dev/"+textField(d, "target") == device["path"] })
		if i < 0 {
			t.Fatal("no domain disk at", device["path"])
		}
		disk := disks[i]
		if disk["bus"] != "scsi" || disk["serial"] != device["serial"] || int64(disk["sizeGiB"].(int))<<30 != device["sizeBytes"] || (disk["media"] == "hdd") != device["rotational"] || device["wwn"] != nil {
			t.Fatal("the host request disagrees with the domain disk", device, disk)
		}
	}
	if devices[0]["path"] != "/dev/sdb" || devices[1]["path"] != "/dev/sdc" {
		t.Fatal("media disks do not follow the SCSI root", devices)
	}
	for arm, provider := range map[string]*api.MachineProviderSpec{
		"vsphere":  {VSphere: &api.VSphereProvider{MachineProfiles: []api.MachineProfile{profile}}},
		"kubevirt": {KubeVirt: &api.KubeVirtProvider{MachineProfiles: []api.MachineProfile{profile}}},
	} {
		h.index["MachineProvider/local"] = api.Object{Spec: provider}
		devices, err = storage{runtime: h.runtime}.guestDisks("guest", hw)
		if arm == "vsphere" && (err != nil || len(devices) != 0) || arm == "kubevirt" && err != unverifiedCeph {
			t.Fatal(arm, devices, err)
		}
	}
}

// Proves: CEPH-107
func TestCephGuestHostNeedsItsAllocation(t *testing.T) {
	step := plan.Step{ID: "Machine/guest/allocate", Object: "Machine/guest", Action: "allocate", Request: "alloc"}
	install := engine.Record{Outcome: "done", Identity: "pin", Receipts: []engine.Receipt{{Kind: "HostKey", Name: "guest", UID: "SHA256:key", Basis: "pin"}}}
	alloc := engine.Record{Object: "Machine/guest", Outcome: "done", Creator: "op", Request: "alloc", Identity: "uuid", Receipts: []engine.Receipt{{Kind: "LibvirtDomain", Name: "bootwright-lab-guest", UID: "uuid", Basis: "domain"}}}
	if err := guestHost("guest", install, alloc, step, "SHA256:key"); err != nil {
		t.Fatal(err)
	}
	sphere := alloc
	sphere.Receipts = []engine.Receipt{{Kind: "VSphereVM", Name: "vm-1", UID: "instance", Basis: "vcenter"}}
	sphere.Identity = digest(sphere.Receipts)
	if err := guestHost("guest", install, sphere, step, "SHA256:key"); err != nil {
		t.Fatal("a vSphere allocation was refused", err)
	}
	for name, edit := range map[string]func(*engine.Record, *engine.Record, *plan.Step){
		"moved request": func(_, a *engine.Record, _ *plan.Step) { a.Request = "other" },
		"not done":      func(_, a *engine.Record, _ *plan.Step) { a.Outcome = "unknown" },
		"no receipt":    func(_, a *engine.Record, _ *plan.Step) { a.Receipts = nil },
		"other domain":  func(_, a *engine.Record, _ *plan.Step) { a.Identity = "another" },
		"bare metal":    func(_, a *engine.Record, _ *plan.Step) { a.Receipts[0].Kind = "BareMetalHost" },
		"other host key": func(i, _ *engine.Record, _ *plan.Step) {
			i.Receipts = []engine.Receipt{{Kind: "HostKey", Name: "guest", UID: "SHA256:old", Basis: "pin"}}
		},
		"no allocation": func(_, _ *engine.Record, s *plan.Step) { s.Action = "" },
	} {
		i, a, s := install, alloc, step
		a.Receipts = slices.Clone(alloc.Receipts)
		edit(&i, &a, &s)
		if err := guestHost("guest", i, a, s, "SHA256:key"); err != unverifiedCeph {
			t.Error(name, "was accepted", err)
		}
	}
}

func renderCephLab(t *testing.T, sets ...string) *runtime {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		nativegate.Missing(t, "helm is required to render a lab case")
	}
	out := filepath.Join(t.TempDir(), "input")
	args := []string{"lab-3-nodes-ceph", "--out-dir", out, "--set", "host.address=192.0.2.10"}
	for _, set := range sets {
		args = append(args, "--set", set)
	}
	if data, err := exec.Command("../../labs/render.sh", args...).CombinedOutput(); err != nil {
		t.Fatalf("render: %v\n%s", err, data)
	}
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return newRuntime(workspace.Context{Name: "lab", ID: "lab-id"}, b, &engine.Operation{Plan: p})
}

// Proves: CEPH-S32, CEPH-69, CEPH-105, CEPH-106, CEPH-108
func TestCephClusterOnLibvirtGuests(t *testing.T) {
	rt := renderCephLab(t, "guest.osdDisks=2")
	d := cephInstall{storage: storage{runtime: rt, cluster: "ceph-lab"}}
	layout, err := d.layout("op-" + strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range layout.core["hosts"].([]object) {
		machine := textField(host, "machine")
		devices := host["devices"].([]object)
		if host["physical"] != nil || host["hardware"] != nil || len(devices) != 2 {
			t.Fatal("a guest is presented as hardware or lost its disks", host)
		}
		for i, device := range devices {
			want := object{"path": "/dev/sd" + string(rune('b'+i)), "serial": libvirtDiskSerial("lab-id", machine, "ceph-data-"+string(rune('1'+i))), "sizeBytes": int64(30) << 30, "rotational": false}
			if jsonText(t, device) != jsonText(t, want) {
				t.Fatal("unexpected guest disk", device, want)
			}
		}
	}
	for _, s := range layout.core["services"].([]object) {
		if s["service_type"] == "osd" && jsonText(t, s["spec"]) != jsonText(t, object{"data_devices": object{"paths": []string{"/dev/sdb", "/dev/sdc"}}}) {
			t.Fatal("the OSD service does not name the guests' SCSI targets", s)
		}
	}
	cluster := rt.steps["CephCluster/ceph-lab"]
	pending, err := d.diskEffects(diskReview{records: map[string]engine.Record{}}, engine.Decision{Step: cluster.ID})
	if err != nil || len(pending) != 6 || pending[0]["action"] != "initialize-osd" || pending[0]["pending"] != true || pending[0]["allocation"] != rt.steps["Machine/rhel-01/allocate"].Request {
		t.Fatal("each OSD disk of a guest needs its data-loss effect", pending, err)
	}
	moved := map[string]engine.Record{"Machine/rhel-01/allocate": {Outcome: "done", Identity: "uuid", Request: "an earlier request"}}
	if _, err = d.diskEffects(diskReview{records: moved}, engine.Decision{Step: cluster.ID}); !errors.Is(err, diskUnproved) {
		t.Fatal("a moved allocation was reviewed", err)
	}
	for _, ref := range []string{"rhel-01", "rhel-02", "rhel-03"} {
		if !slices.Contains(cluster.Needs, "Machine/"+ref) {
			t.Fatal("the cluster would not retire before its guest", ref, cluster.Needs)
		}
	}
}
