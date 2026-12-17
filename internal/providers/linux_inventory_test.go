package providers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/ansible"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: MACHINES-58, MACHINES-65, MACHINES-S20.
func TestLinuxInventory(t *testing.T) {
	size := int64(8192)
	root := Drive{WWN: "0x60000000000000000000000000000001", Serial: "logical", Size: size}
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: root.WWN, SerialNumber: root.Serial, SizeBytes: &size, OnInstall: "overwrite"}}
	volume := Drive{WWN: root.WWN, Size: size, VolumeProof: strings.Repeat("a", 64)}
	host := &physical{disks: []Drive{volume}}
	if !host.needsLinux(hw) {
		t.Fatal("missing OS serial did not request Linux")
	}
	now := time.Now().Truncate(time.Second)
	binding := inventoryBinding{Request: "request", Operation: "operation", Nonce: "nonce"}
	evidence := bootEvidence{Version: inventoryVersion, Request: binding.Request, Completed: true, Cleaned: true, Started: now.Unix()}
	evidence.Report.Version = "machine-disk-inventory-v1"
	evidence.Report.Source = "linux"
	evidence.Report.Binding = binding
	disk := linuxDisk{Drive: root, Fixed: true, Whole: true, Writable: true, Transport: "scsi"}
	evidence.Report.Disks = []linuxDisk{disk}
	check := func(ok bool) {
		t.Helper()
		result, err := evidence.verify(binding, hw, host, now)
		if (err == nil) != ok {
			t.Fatalf("wanted accepted=%v, got %v", ok, err)
		}
		if ok && (result.Root.Serial != root.Serial || result.Root.VolumeProof != volume.VolumeProof || result.Source != "Linux") {
			t.Fatal(result)
		}
	}
	check(true)
	evidence.Cleaned = false
	check(false)
	evidence.Cleaned = true
	evidence.Report.Binding.Nonce = "other"
	check(false)
	evidence.Report.Binding = binding
	evidence.Started = now.Add(-31 * time.Minute).Unix()
	check(false)
	evidence.Started = now.Unix()
	for _, change := range []func(*linuxDisk){
		func(d *linuxDisk) { d.WWN = "0x5000000000000001" }, func(d *linuxDisk) { d.Serial = "member" },
		func(d *linuxDisk) { d.Size *= 2 }, func(d *linuxDisk) { d.Hidden = true }, func(d *linuxDisk) { d.Fixed = false },
		func(d *linuxDisk) { d.Transport = "usb" }, func(d *linuxDisk) { d.Whole = false },
	} {
		bad := disk
		change(&bad)
		evidence.Report.Disks[0] = bad
		check(false)
	}
	data := linuxDisk{Drive: Drive{Serial: "data", Size: size}, Transport: "nvme", Writable: true, Whole: true, Fixed: true}
	evidence.Report.Disks = []linuxDisk{disk, data}
	check(false)
	hw.DataDisks = []api.DataDisk{{SerialNumber: "data", SizeBytes: size}}
	host.disks = append(host.disks, data.Drive)
	if !host.needsLinux(hw) {
		t.Fatal("missing volume serial")
	}
	host.disks[1].Serial = "wrong"
	if host.needsLinux(hw) {
		t.Fatal("boot requested around a conflicting data disk")
	}
	host.disks[1] = data.Drive
	check(true)
	evidence.Report.Disks = []linuxDisk{disk}
	check(false)
	for _, issue := range []string{"volume-health", "members", "volume", "naa", "state", "unknown"} {
		if (&physical{diskIssue: issue}).needsLinux(hw) {
			t.Fatal("bypassed", issue)
		}
	}
}

type inventoryAdapter struct {
	*controller
	calls     int
	previous  inventoryBinding
	diskProof string
}

func (a *inventoryAdapter) Local(ctx context.Context, bk runner.Book, vars any) ([]byte, error) {
	book := bk.Path
	if book != "managedos/discovery_apply.yml" {
		raw, err := a.controller.Local(ctx, bk, vars)
		if err != nil || a.diskIssue != pendingState {
			return raw, err
		}
		var reply struct{ Evidence physicalEvidence }
		if err = json.Unmarshal(raw, &reply); err != nil {
			return nil, err
		}
		reply.Evidence.DriveStatus = driveStatus{"missing", "OK", "missing"}
		reply.Evidence.DiskProof = a.diskProof
		reply.Evidence.Drives = []Drive{{Serial: "logical", WWN: "0x5000000000000001", Size: 8192}}
		return json.Marshal(reply)
	}
	a.calls++
	m := vars.(object)["bootwright_disk_discovery_material"].(map[string]string)
	raw, err := base64.StdEncoding.DecodeString(m["bindingBase64"])
	var b inventoryBinding
	if err != nil || json.Unmarshal(raw, &b) != nil || m["artifactCertificate"] == "" || m["bootMediaPath"] == "" {
		a.t.Fatal("unbound inventory")
	}
	if a.calls == 1 {
		a.previous = b
		return nil, errors.New("interrupted")
	}
	if digest(a.previous) != digest(b) {
		a.t.Fatal("changed request during retry")
	}
	disk := object{"serialNumber": "logical", "wwn": "0x5000000000000001", "sizeBytes": 8192, "whole": true, "fixed": true, "writable": true, "hidden": false, "transport": "scsi"}
	report := object{"version": "machine-disk-inventory-v1", "binding": b, "source": "linux", "disks": []object{disk}}
	return json.Marshal(object{"evidence": object{"version": inventoryVersion, "completed": true, "cleaned": true, "request": b.Request, "report": report, "bootStartedAt": time.Now().Unix()}})
}

// Proves: MACHINES-58, MACHINES-65, SAFETY-26.
func TestInventoryBootReplay(t *testing.T) {
	for _, issue := range []string{"empty", pendingState} {
		t.Run(issue, func(t *testing.T) { testInventoryBootReplay(t, issue) })
	}
}

func testInventoryBootReplay(t *testing.T, issue string) {
	ctx := t.Context()
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: "0x5000000000000001", SerialNumber: "logical", SizeBytes: &size, OnInstall: "overwrite"}}
	adapter := &inventoryAdapter{controller: &controller{t: t, uuid: "11111111-1111-1111-1111-111111111111", mac: "00:00:5e:00:53:01", diskIssue: issue}, diskProof: strings.Repeat("f", 64)}
	h := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://example.test/redfish/v1/Systems/1", CredentialsRef: "bmc", TLS: &api.BMCTLS{TrustBundleRef: "ca"}}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: adapter.mac}}}
	read := func(login, bundle string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("test"), "password": []byte("fake"), "tls.crt": []byte("synthetic")}, map[string][]byte{"ca.crt": []byte("synthetic")}, nil
	}
	s := plan.Step{ID: "Machine/node", Object: "Machine/node", Request: strings.Repeat("a", 64)}
	d := newPhysical(store, active.ID, s.Object, hw, h, adapter, read)
	d.identity = func() (controllerIdentity, error) {
		return controllerIdentity{uuid: "44444444-4444-4444-4444-444444444444", addresses: []string{"00:00:5e:00:53:02"}}, nil
	}
	d.active, d.commit, d.hardware, d.readDisks = active, "head", hw, true
	observe := func() error { _, err := d.Observe(ctx, s, engine.Record{}); return err }
	if err := observe(); err == nil || !strings.Contains(err.Error(), "machine discover") {
		t.Fatal("missing discovery advice", err)
	}
	d.discovery = true
	if err := observe(); err != nil {
		t.Fatal(err)
	}
	b := inventoryBinding{Owner: active.ID, Context: active.Name, Machine: "node", Claim: d.proof.Identity(), Storage: d.storageIdentity(), Commit: "head", UUID: d.proof.UUID, SystemSerial: d.proof.Serial, MACs: d.proof.Addresses, Operation: "op-" + strings.Repeat("a", 32), Request: s.Request, Tool: ansible.Digest()}
	j := &InventoryBoot{active: active, control: &Control{step: s}, host: d, spec: hw, cert: "tls", binding: b, path: "synthetic"}
	if _, err = j.Run(ctx); err == nil || adapter.calls != 0 {
		t.Fatal("boot without reservation")
	}
	if err = store.ReserveHardware([]workspace.MachineClaim{j.Claim()}); err != nil {
		t.Fatal(err)
	}
	if _, err = j.Run(ctx); err == nil || adapter.calls != 1 {
		t.Fatal(err)
	}
	saved, err := latestInventory(active, "node")
	if err != nil || saved.Evidence != nil || saved.Binding.Operation != b.Operation {
		t.Fatal(err)
	}
	j.resume = true
	if got, err := j.Run(ctx); err != nil || got.Root.Serial != "logical" {
		t.Fatal(err, got)
	}
	d.discovery = false
	if err := observe(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.installReview("node", "test", hw); err != nil {
		t.Fatal(err)
	}
	if issue == pendingState {
		original := adapter.diskProof
		for _, proof := range []string{"", strings.Repeat("0", 64)} {
			adapter.diskProof = proof
			if err := observe(); err == nil {
				t.Fatal("accepted changed or absent drive evidence")
			}
		}
		adapter.diskProof = original
	}
	d.commit = "changed"
	if err := observe(); err == nil {
		t.Fatal("accepted obsolete report")
	}
}

// Proves: MACHINES-58, MACHINES-65.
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

// Proves: MACHINES-58, MACHINES-65.
func TestColdDriveState(t *testing.T) {
	size := int64(8192)
	root := Drive{Serial: "logical", WWN: "0x5000000000000001", Size: size}
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: root.WWN, SizeBytes: &size, OnInstall: "overwrite"}}
	d := &physical{power: "Off", diskIssue: pendingState, diskProof: strings.Repeat("b", 64), driveStatus: driveStatus{"missing", "OK", "missing"}, disks: []Drive{root}}
	if !d.needsLinux(hw) {
		t.Fatal("missing state must require Linux")
	}
	if _, err := (&Control{}).inventory(d, hw); err == nil {
		t.Fatal("accepted Redfish alone")
	}
	d.disks[0].Size *= 2
	if d.needsLinux(hw) {
		t.Fatal("requested boot around capacity mismatch")
	}
	d.disks[0] = root
	d.power = "On"
	if d.needsLinux(hw) {
		t.Fatal("booting running host")
	}
	d.power = "Off"
	d.driveStatus.Health = "Critical"
	if d.needsLinux(hw) {
		t.Fatal("overrode failed health")
	}
	d.driveStatus.Health = "private detail"
	if strings.Contains(d.inventoryProblem(), "private") {
		t.Fatal("arbitrary adapter output")
	}
	d.driveStatus.Health = "OK"
	d.disks[0].Serial = ""
	d.disks[0].VolumeProof = strings.Repeat("a", 64)
	now := time.Now()
	b := inventoryBinding{Request: "request"}
	e := bootEvidence{Version: inventoryVersion, Request: b.Request, Completed: true, Cleaned: true, Started: now.Unix()}
	e.Report.Version, e.Report.Source, e.Report.Binding = "machine-disk-inventory-v1", "linux", b
	e.Report.Disks = []linuxDisk{{Drive: root, Fixed: true, Whole: true, Writable: true, Transport: "scsi"}}
	got, err := e.verify(b, hw, d, now)
	if err != nil {
		t.Fatal(err)
	}
	d.disks = got.Drives
	d.linuxProof = digest(e)
	selected, err := d.selectDrive(hw)
	if err != nil {
		t.Fatal(err)
	}
	sel := selected.selector()
	if sel["diskProof"] != d.diskProof || sel["volumeProof"] == nil || sel["serialNumber"] != root.Serial || sel["linuxIssue"] != pendingState {
		t.Fatal(sel)
	}
}
