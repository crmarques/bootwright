package providers

import (
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/ansible"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// The plan's inventory step decides at run time: it waits for the image and
// listener, refuses a powered-on Machine, skips a Machine whose disks Redfish
// proves and never boots an installed one.
//
// Proves: MACHINES-33, MACHINES-35, MACHINES-58, SAFETY-26, SAFETY-44, MACHINES-S30.
func TestInventoryStepDecidesAtRunTime(t *testing.T) {
	ctx := t.Context()
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := platformRuntime(t)
	p.active, p.store = active, store
	name := "ceph-dc1-01"
	spec := *p.index["Machine/"+name].Spec.(*api.MachineSpec)
	hw := *spec.Hardware
	size := int64(8192)
	hw.RootDisk = &api.RootDisk{WWN: "0x5000000000000001", SerialNumber: "alpha", SizeBytes: &size, OnInstall: "overwrite"}
	hw.DataDisks = nil
	spec.Hardware = &hw
	c := &controller{t: t, uuid: "11111111-1111-1111-1111-111111111111", mac: "00:00:5e:00:53:01", diskIssue: linuxRequired, evidence: sparseEvidence}
	host := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://bmc-01.example.test/redfish/v1/Systems/1", CredentialsRef: "bmc", TLS: &api.BMCTLS{TrustBundleRef: "ca"}}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: c.mac}}}
	driver, err := p.inventoryStep(name, &spec, host, c)
	if err != nil {
		t.Fatal(err)
	}
	j := driver.(*inventoryStep)
	j.host.read = func(login, bundle string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("test"), "password": []byte("fake")}, map[string][]byte{"ca.crt": []byte("synthetic")}, nil
	}
	j.host.identity = func() (controllerIdentity, error) {
		return controllerIdentity{uuid: "44444444-4444-4444-4444-444444444444", addresses: []string{"00:00:5e:00:53:02"}}, nil
	}
	step := plan.Step{ID: plan.InventoryID(name), Object: "Machine/" + name, Action: "inventory", Needs: []string{"ArtifactServer/artifact-server"}, Request: strings.Repeat("a", 64)}
	preview := func() engine.Decision {
		t.Helper()
		run := engine.Execution{Operation: &engine.Operation{ID: "test", Plan: &plan.Plan{Steps: []plan.Step{step}}}, State: &engine.State{}, Drivers: map[string]engine.Driver{step.ID: j}}
		return run.Preview(ctx, true)[0]
	}

	if d := preview(); d.Decision != "prepare" || c.reads != 1 {
		t.Fatal("a powered-off sparse Machine must wait for the planned image and listener", d, c.reads)
	}

	c.powered = true
	d := preview()
	if d.Decision != "blocked" || d.Reason != "safety.machine-on" ||
		!strings.HasPrefix(d.Note, "Machine/ceph-dc1-01 is powered on. Power it off with bootwright machine power stop --context example --name ceph-dc1-01") ||
		!strings.Contains(d.Note, "Redfish did not prove the drive inventory") {
		t.Fatalf("a powered-on Machine must block with the power-off hint first: %+v", d)
	}

	c.powered, c.diskIssue, c.evidence = false, "", nil
	if d := preview(); d.Decision != "record" || d.Note != "Redfish proved the disks; no inventory boot" {
		t.Fatal("a Machine whose disks Redfish proves must skip the boot", d)
	}
	if got, err := j.Result(); err != nil || got.Source != "Redfish" {
		t.Fatal(got, err)
	}

	c.diskIssue, c.evidence = linuxRequired, sparseEvidence
	reads := c.reads
	if err := active.Save(&engine.State{Last: &engine.Operation{ID: "op-" + strings.Repeat("1", 32), Plan: &plan.Plan{}}, Records: map[string]engine.Record{"Machine/" + name: {Action: "provision", Creator: "op-" + strings.Repeat("1", 32), Attempt: 1, Outcome: "unknown", Identity: "claim"}}}); err != nil {
		t.Fatal(err)
	}
	if d := preview(); d.Decision != "record" || c.reads != reads || d.Note != "the Machine is installed; no inventory boot" {
		t.Fatal("an installed Machine must never boot the inventory", d)
	}
}

// A boot whose play stops reaches the operator through the step executor with
// the collection's phase text first and the command of that phase as next,
// and the step is recorded failed so that a retry resumes it.
//
// Proves: MACHINES-58, OUTPUT-33, PLAN-73.
func TestAStoppedInventoryBootReachesTheOperator(t *testing.T) {
	ctx := t.Context()
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: volumeWWN, SerialNumber: volumeSerial, SizeBytes: &size, OnInstall: "overwrite"}}
	message := "disk discovery stopped during private HTTPS media delivery (phase media-delivery): the artifact listener returned HTTP 403"
	adapter := &inventoryAdapter{controller: &controller{t: t, uuid: "11111111-1111-1111-1111-111111111111", mac: "00:00:5e:00:53:01", diskIssue: linuxRequired},
		fail: &runner.PlayError{Ending: protocol.FailedExit, Exit: "exit status 2", Stop: &protocol.Stop{Task: "Stop at an unproved disk discovery operation", Role: "bootwright.core.managedos_disk_discovery", Host: "localhost", Kind: "failed", Message: message}}}
	host := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://bmc-01.example.test/redfish/v1/Systems/1", CredentialsRef: "bmc", TLS: &api.BMCTLS{TrustBundleRef: "ca"}}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: adapter.mac}}}
	s := plan.Step{ID: plan.InventoryID("node"), Object: "Machine/node", Action: "inventory", Request: strings.Repeat("a", 64)}
	op := &engine.Operation{ID: "op-" + strings.Repeat("a", 32), Commit: "head", Plan: &plan.Plan{Steps: []plan.Step{s}}}
	rt := &runtime{active: active, store: store, op: op, steps: map[string]plan.Step{s.ID: s}}
	driver, err := rt.inventoryStep("node", &api.MachineSpec{Hardware: hw}, host, adapter)
	if err != nil {
		t.Fatal(err)
	}
	saved := &engine.State{Records: map[string]engine.Record{}, Last: op}
	j := driver.(*inventoryStep)
	j.host.read = func(login, bundle string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("test"), "password": []byte("fake"), "tls.crt": []byte("synthetic")}, map[string][]byte{"ca.crt": []byte("synthetic")}, nil
	}
	j.host.identity = func() (controllerIdentity, error) {
		return controllerIdentity{uuid: "44444444-4444-4444-4444-444444444444", addresses: []string{"00:00:5e:00:53:02"}}, nil
	}
	j.prepare = func(name string, _ *api.MachineSpec, control *Control, d *physical, _ *engine.State) (Inventory, *InventoryBoot, error) {
		b := inventoryBinding{Owner: active.ID, Context: active.Name, Machine: name, Claim: d.proof.Identity(), Commit: "head", UUID: d.proof.UUID, SystemSerial: d.proof.Serial,
			MACs: d.proof.Addresses, Operation: "op-" + strings.Repeat("b", 32), Request: s.Request, Tool: ansible.Digest(), Server: api.ServerReference{ServerRef: "artifact-server"}}
		return Inventory{Machine: name, Source: "Linux boot required"}, &InventoryBoot{active: active, control: control, host: d, spec: hw, cert: "tls", binding: b, path: "synthetic", next: rt.continueNext(saved)}, nil
	}
	run := engine.Execution{State: saved, Operation: op, Drivers: map[string]engine.Driver{s.ID: j}, Save: func(*engine.State) error { return nil }}
	decisions := run.Preview(ctx, true)
	if decisions[0].Decision != "create" {
		t.Fatal(decisions)
	}
	err = run.Execute(ctx, decisions)
	var stalled *engine.CheckProgress
	if !errors.As(err, &stalled) || adapter.calls != 1 ||
		!strings.Contains(stalled.Cause, message) || stalled.Next != "bootwright operation resume --context example --id "+op.ID {
		t.Fatalf("the phase text and its next must reach the operator: %#v %v", stalled, err)
	}
	if r := saved.Records[s.ID]; r.Outcome != "failed" || r.StopRequired {
		t.Fatal("a stopped play that left the Machine off must record a failed attempt", r)
	}
	if got, err := j.Result(); err == nil || !strings.Contains(err.Error(), "RAM inventory stopped: "+message) {
		t.Fatal("machine discover must see the stop", got, err)
	}
}
