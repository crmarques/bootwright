package providers

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type controller struct {
	t               *testing.T
	uuid, mac, path string
	powered         bool
	diskIssue       string
	evidence        []string
	reads           int
}

func (f *controller) Local(_ context.Context, bk runner.Book, vars any) ([]byte, error) {
	book := bk.Path
	f.t.Helper()
	v := vars.(map[string]any)
	const prefix = "bootwright_substrate_physical_"
	paths := v[prefix+"material"].(map[string]string)
	f.path = paths["controllerPassword"]
	data, err := os.ReadFile(f.path)
	if err != nil || string(data) != "fake" || paths["controllerCA"] == "" || book != "substrate/baremetal_machine_observe.yml" {
		f.t.Fatal("private handoff")
	}
	f.reads++
	var drives []Drive
	if v[prefix+"request"].(map[string]any)["readDisks"] == true && f.diskIssue == "" {
		drives = []Drive{{Serial: "alpha", WWN: "0x5000000000000001", Size: 8192}, {Serial: "bravo", WWN: "0x5000000000000002", Size: 8192}}
	}
	power := "Off"
	if f.powered {
		power = "On"
	}
	return json.Marshal(map[string]any{"evidence": map[string]any{"drives": drives, "diskIssue": f.diskIssue, "driveEvidence": f.evidence, "request": v[prefix+"digest"], "absent": false, "postcondition": true, "uuid": f.uuid, "serial": "synthetic", "addresses": []string{f.mac}, "power": power}})
}

func TestPhysicalProof(t *testing.T) {
	ctx := t.Context()
	c := &controller{t: t, uuid: "11111111-1111-1111-1111-111111111111", mac: "00:00:5e:00:53:01"}
	h := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://example.test/redfish/v1/Systems/1"}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: c.mac}}}
	h.BMC.CredentialsRef = "bmc"
	h.BMC.TLS = &api.BMCTLS{TrustBundleRef: "ca"}
	read := func(login, bundle string) (map[string][]byte, map[string][]byte, error) {
		if login != "bmc" || bundle != "ca" {
			t.Fatal("incorrect references")
		}
		return map[string][]byte{"username": []byte("test"), "password": []byte("fake")}, map[string][]byte{"ca.crt": []byte("synthetic")}, nil
	}
	s := plan.Step{ID: "Machine/node", Object: "Machine/node", Request: strings.Repeat("a", 64)}
	store := workspace.Store{Root: t.TempDir()}
	makeRun := func() engine.Execution {
		d := newPhysical(store, "test", s.Object, &api.MachineHardware{}, h, c, read)
		d.identity = func() (controllerIdentity, error) {
			return controllerIdentity{uuid: "44444444-4444-4444-4444-444444444444", addresses: []string{"00:00:5e:00:53:02"}}, nil
		}
		return engine.Execution{Operation: &engine.Operation{ID: "test", Plan: &plan.Plan{Steps: []plan.Step{s}}}, State: &engine.State{}, Drivers: map[string]engine.Driver{s.ID: d}, Save: func(*engine.State) error { return nil }}
	}
	h.UUID = "33333333-3333-3333-3333-333333333333"
	mismatch := makeRun()
	if d := mismatch.Preview(ctx, true)[0]; d.Decision == "create" {
		t.Fatal("ignored inventory UUID", d)
	}
	h.UUID, h.SerialNumber = "", "different"
	mismatch = makeRun()
	if d := mismatch.Preview(ctx, true)[0]; d.Decision == "create" {
		t.Fatal("ignored inventory serial", d)
	}
	h.SerialNumber = ""
	run := makeRun()
	// Proves: SAFETY-S15, SAFETY-26
	c.powered = true
	run.Drivers[s.ID] = osInstall{hardware: run.Drivers[s.ID].(*physical)}
	if d := run.Preview(ctx, true)[0]; d.Decision != "blocked" || d.Reason != "safety.machine-on" {
		t.Fatal("lost the verified power state", d)
	}
	c.powered = false
	run = makeRun()
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{Discover: &api.DiskDiscovery{}}}
	// Proves: MACHINES-58, MACHINES-65.
	target := &Control{driver: run.Drivers[s.ID], step: s, name: "node", bare: run.Drivers[s.ID].(*physical)}
	c.diskIssue, c.evidence = linuxRequired, []string{"protocol-unproved"}
	before := c.reads
	if _, err := target.discover(ctx, hw); err == nil || !strings.Contains(err.Error(), "Redfish did not prove the drive inventory") || !strings.Contains(err.Error(), "inspection") || c.reads != before+1 {
		t.Fatal(err, c.reads)
	}
	c.powered = true
	if _, err := target.discover(ctx, hw); err == nil || !strings.Contains(err.Error(), "powered off") {
		t.Fatal(err)
	}
	c.powered = false
	c.diskIssue, c.evidence = "fixed", []string{"removable-true"}
	if _, err := target.discover(ctx, hw); err == nil || !strings.Contains(err.Error(), "removable media") || !strings.Contains(err.Error(), "cannot override") {
		t.Fatal(err)
	}
	c.diskIssue, c.evidence = "", nil
	if _, err := target.discover(ctx, hw); err == nil {
		t.Fatal("ambiguous inventory")
	}
	hw.RootDisk.Discover.Match = &api.DiskMatch{Model: "absent"}
	if _, err := target.discover(ctx, hw); err == nil {
		t.Fatal("empty selection")
	}
	hw.RootDisk = &api.RootDisk{SerialNumber: "alpha"}
	if inventory, err := target.discover(ctx, hw); err != nil || inventory.Root.Serial != "alpha" || inventory.Claim == "" || !inventory.RequiresBlankInspection {
		t.Fatal(inventory, err)
	}
	// Proves: MACHINES-65.
	size := int64(8192)
	hw.RootDisk = &api.RootDisk{WWN: "0x5000000000000001", SizeBytes: &size, OnInstall: "overwrite"}
	if inventory, err := target.discover(ctx, hw); err != nil || inventory.RequiresBlankInspection {
		t.Fatal(inventory, err)
	}
	// Proves: MACHINES-65.
	// Both installation paths must retain the disk reason.
	for _, issue := range []string{"fixed", "available", "drive-health", "volume-health", linuxRequired} {
		c.diskIssue, c.evidence = issue, nil
		if issue == linuxRequired {
			c.evidence = []string{"protocol-unproved"}
		}
		for _, os := range []bool{false, true} {
			blocked := makeRun()
			h := blocked.Drivers[s.ID].(*physical)
			h.requestRootInventory(hw)
			if os {
				blocked.Drivers[s.ID] = osInstall{hardware: h}
			}
			d := blocked.Preview(ctx, true)[0]
			if d.Decision != "blocked" || !strings.Contains(d.Note, inventoryProblem(issue)) || strings.Contains(d.Note, "untrusted") || h.proof.UUID != "" {
				t.Fatal(issue, d)
			}
			if _, err := h.installReview("node", "install", hw); !strings.Contains(inspectionNote(err), s.Object) {
				t.Fatal("missing dependency", err)
			}
		}
	}
	c.diskIssue, c.evidence = "untrusted payload", nil
	// An incomplete inventory must still fail the installer observation.
	live := *run.Drivers[s.ID].(*physical)
	live.readDisks = true
	if _, err := live.Observe(ctx, s, engine.Record{}); err == nil {
		t.Fatal("accepted incomplete inventory for installation")
	}
	if _, err := target.discover(ctx, hw); err == nil || strings.Contains(err.Error(), "untrusted") {
		t.Fatal(err)
	}
	c.diskIssue = ""
	physicalHost := run.Drivers[s.ID].(*physical)
	physicalHost.requestRootInventory(hw)
	if _, err := physicalHost.Observe(ctx, s, engine.Record{}); err != nil {
		t.Fatal(err)
	}
	m := &api.MachineSpec{Hardware: hw}
	installer := osInstall{hardware: physicalHost, m: m, name: "node"}
	effects, err := installer.diskEffects(diskReview{}, engine.Decision{Step: s.ID})
	if err != nil || len(effects) != 1 || effects[0]["serialNumber"] != "alpha" || effects[0]["action"] != "overwrite-root" {
		t.Fatal(effects, err)
	}
	prior := diskReview{records: map[string]engine.Record{s.ID: {Attempt: 1}}}
	if _, err = installer.diskEffects(prior, engine.Decision{Step: s.ID}); err == nil {
		t.Fatal("repeated an interrupted overwrite")
	}
	cluster := clusterInstall{
		runtime: &runtime{index: map[string]api.Object{s.ID: {Spec: m}}},
		spec:    &api.OpenShiftClusterSpec{Nodes: []api.OpenShiftNode{{MachineRef: "node"}}},
	}
	effects, err = cluster.diskEffects(diskReview{drivers: run.Drivers}, engine.Decision{Step: "OpenShiftCluster/demo"})
	if err != nil || len(effects) != 1 || effects[0]["action"] != "overwrite-root" || effects[0]["object"] != s.ID {
		t.Fatal(effects, err)
	}
	physicalHost.linuxUndeclared = 1
	if _, err = cluster.diskEffects(diskReview{drivers: run.Drivers}, engine.Decision{Step: "OpenShiftCluster/demo"}); err == nil || !strings.Contains(err.Error(), "machines.disk-ambiguous: Machine/node — Linux shows a local disk that is not declared") {
		t.Fatal("an OpenShift overwrite ignored an undeclared Linux disk", err)
	}
	if _, err = (workerJoin{host: physicalHost, node: installNode{spec: api.OpenShiftNode{MachineRef: "node"}, machine: m}}).diskEffects(diskReview{}, engine.Decision{Step: "OpenShiftCluster/demo/join"}); err == nil || !strings.Contains(err.Error(), "machines.disk-ambiguous") {
		t.Fatal("an OpenShift join ignored an undeclared Linux disk", err)
	}
	if _, err = installer.diskEffects(diskReview{}, engine.Decision{Step: s.ID}); err != nil {
		t.Fatal("RHEL must ignore undeclared Linux disks", err)
	}
	physicalHost.linuxUndeclared = 0
	preview := run.Preview(ctx, true)
	if preview[0].Decision != "create" {
		t.Fatal(preview)
	}
	if _, err := os.Stat(c.path); !os.IsNotExist(err) {
		t.Fatal("credential retained")
	}
	c.uuid = "22222222-2222-2222-2222-222222222222"
	if err := run.Execute(ctx, preview); err == nil {
		t.Fatal("swapped after preview")
	}
	run = makeRun()
	if err := run.Execute(ctx, run.Preview(ctx, true)); err != nil {
		t.Fatal(err)
	}
	if d := run.Preview(ctx, true)[0]; d.Decision != "unchanged" {
		t.Fatal(d)
	}
	driver := run.Drivers[s.ID].(*physical)
	get := driver.identity
	for _, identity := range []controllerIdentity{
		{uuid: strings.ToUpper(c.uuid)},
		{addresses: []string{strings.ToUpper(c.mac)}},
	} {
		driver.identity = func() (controllerIdentity, error) { return identity, nil }
		if d := run.Preview(ctx, true)[0]; d.Reason != "safety.controller-target" {
			t.Fatal(d)
		}
	}
	driver.identity = get
	rec := run.State.Records[s.ID]
	if err := driver.Remove(ctx, s, rec); err != nil {
		t.Fatal(err)
	}
	if o, err := driver.Observe(ctx, s, rec); o.State != "absent" || err != nil {
		t.Fatal(o, err)
	}
	claims, err := VerifySurvivors(&run)
	if err != nil {
		t.Fatal(err)
	}
	decisions := run.Preview(ctx, true)
	if decisions[0].Decision != "unchanged" || len(claims.machines) != 1 {
		t.Fatal(decisions)
	}
	if present, err := store.CheckClaim(driver.proof); err != nil || present {
		t.Fatal("preview took the claim", err)
	}
	if err = claims.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if present, err := store.CheckClaim(driver.proof); err != nil || !present {
		t.Fatal("missing reverified claim", err)
	}
	rec.Receipts = []engine.Receipt{{Kind: "disk", UID: "changed"}}
	run.State.Records[s.ID] = rec
	if run.Preview(ctx, true)[0].Decision != "blocked" {
		t.Fatal("lost receipt accepted")
	}
	rec.Receipts = nil
	run.State.Records[s.ID] = rec
	c.mac = "00:00:5e:00:53:02"
	if d := run.Preview(ctx, true)[0]; d.Reason != "safety.identity-mismatch" {
		t.Fatal(d)
	}
}
