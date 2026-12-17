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
	calls         int
	previous      inventoryBinding
	diskProof     string
	fixedEvidence []string
	unidentified  int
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
		reply.Evidence.FixedEvidence = a.fixedEvidence
		reply.Evidence.Drives = []Drive{{Serial: "logical", WWN: "0x5000000000000001", Size: 8192}}
		if reply.Evidence.Unidentified = a.unidentified; a.unidentified > 0 {
			reply.Evidence.Drives = []Drive{}
		}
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
		t.Run(issue, func(t *testing.T) { testInventoryBootReplay(t, issue, nil, 0) })
	}
	// Proves: MACHINES-S29.
	t.Run("cold-fixed-evidence", func(t *testing.T) {
		testInventoryBootReplay(t, pendingState, []string{"chassis-link-missing", "protocol-unproved"}, 0)
	})
	t.Run("cold-unproved-protocol", func(t *testing.T) {
		testInventoryBootReplay(t, pendingState, []string{"protocol-unproved"}, 0)
	})
	t.Run("cold-unidentified", func(t *testing.T) {
		testInventoryBootReplay(t, pendingState, []string{"identity-unproved", "protocol-unproved"}, 1)
	})
}

func fixedEvidencePhrase(values []string) string {
	phrases := map[string]string{"chassis-link-missing": "system chassis link missing", "protocol-unproved": "protocol not reported as SAS, SATA or NVMe", "identity-unproved": "drive identity not reported"}
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = phrases[value]
	}
	return strings.Join(out, ", ")
}

func testInventoryBootReplay(t *testing.T, issue string, fixedEvidence []string, unidentified int) {
	ctx := t.Context()
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: "0x5000000000000001", SerialNumber: "logical", SizeBytes: &size, OnInstall: "overwrite"}}
	adapter := &inventoryAdapter{controller: &controller{t: t, uuid: "11111111-1111-1111-1111-111111111111", mac: "00:00:5e:00:53:01", diskIssue: issue}, diskProof: strings.Repeat("f", 64), fixedEvidence: fixedEvidence, unidentified: unidentified}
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
	} else if fixedEvidence != nil && !strings.Contains(err.Error(), "needs Linux confirmation of fixed local drives: "+fixedEvidencePhrase(fixedEvidence)+" (power Off") {
		t.Fatal("missing fixed evidence", err)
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
	if unidentified > 0 && (len(d.disks) != 0 || d.unidentified != unidentified || !d.needsLinux(hw)) {
		t.Fatal("an unidentified cold drive must plan the inventory boot", d.disks, d.unidentified)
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
		if unidentified > 0 {
			adapter.unidentified = unidentified + 1
			if err := observe(); err == nil {
				t.Fatal("accepted a changed unidentified drive count")
			}
			adapter.unidentified = unidentified
		}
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

// Proves: MACHINES-58, MACHINES-S29.
func TestFixedEvidenceMessage(t *testing.T) {
	cold := driveStatus{"missing", "OK", "missing"}
	for _, c := range []struct {
		issue, power string
		status       driveStatus
		evidence     []string
		want         string
	}{
		{"fixed", "Off", cold, []string{"protocol-unproved"}, "Redfish did not confirm fixed drives: protocol not reported as SAS, SATA or NVMe. Check media type, protocol and system and drive chassis links (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "On", driveStatus{"Enabled", "OK", "OK"}, []string{"media-unproved"}, "Redfish did not confirm fixed drives: media type not reported as HDD, SSD or SMR. Check media type, protocol and system and drive chassis links (power On, Drive.Status.State Enabled, Health OK, HealthRollup OK)"},
		{"fixed", "Off", cold, []string{"protocol-nonlocal"}, "Redfish did not confirm fixed drives: network or removable protocol. Check media type, protocol and system and drive chassis links (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{pendingState, "Off", cold, []string{"protocol-unproved"}, "The powered-off drive inventory needs Linux confirmation of fixed local drives: protocol not reported as SAS, SATA or NVMe (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "Off", cold, []string{"protocol-unrecognized"}, "Redfish did not confirm fixed drives. Check media type, protocol and system and drive chassis links (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "Off", cold, []string{"removable-true"}, "Redfish did not confirm fixed drives: removable media. Check media type, protocol and system and drive chassis links (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "Off", cold, []string{"network-attached"}, "Redfish did not confirm fixed drives: network-attached drive. Check media type, protocol and system and drive chassis links (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "Off", cold, []string{"chassis-link-conflict"}, "Redfish did not confirm fixed drives: drive chassis link conflicts with the system. Check media type, protocol and system and drive chassis links (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "Off", cold, []string{"chassis-link-ambiguous"}, "Redfish did not confirm fixed drives: drive listed by more than one chassis. Check media type, protocol and system and drive chassis links (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{pendingState, "Off", cold, []string{"chassis-reverse-missing", "media-unproved"}, "The powered-off drive inventory needs Linux confirmation of fixed local drives: no system chassis lists the drive, media type not reported as HDD, SSD or SMR (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{pendingState, "Off", cold, []string{"protocol-nonlocal"}, "The powered-off drive inventory needs Linux confirmation (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "Off", cold, []string{"private detail"}, "Redfish did not confirm fixed drives. Check media type, protocol and system and drive chassis links (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"},
		{"fixed", "Off", driveStatus{}, nil, "Redfish did not confirm fixed drives. Check media type, protocol and system and drive chassis links"},
	} {
		d := &physical{power: c.power, diskIssue: c.issue, driveStatus: c.status, fixedEvidence: c.evidence}
		if got := d.inventoryProblem(); got != c.want {
			t.Errorf("%v:\n got %s\nwant %s", c.evidence, got, c.want)
		}
	}
	for _, c := range []struct {
		issue    string
		evidence []string
		ok       bool
	}{
		{pendingState, []string{"protocol-unproved", "media-unproved", "chassis-link-missing", "chassis-reverse-missing"}, true},
		{pendingState, []string{"removable-true"}, false},
		{pendingState, []string{"chassis-link-conflict"}, false},
		{"fixed", []string{"removable-unrecognized"}, true},
		{"fixed", []string{"protocol-unproved", "protocol-unproved"}, false},
		{"state", []string{"protocol-unproved"}, false},
		{"", []string{"protocol-unproved"}, false},
		{"fixed", []string{"protocol-USB"}, false},
		{"fixed", []string{"protocol-nonlocal"}, true},
		{pendingState, []string{"protocol-nonlocal"}, false},
		{"fixed", []string{"protocol-missing"}, false},
		{"fixed", []string{"media-unrecognized"}, false},
	} {
		if validFixedEvidence(c.issue, c.evidence) != c.ok {
			t.Errorf("%s %v: want %v", c.issue, c.evidence, c.ok)
		}
	}
}

// Proves: MACHINES-58, MACHINES-S29.
func TestLinuxMustShowEveryRedfishDrive(t *testing.T) {
	size := int64(8192)
	root := Drive{Serial: "root", WWN: "0x5000000000000001", Size: size}
	data := Drive{Serial: "data", WWN: "0x5000000000000002", Size: size}
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", SizeBytes: &size}}
	d := &physical{power: "Off", diskIssue: pendingState, diskProof: strings.Repeat("b", 64), driveStatus: driveStatus{"missing", "OK", "missing"},
		fixedEvidence: []string{"protocol-unproved"}, disks: []Drive{root, data}}
	if !d.needsLinux(hw) {
		t.Fatal("missing fixed evidence on a cold drive must request the inventory boot")
	}
	now := time.Now()
	b := inventoryBinding{Request: "request"}
	e := bootEvidence{Version: inventoryVersion, Request: b.Request, Completed: true, Cleaned: true, Started: now.Unix()}
	e.Report.Version, e.Report.Source, e.Report.Binding = "machine-disk-inventory-v1", "linux", b
	local := func(drive Drive) linuxDisk {
		return linuxDisk{Drive: drive, Fixed: true, Whole: true, Writable: true, Transport: "scsi"}
	}
	e.Report.Disks = []linuxDisk{local(root), local(data)}
	if _, err := e.verify(b, hw, d, now); err != nil {
		t.Fatal(err)
	}
	for name, disks := range map[string][]linuxDisk{
		"one drive shown twice": {local(root), local(root)},
		"a listed drive hidden": {local(root)},
		"removable":             {local(root), func() linuxDisk { l := local(data); l.Fixed = false; return l }()},
		"usb":                   {local(root), func() linuxDisk { l := local(data); l.Transport = "usb"; return l }()},
		"other serial":          {local(root), local(Drive{Serial: "other", WWN: data.WWN, Size: size})},
		"other size":            {local(root), local(Drive{Serial: data.Serial, WWN: data.WWN, Size: 2 * size})},
	} {
		e.Report.Disks = disks
		if _, err := e.verify(b, hw, d, now); err == nil {
			t.Error("accepted", name)
		}
	}
}

// Proves: MACHINES-58, MACHINES-S29.
func TestColdUnidentifiedDrives(t *testing.T) {
	size := int64(8192)
	root := Drive{Serial: "root", WWN: "0x5000000000000001", Size: size}
	data := Drive{Serial: "data", WWN: "0x5000000000000002", Size: size}
	other := Drive{Serial: "other", Size: size}
	local := func(drive Drive) linuxDisk {
		return linuxDisk{Drive: drive, Fixed: true, Whole: true, Writable: true, Transport: "scsi"}
	}
	now := time.Now()
	b := inventoryBinding{Request: "request"}
	e := bootEvidence{Version: inventoryVersion, Request: b.Request, Completed: true, Cleaned: true, Started: now.Unix()}
	e.Report.Version, e.Report.Source, e.Report.Binding = "machine-disk-inventory-v1", "linux", b
	cold := func(unidentified int, disks ...Drive) *physical {
		return &physical{power: "Off", diskIssue: pendingState, diskProof: strings.Repeat("b", 64), driveStatus: driveStatus{"missing", "OK", "missing"},
			fixedEvidence: []string{"identity-unproved", "protocol-unproved"}, unidentified: unidentified, disks: disks}
	}
	for _, c := range []struct {
		name   string
		host   *physical
		hw     *api.MachineHardware
		linux  []linuxDisk
		accept bool
	}{
		{"all unidentified", cold(2), &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", SizeBytes: &size}}, []linuxDisk{local(root), local(data)}, true},
		{"all unidentified, one hidden", cold(2), &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", SizeBytes: &size}}, []linuxDisk{local(root)}, false},
		{"all unidentified, one extra", cold(1), &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", SizeBytes: &size}}, []linuxDisk{local(root), local(data)}, false},
		{"mixed, root unidentified", cold(1, data), &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", SizeBytes: &size}}, []linuxDisk{local(root), local(data)}, true},
		{"mixed, root identified", cold(1, root), &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", SizeBytes: &size}}, []linuxDisk{local(root), local(other)}, true},
		{"mixed, identified drive missing", cold(1, data), &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", SizeBytes: &size}}, []linuxDisk{local(root), local(other)}, false},
		{"mixed, identified drive twice", cold(1, data), &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", SizeBytes: &size}}, []linuxDisk{local(data), local(data)}, false},
		{"mixed, identified serial with another size", cold(1, data), &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", SizeBytes: &size}},
			[]linuxDisk{local(data), local(Drive{Serial: "data", WWN: "0x5000000000000003", Size: 2 * size})}, false},
		{"mixed, removable", cold(1, data), &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", SizeBytes: &size}},
			[]linuxDisk{func() linuxDisk { l := local(root); l.Fixed = false; return l }(), local(data)}, false},
		{"overwrite counts unidentified drives", cold(1, data), &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", WWN: root.WWN, SizeBytes: &size, OnInstall: "overwrite"},
			DataDisks: []api.DataDisk{{SerialNumber: "data", SizeBytes: size}}}, []linuxDisk{local(root), local(data)}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !c.host.needsLinux(c.hw) {
				t.Fatal("an unidentified cold drive must request the inventory boot")
			}
			e.Report.Disks = c.linux
			got, err := e.verify(b, c.hw, c.host, now)
			if (err == nil) != c.accept {
				t.Fatalf("accepted=%v: %v", err == nil, err)
			}
			if c.accept && (got.Source != "Linux" || got.Root.Serial != "root" || len(got.Drives) != len(c.linux)) {
				t.Fatal(got)
			}
		})
	}
	overwrite := &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "root", WWN: root.WWN, SizeBytes: &size, OnInstall: "overwrite"}}
	if cold(1, data).needsLinux(overwrite) {
		t.Fatal("boot requested around an undeclared disk")
	}
	warm := cold(1)
	warm.power = "On"
	if warm.needsLinux(overwrite) {
		t.Fatal("booting running host")
	}
	if got, want := cold(1).inventoryProblem(), "The powered-off drive inventory needs Linux confirmation of fixed local drives: drive identity not reported, protocol not reported as SAS, SATA or NVMe (power Off, Drive.Status.State missing, Health OK, HealthRollup missing)"; got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	for _, c := range []struct {
		issue    string
		evidence []string
		count    int
		ok       bool
	}{
		{pendingState, []string{"identity-unproved"}, 1, true},
		{pendingState, []string{"capacity-unproved", "identity-unproved", "media-unproved"}, 3, true},
		{pendingState, []string{"identity-unproved"}, 0, false},
		{pendingState, []string{"protocol-unproved"}, 1, false},
		{pendingState, nil, 1, false},
		{pendingState, []string{"identity-unproved"}, 257, false},
		{pendingState, []string{"identity-unproved"}, -1, false},
		{"fixed", []string{"identity-unproved"}, 1, false},
		{"identity", nil, 1, false},
		{pendingState, nil, 0, true},
	} {
		if (validFixedEvidence(c.issue, c.evidence) && validUnidentified(c.issue, c.evidence, c.count)) != c.ok {
			t.Errorf("%s %v %d: want %v", c.issue, c.evidence, c.count, c.ok)
		}
	}
	warmState := &physical{power: "On", diskIssue: "state", driveStatus: driveStatus{"missing", "OK", "missing"}, fixedEvidence: []string{"identity-unproved"}}
	if got, want := warmState.inventoryProblem(), "Redfish could not verify an available drive. Check the drive state and any pending controller operations. Power the machine off; a powered-off inventory is confirmed by a RAM-only Linux boot (power On, Drive.Status.State missing, Health OK, HealthRollup missing)"; got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	if !validUnidentified("state", warmState.fixedEvidence, 0) || validUnidentified("state", warmState.fixedEvidence, 1) || validFixedEvidence("state", []string{"protocol-unproved"}) {
		t.Fatal("a warm state refusal carries only its power-off hint")
	}
	warmState.fixedEvidence = nil
	if strings.Contains(warmState.inventoryProblem(), "Power the machine off") {
		t.Fatal("hint without unread identity")
	}
	if validFixedEvidence("fixed", []string{"identity-unproved"}) {
		t.Fatal("a warm refusal cannot carry an unidentified drive")
	}
}
