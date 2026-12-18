package providers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/ansible"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// A synthetic RAID logical volume: a controller WWN and the serial number Linux reads from it.
const (
	volumeWWN    = "0x60000000000000000000000000000001"
	volumeSerial = "01000000000000000000000000000060"
)

var sparseEvidence = []string{"identity-unproved", "capacity-unproved", "state-unproved", "protocol-unproved", "media-unproved", "chassis-unproved"}

func sparseHost() *physical {
	return &physical{power: "Off", diskIssue: linuxRequired, driveEvidence: sparseEvidence, driveStatus: driveStatus{"missing", "OK", "missing"}}
}

func fixedLinux(drive Drive) linuxDisk {
	return linuxDisk{Drive: drive, Fixed: true, Whole: true, Writable: true, Transport: "scsi"}
}

func linuxEvidence(b inventoryBinding, now time.Time, disks ...linuxDisk) bootEvidence {
	e := bootEvidence{Version: inventoryVersion, Request: b.Request, Completed: true, Cleaned: true, Started: now.Unix()}
	e.Report.Version, e.Report.Source, e.Report.Binding, e.Report.Disks = "machine-disk-inventory-v1", "linux", b, disks
	return e
}

// Proves: MACHINES-58, MACHINES-65, MACHINES-S29.
func TestLinuxInventoryDecides(t *testing.T) {
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: volumeWWN, SerialNumber: volumeSerial, SizeBytes: &size, OnInstall: "overwrite"}}
	host := sparseHost()
	if !host.needsLinux(hw) {
		t.Fatal("a sparse Redfish inventory must ask for Linux")
	}
	now := time.Now().Truncate(time.Second)
	b := inventoryBinding{Request: "request", Operation: "operation", Nonce: "nonce"}
	root := fixedLinux(Drive{WWN: volumeWWN, Serial: volumeSerial, Size: size})
	changed := func(change func(*linuxDisk)) linuxDisk {
		disk := root
		change(&disk)
		return disk
	}
	data := fixedLinux(Drive{Serial: "data", WWN: "0x5000000000000002", Size: size})
	check := func(name string, ok bool, disks ...linuxDisk) {
		t.Helper()
		got, err := linuxEvidence(b, now, disks...).verify(b, hw, host, now)
		if (err == nil) != ok {
			t.Fatalf("%s: accepted=%v: %v", name, err == nil, err)
		}
		if ok && (got.Source != "Linux" || got.Root.WWN != volumeWWN || got.Root.Serial != volumeSerial || got.Root.VolumeProof != "") {
			t.Fatal(name, got)
		}
	}
	check("one Linux disk over two Redfish drives", true, root)
	check("unselected disks are not counted", true, root, fixedLinux(Drive{Serial: "spare", Size: 2 * size}),
		linuxDisk{Drive: Drive{Serial: "usb-key", Size: size}, Fixed: false, Whole: true, Writable: true, Transport: "usb"},
		fixedLinux(Drive{WWN: "0x5000000000000009", Size: size}))
	check("root missing", false, fixedLinux(Drive{WWN: "0x5000000000000003", Serial: "other", Size: size}))
	check("root ambiguous", false, root, fixedLinux(Drive{WWN: volumeWWN, Serial: "other", Size: size}))
	check("root serial twice", false, root, fixedLinux(Drive{WWN: "0x5000000000000003", Serial: volumeSerial, Size: size}))
	check("an unnamed disk carries the root WWN", false, root, fixedLinux(Drive{WWN: volumeWWN, Size: size}))
	check("root size", false, changed(func(d *linuxDisk) { d.Size *= 2 }))
	check("removable root", false, changed(func(d *linuxDisk) { d.Fixed = false }))
	check("USB root", false, changed(func(d *linuxDisk) { d.Transport = "usb" }))
	check("network root", false, changed(func(d *linuxDisk) { d.Transport = "iscsi" }))
	check("read-only root", false, changed(func(d *linuxDisk) { d.Writable = false }))
	check("partition root", false, changed(func(d *linuxDisk) { d.Whole = false }))
	check("hidden root", false, changed(func(d *linuxDisk) { d.Hidden = true }))
	check("volume proof from Linux", false, changed(func(d *linuxDisk) { d.VolumeProof = strings.Repeat("a", 64) }))

	host.disks = []Drive{{Serial: "member-a", WWN: "0x5000000000000007", Size: size}, {WWN: volumeWWN, Size: size, VolumeProof: strings.Repeat("e", 64)}}
	check("members Redfish identified stay behind the volume", true, root)
	check("a Redfish drive with another size in Linux", false, root, fixedLinux(Drive{Serial: "member-a", Size: 2 * size}))
	check("a Redfish WWN with another size in Linux", false, root, fixedLinux(Drive{Serial: "renamed", WWN: "0x5000000000000007", Size: 2 * size}))
	check("a Redfish WWN with another size in an unnamed Linux disk", false, root, fixedLinux(Drive{WWN: "0x5000000000000007", Size: 2 * size}))
	host.disks = nil

	hw.DataDisks = []api.DataDisk{{SerialNumber: "data", SizeBytes: size}}
	check("declared data disk", true, root, data)
	check("declared data disk missing", false, root)
	check("declared data disk on USB", false, root, func() linuxDisk { d := data; d.Transport = "usb"; return d }())
	hw.DataDisks = nil

	e := linuxEvidence(b, now, root)
	e.Cleaned = false
	if _, err := e.verify(b, hw, host, now); err == nil {
		t.Fatal("accepted media left inserted")
	}
	e = linuxEvidence(b, now, root)
	e.Report.Binding.Nonce = "other"
	if _, err := e.verify(b, hw, host, now); err == nil {
		t.Fatal("accepted another boot's report")
	}
	e = linuxEvidence(b, now.Add(-31*time.Minute), root)
	if _, err := e.verify(b, hw, host, now); !errors.Is(err, staleInventory) {
		t.Fatal("accepted an expired report", err)
	}
	serialOnly := &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: volumeSerial, SizeBytes: &size, OnInstall: "overwrite"}}
	if _, err := linuxEvidence(b, now, changed(func(d *linuxDisk) { d.WWN = "" })).verify(b, serialOnly, host, now); err == nil {
		t.Fatal("overwrite without a WWN for the installer")
	}
}

// The Agent formats other bootable disks; RHEL touches only declared disks.
//
// Proves: MACHINES-65, MACHINES-S29.
func TestAgentOverwriteNeedsEveryLocalDiskDeclared(t *testing.T) {
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: volumeWWN, SerialNumber: volumeSerial, SizeBytes: &size, OnInstall: "overwrite"}}
	now := time.Now().Truncate(time.Second)
	b := inventoryBinding{Request: "request", Operation: "operation", Nonce: "nonce"}
	root := fixedLinux(Drive{WWN: volumeWWN, Serial: volumeSerial, Size: size})
	data := fixedLinux(Drive{Serial: "data", WWN: "0x5000000000000002", Size: size})
	usb := linuxDisk{Drive: Drive{Serial: "usb-key", Size: size}, Whole: true, Writable: true, Transport: "usb"}
	removable := fixedLinux(Drive{Serial: "card", Size: size})
	removable.Fixed = false
	hidden := fixedLinux(Drive{Serial: "path", Size: size})
	hidden.Hidden = true
	readOnly := fixedLinux(Drive{Serial: "rom", Size: size})
	readOnly.Writable = false
	agent := func(name string, ok bool, disks ...linuxDisk) {
		t.Helper()
		host := sparseHost()
		host.claim, host.proof = workspace.MachineClaim{Machine: "Machine/node"}, workspace.MachineClaim{Machine: "Machine/node", UUID: "example"}
		got, err := linuxEvidence(b, now, disks...).verify(b, hw, host, now)
		if err != nil {
			t.Fatal(name, err)
		}
		host.linuxUndeclared = got.undeclared
		err = host.agentDisks("node", hw)
		if (err == nil) != ok || err != nil && err.Error() != "machines.disk-ambiguous: Machine/node — Linux shows a local disk that is not declared; declare it as a data disk or remove it before an OpenShift install" {
			t.Fatalf("%s: accepted=%v: %v", name, err == nil, err)
		}
		os := osInstall{hardware: host, m: &api.MachineSpec{Hardware: hw}, name: "node"}
		host.disks, host.diskIssue = got.Drives, ""
		if _, err := os.diskEffects(diskReview{}, engine.Decision{Step: "RHELInstall/node"}); err != nil {
			t.Fatalf("%s: RHEL must ignore undeclared disks: %v", name, err)
		}
	}
	agent("only the root", true, root)
	agent("USB, removable, hidden and read-only disks are not installer targets", true, root, usb, removable, hidden, readOnly)
	agent("an undeclared local disk", false, root, data)
	agent("an undeclared local disk without a serial number", false, root, fixedLinux(Drive{WWN: "0x5000000000000009", Size: size}))
	agent("an undeclared NVMe disk", false, root, func() linuxDisk { d := data; d.Transport = "nvme"; return d }())
	hw.DataDisks = []api.DataDisk{{SerialNumber: "data", SizeBytes: size}}
	agent("a declared data disk", true, root, data)
	hw.DataDisks = nil
	keep := &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "blank", SizeBytes: &size}}
	host := &physical{linuxUndeclared: 1}
	if err := host.agentDisks("node", keep); err != nil {
		t.Fatal("a requireBlank root has blank-disk evidence of its own", err)
	}
}

// Proves: MACHINES-65.
func TestAgentRootHints(t *testing.T) {
	direct := "0x5000000000000001"
	for _, c := range []struct {
		name, serial, wwn string
		linux             bool
		want              object
	}{
		{"a Linux logical volume by its WWN alone", volumeSerial, volumeWWN, true, object{"wwn": volumeWWN}},
		{"a Linux direct disk by WWN and serial number", "direct", direct, true, object{"serialNumber": "direct", "wwn": direct}},
		{"a Redfish volume by WWN and serial number", volumeSerial, volumeWWN, false, object{"serialNumber": volumeSerial, "wwn": volumeWWN}},
		{"a Redfish volume without a serial number", "", volumeWWN, false, object{"wwn": volumeWWN}},
		{"a serial number alone", "direct", "", true, object{"serialNumber": "direct"}},
	} {
		if got := agentRootHints(c.serial, c.wwn, c.linux); !reflect.DeepEqual(got, c.want) {
			t.Fatal(c.name, got)
		}
	}
}

// Proves: MACHINES-58, MACHINES-S20, MACHINES-S29.
func TestRedfishShortcutOrContradiction(t *testing.T) {
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: "0x5000000000000001", SerialNumber: "alpha", SizeBytes: &size, OnInstall: "overwrite"}}
	qualified := &physical{power: "Off", disks: []Drive{{Serial: "alpha", WWN: "0x5000000000000001", Size: size}, {Serial: "bravo", Size: size}}}
	if qualified.needsLinux(hw) {
		t.Fatal("a qualified Redfish inventory must skip the boot")
	}
	if got, err := (&Control{}).inventory(qualified, hw); err != nil || got.Source != "Redfish" || got.Root.Serial != "alpha" {
		t.Fatal(got, err)
	}
	unselected := &physical{power: "Off", disks: []Drive{{Serial: "bravo", Size: size}}}
	if !unselected.needsLinux(hw) {
		t.Fatal("a qualified inventory that misses the root must ask for Linux")
	}
	if (&physical{}).needsLinux(nil) || (&physical{diskIssue: linuxRequired}).needsLinux(&api.MachineHardware{}) {
		t.Fatal("Linux without a declared root")
	}
	for _, issue := range []string{"fixed", "available", "drive-health", "volume-health"} {
		d := &physical{power: "Off", diskIssue: issue}
		if d.needsLinux(hw) {
			t.Fatal("a contradiction booted Linux", issue)
		}
		if _, err := (&Control{}).inventory(d, hw); err == nil || !strings.Contains(err.Error(), "A Linux report cannot override conflicting hardware evidence") {
			t.Fatal(issue, err)
		}
	}
	if _, err := (&Control{}).inventory(sparseHost(), hw); err == nil || !strings.Contains(err.Error(), "The RAM-only Linux inventory decides") {
		t.Fatal(err)
	}
}

// Proves: MACHINES-58, MACHINES-S29.
func TestDriveEvidenceMessage(t *testing.T) {
	cold := driveStatus{"missing", "OK", "missing"}
	for _, c := range []struct {
		issue, power string
		status       driveStatus
		evidence     []string
		want         string
	}{
		{linuxRequired, "Off", cold, sparseEvidence, "Redfish did not prove the drive inventory: no usable drive serial number or WWN, no usable drive capacity, drive state not reported as Enabled, protocol not reported as SAS, SATA or NVMe, media type not reported as HDD, SSD or SMR, no chassis link to the system (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{linuxRequired, "On", driveStatus{"Enabled", "Warning", "OK"}, []string{"health-unproved"}, "Redfish did not prove the drive inventory: drive health not reported as OK (power On, Drive.Status.State Enabled, Health Warning, HealthRollup OK)"},
		{"fixed", "Off", cold, []string{"removable-true"}, "Redfish reports a drive that is not a fixed local drive: removable media (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "Off", cold, []string{"protocol-nonlocal"}, "Redfish reports a drive that is not a fixed local drive: network or removable protocol (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "Off", cold, []string{"protocol-unproved"}, "Redfish reports a drive that is not a fixed local drive (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "Off", driveStatus{"missing", "private detail", "missing"}, []string{"private detail"}, "Redfish reports a drive that is not a fixed local drive (power Off, Drive.Status.State missing, Health unrecognized, HealthRollup missing)"},
		{"drive-health", "Off", driveStatus{}, nil, "Redfish reported a critical drive health or a predicted failure. Check the storage controller before retrying"},
		{"", "Off", driveStatus{}, nil, "The Redfish drive inventory does not select the declared root and data disks"},
	} {
		d := &physical{power: c.power, diskIssue: c.issue, driveStatus: c.status, driveEvidence: c.evidence}
		if got := d.inventoryProblem(); got != c.want {
			t.Errorf("%s %v:\n got %s\nwant %s", c.issue, c.evidence, got, c.want)
		}
	}
	for _, c := range []struct {
		issue    string
		evidence []string
		ok       bool
	}{
		{linuxRequired, sparseEvidence, true},
		{linuxRequired, nil, false},
		{linuxRequired, []string{"removable-true"}, false},
		{linuxRequired, []string{"protocol-unproved", "protocol-unproved"}, false},
		{"fixed", []string{"chassis-link-conflict", "network-attached"}, true},
		{"fixed", []string{"protocol-unproved"}, false},
		{"available", nil, true},
		{"available", []string{"protocol-unproved"}, false},
		{"", []string{"protocol-unproved"}, false},
	} {
		if validDriveEvidence(c.issue, c.evidence) != c.ok {
			t.Errorf("%s %v: want %v", c.issue, c.evidence, c.ok)
		}
	}
	for issue, ok := range map[string]bool{"": true, linuxRequired: true, "fixed": true, "volume-health": true, "state-pending": false, "storage": false, "untrusted payload": false} {
		if validDiskIssue(issue) != ok {
			t.Error(issue)
		}
	}
}

// Proves: MACHINES-58, SAFETY-26, MACHINES-S29.
func TestDiscoveryPlansTheLinuxBoot(t *testing.T) {
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(t.Context(), "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := platformRuntime(t)
	p.active, p.store = active, store
	name := "ceph-dc1-01"
	m := p.index["Machine/"+name].Spec.(*api.MachineSpec)
	d := sparseHost()
	d.proof = workspace.MachineClaim{Machine: "Machine/" + name, Endpoint: "https://bmc.example.test"}
	if _, _, err := p.planInventory(name, m, &Control{}, d, &engine.State{}); !errors.Is(err, engine.AwaitingInput) {
		t.Fatal("a powered-off sparse host must wait for the planned image and listener", err)
	}
	ref, server, err := p.discoveryMedia(name, m)
	if err != nil {
		t.Fatal(err)
	}
	done := &engine.State{Records: map[string]engine.Record{api.MachineImage.ID(ref): {Outcome: "done"}, api.ArtifactServer.ID(server.ServerRef): {Outcome: "done"}}}
	var stop *InventoryStop
	if _, _, err := p.planInventory(name, m, &Control{}, d, done); err == nil || !strings.Contains(err.Error(), "verify the catalog media") || !errors.As(err, &stop) || stop.Next() != "bootwright controller check --context example" {
		t.Fatal("a powered-off sparse host must reach the boot media and name the check that resolves it", err)
	}
	d.power = "On"
	_, _, err = p.planInventory(name, m, &Control{}, d, done)
	if want := "safety.machine-on: Machine/ceph-dc1-01 is powered on; power it off with bootwright machine power stop --context example --name ceph-dc1-01, because a powered-off inventory is confirmed by a RAM-only Linux boot"; err == nil || err.Error() != want || !errors.Is(err, diagnostics.ErrMachineOn) {
		t.Fatalf("got %v\nwant %s", err, want)
	}
}

type inventoryAdapter struct {
	*controller
	calls    int
	previous inventoryBinding
	root     object
	fail     error
}

func (a *inventoryAdapter) Local(ctx context.Context, bk runner.Book, vars any) ([]byte, error) {
	if bk.Path != "managedos/discovery_apply.yml" {
		raw, err := a.controller.Local(ctx, bk, vars)
		if err != nil || a.diskIssue != linuxRequired {
			return raw, err
		}
		var reply struct{ Evidence physicalEvidence }
		if err = json.Unmarshal(raw, &reply); err != nil {
			return nil, err
		}
		reply.Evidence.DriveStatus = driveStatus{"missing", "OK", "missing"}
		reply.Evidence.DriveEvidence = sparseEvidence
		reply.Evidence.Drives = []Drive{}
		return json.Marshal(reply)
	}
	a.calls++
	if a.fail != nil {
		return nil, a.fail
	}
	m := vars.(object)["bootwright_disk_discovery_material"].(map[string]string)
	raw, err := base64.StdEncoding.DecodeString(m["bindingBase64"])
	var b inventoryBinding
	if err != nil || json.Unmarshal(raw, &b) != nil || m["artifactCertificate"] == "" || m["bootMediaPath"] == "" {
		a.t.Fatal("unbound inventory")
	}
	if lent, err := os.ReadFile(m["artifactCertificate"]); err != nil || string(lent) != string(servingLeaf)+string(servingIssuer) {
		a.t.Fatalf("the BMC must receive the serving certificate and its issuer: %q %v", lent, err)
	}
	if a.calls == 1 {
		a.previous = b
		return nil, errors.New("interrupted")
	}
	if b.Operation == a.previous.Operation && digest(a.previous) != digest(b) {
		a.t.Fatal("changed request during retry")
	}
	report := object{"version": "machine-disk-inventory-v1", "binding": b, "source": "linux", "disks": []object{a.root}}
	return json.Marshal(object{"evidence": object{"version": inventoryVersion, "completed": true, "cleaned": true, "request": b.Request, "report": report, "bootStartedAt": time.Now().Unix()}})
}

// The replay of S29: two sparse Redfish drives, one Linux RAID volume disk.
//
// Proves: MACHINES-33, MACHINES-58, MACHINES-65, SAFETY-26, MACHINES-S29.
func TestInventoryBootReplay(t *testing.T) {
	ctx := t.Context()
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: volumeWWN, SerialNumber: volumeSerial, SizeBytes: &size, OnInstall: "overwrite"}}
	linuxRoot := object{"serialNumber": volumeSerial, "wwn": volumeWWN, "sizeBytes": size, "whole": true, "fixed": true, "writable": true, "hidden": false, "transport": "scsi"}
	adapter := &inventoryAdapter{controller: &controller{t: t, uuid: "11111111-1111-1111-1111-111111111111", mac: "00:00:5e:00:53:01", diskIssue: linuxRequired}, root: linuxRoot}
	h := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://example.test/redfish/v1/Systems/1", CredentialsRef: "bmc", TLS: &api.BMCTLS{TrustBundleRef: "ca"}}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: adapter.mac}}}
	read := func(login, bundle string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("test"), "password": []byte("fake"), "tls.crt": servingLeaf, "ca.crt": servingIssuer}, map[string][]byte{"ca.crt": []byte("synthetic")}, nil
	}
	s := plan.Step{ID: "Machine/node", Object: "Machine/node", Request: strings.Repeat("a", 64)}
	d := newPhysical(store, active.ID, s.Object, hw, h, adapter, read)
	d.identity = func() (controllerIdentity, error) {
		return controllerIdentity{uuid: "44444444-4444-4444-4444-444444444444", addresses: []string{"00:00:5e:00:53:02"}}, nil
	}
	d.active, d.commit, d.hardware = active, "head", hw
	d.requestRootInventory(hw)
	observe := func() error { _, err := d.Observe(ctx, s, engine.Record{}); return err }
	if err := observe(); err == nil || !strings.Contains(err.Error(), "Redfish did not prove the drive inventory: no usable drive serial number or WWN") || !strings.Contains(err.Error(), "has no planned RAM-only Linux inventory") {
		t.Fatal("a plan without an inventory step must name the missing inventory", err)
	}
	d.inventoryPlanned = true
	if err := observe(); err != nil || !d.linuxPending {
		t.Fatal("a planned inventory step must leave the disks pending", err)
	}
	effect, err := d.installReview("node", "test", hw)
	if err != nil || effect["action"] != "overwrite-root" || effect["inventory"] != "planned" || effect["wwn"] != volumeWWN || effect["serialNumber"] != volumeSerial || effect["sizeBytes"] != size {
		t.Fatal("the preview must review the declared identity", effect, err)
	}
	if _, err := d.root(active.ID, "node", d.proof.Identity(), hw); !errors.Is(err, engine.AwaitingInput) {
		t.Fatal("the installation must wait for the inventory step", err)
	}
	d.discovery = true
	if err := observe(); err != nil || !d.needsLinux(hw) {
		t.Fatal("discovery must plan the RAM-only boot", err)
	}
	boot := func(operation string) *InventoryBoot {
		b := inventoryBinding{Owner: active.ID, Context: active.Name, Machine: "node", Claim: d.proof.Identity(), Commit: "head", UUID: d.proof.UUID, SystemSerial: d.proof.Serial, MACs: d.proof.Addresses, Operation: operation, Request: s.Request, Tool: ansible.Digest()}
		return &InventoryBoot{active: active, control: &Control{step: s}, host: d, spec: hw, cert: "tls", binding: b, path: "synthetic"}
	}
	j := boot("op-" + strings.Repeat("a", 32))
	if _, err = j.Run(ctx); err == nil || adapter.calls != 0 {
		t.Fatal("boot without reservation")
	}
	if err = store.ReserveHardware([]workspace.MachineClaim{j.Claim()}); err != nil {
		t.Fatal(err)
	}
	if _, err = j.Run(ctx); err == nil || adapter.calls != 1 {
		t.Fatal(err)
	}
	if saved, err := latestInventory(active, "node"); err != nil || saved.Evidence != nil || saved.Binding.Operation != j.binding.Operation {
		t.Fatal(saved, err)
	}
	j.resume = true
	if got, err := j.Run(ctx); err != nil || got.Root.WWN != volumeWWN || got.Root.Serial != volumeSerial || got.Source != "Linux" {
		t.Fatal(got, err)
	}

	d.discovery = false
	if err := observe(); err != nil || d.linuxPending {
		t.Fatal("apply must admit the Linux inventory", err)
	}
	if disk, err := d.root(active.ID, "node", d.proof.Identity(), hw); err != nil || disk.WWN != volumeWWN {
		t.Fatal("a report that matches the reviewed declaration must continue without a second review", disk, err)
	}
	saved, err := latestInventory(active, "node")
	if err != nil || saved.Evidence == nil {
		t.Fatal(saved, err)
	}
	aged, earlier := *saved.Evidence, saved.Binding
	earlier.Operation = "op-" + strings.Repeat("e", 32)
	aged.Started -= int64((31 * time.Minute).Seconds())
	aged.Report.Binding = earlier
	if err = (inventoryRecord{Binding: earlier, Evidence: &aged}).save(active); err != nil {
		t.Fatal(err)
	}
	d.admittedLinux = digest(aged)
	d.booted = func(string) string { return "" }
	if err := observe(); err != nil || !d.linuxPending {
		t.Fatal("an expired report that this run did not boot must boot again", err)
	}
	d.admittedLinux = digest(aged)
	d.booted = func(string) string { return earlier.Operation }
	if err := observe(); err != nil || d.linuxPending {
		t.Fatal("the report this run's inventory step booted must stay valid for the run", err)
	}
	effect, err = d.installReview("node", "test", hw)
	if err != nil || effect["action"] != "overwrite-root" || effect["wwn"] != volumeWWN || effect["serialNumber"] != volumeSerial {
		t.Fatal("apply must plan the installation from the Linux inventory", effect, err)
	}
	if err := d.agentDisks("node", hw); err != nil {
		t.Fatal("the Agent install must accept a machine whose only local disk is the root", err)
	}
	selected, err := d.selectDrive(hw)
	sel := selected.selector()
	if err != nil || sel["linuxProof"] != d.linuxProof || sel["wwn"] != volumeWWN || sel["serialNumber"] != volumeSerial || sel["sizeBytes"] != size {
		t.Fatal("the pre-boot check must carry the admitted report", sel, err)
	}

	d.discovery = true
	again := boot("op-" + strings.Repeat("b", 32))
	if _, err := again.Run(ctx); err != nil {
		t.Fatal(err)
	}
	d.discovery = false
	if err := observe(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.installReview("node", "test", hw); err == nil || !strings.Contains(err.Error(), "the reviewed OS disk changed") {
		t.Fatal("a new Linux report must not replace the reviewed root", err)
	}

	d.discovery = true
	adapter.root = object{"serialNumber": volumeSerial, "wwn": "0x60000000000000000000000000000002", "sizeBytes": size, "whole": true, "fixed": true, "writable": true, "hidden": false, "transport": "scsi"}
	if _, err := boot("op-" + strings.Repeat("c", 32)).Run(ctx); err == nil || !strings.Contains(err.Error(), "machines.disk-ambiguous") {
		t.Fatal("a changed Linux root identity was admitted", err)
	}
	d.discovery = false
	if err := observe(); err == nil || !strings.Contains(err.Error(), "machines.disk-ambiguous") {
		t.Fatal("apply admitted a changed Linux root identity", err)
	}
	adapter.root = linuxRoot

	d.commit = "changed"
	if err := observe(); err != nil || !d.linuxPending {
		t.Fatal("an obsolete report must leave the planned inventory pending", err)
	}
	d.inventoryPlanned = false
	if err := observe(); err == nil {
		t.Fatal("accepted obsolete report")
	}

	d.commit, d.discovery = "head", true
	if err := observe(); err != nil {
		t.Fatal(err)
	}
	promoted := boot("op-" + strings.Repeat("d", 32))
	if err := store.TakeClaim(promoted.Claim()); err != nil {
		t.Fatal(err)
	}
	calls := adapter.calls
	if _, err := promoted.Run(ctx); err == nil || !strings.Contains(err.Error(), "held without a recorded claim step") || adapter.calls != calls {
		t.Fatal("a promoted claim without its records must refuse the boot", err)
	}
}

// Proves: MACHINES-48, MACHINES-58, MACHINES-65.
func TestInventoryWorkerContract(t *testing.T) {
	p := platformRuntime(t)
	p.active.ID = "ctx-" + strings.Repeat("1", 32)
	d := &physical{proof: workspace.MachineClaim{Endpoint: "https://bmc.example.test"}}
	media := workspace.Media{Name: "boot.iso"}
	media.Digest, media.Size = strings.Repeat("a", 64), 4096
	for _, name := range []string{"ceph-dc1-01", "ocp-west-01"} {
		t.Run(name, func(t *testing.T) {
			m := p.index["Machine/"+name].Spec.(*api.MachineSpec)
			if m.OS.Install == nil {
				m.Hardware.MaintenanceImageRef = "inventory"
			}
			ref, server, err := p.discoveryMedia(name, m)
			if err != nil || ref == "" || server.ServerRef == "" {
				t.Fatal(ref, server, err)
			}
			base, dir, _, err := p.mediaServer(server)
			if err != nil {
				t.Fatal(err)
			}
			req, err := p.inventoryRequest(name, m, d, media, base, dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := mustJSON(t, req["ssh"]); string(got) != `{"port":22}` {
				t.Fatalf("the RAM inventory answers SSH on %s, not the install address's port 22", got)
			}
			b := inventoryBinding{Owner: p.active.ID, Context: p.active.Name, Machine: name, SystemSerial: "unit", Attempt: "attempt-000001", Operation: "op-" + strings.Repeat("b", 32), Request: digest(req), Media: media.Digest, Tool: ansible.Digest(), Nonce: strings.Repeat("c", 64)}
			data, err := json.Marshal([]any{req, b})
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "python3", "-I", "-B", "-c", `
import sys, json
sys.path.insert(0,"../../ansible/collections")
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_controller as controller, disk_discovery_worker as worker
req,b = json.load(sys.stdin)
controller.validate(req,b["requestDigest"],b)
nics = req["interfaces"]
assert worker.network_commands(req["network"],nics,{n["macAddress"].lower(): "eth"+str(i) for i,n in enumerate(nics)})
`)
			cmd.Stdin = bytes.NewReader(data)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v", out, err)
			}
		})
	}
}
