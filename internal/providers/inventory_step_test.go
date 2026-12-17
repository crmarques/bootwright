package providers

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// The plan's inventory step decides at run time: it waits for the image and
// listener, refuses a powered-on Machine, skips a Machine whose disks Redfish
// proves and never boots an installed one.
//
// Proves: MACHINES-33, MACHINES-35, MACHINES-58, SAFETY-26, MACHINES-S30.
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
