package providers

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: MACHINES-46, MACHINES-48, MACHINES-52, MACHINES-S23.
func TestClusterNodeErase(t *testing.T) {
	ctx := t.Context()
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	rt := platformRuntime(t)
	rt.active, rt.store = active, store
	name, cluster := "", ""
	for _, o := range rt.b.Objects {
		if c, ok := o.Spec.(*api.OpenShiftClusterSpec); ok && name == "" && len(c.Nodes) > 0 {
			name, cluster = c.Nodes[0].MachineRef, "OpenShiftCluster/"+o.Metadata.Name
		}
	}
	m := rt.index["Machine/"+name].Spec.(*api.MachineSpec)
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: "0x5000000000000001", SerialNumber: "alpha", SizeBytes: &size, OnRemoval: "metadataClear"}}
	c := &controller{t: t, uuid: "11111111-1111-1111-1111-111111111111", mac: "00:00:5e:00:53:01"}
	h := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://bmc.example.test/redfish/v1/Systems/1", CredentialsRef: "bmc", TLS: &api.BMCTLS{TrustBundleRef: "ca"}}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: c.mac}}}
	read := func(string, string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("test"), "password": []byte("fake")}, map[string][]byte{"ca.crt": []byte("synthetic")}, nil
	}
	s := plan.Step{ID: "Machine/" + name, Object: "Machine/" + name, Action: "destroy", Request: strings.Repeat("a", 64)}
	d := newPhysical(store, active.ID, s.Object, hw, h, c, read)
	d.active = active
	d.identity = func() (controllerIdentity, error) {
		return controllerIdentity{uuid: "44444444-4444-4444-4444-444444444444", addresses: []string{"00:00:5e:00:53:02"}}, nil
	}
	if _, err := d.Observe(ctx, s, engine.Record{}); err == nil || !strings.Contains(err.Error(), "disk erasure proof unavailable") {
		t.Fatal("erased without a worker", err)
	}
	e := &clusterErase{rt: rt, name: name, m: m}
	d.eraser = e
	proof, err := d.inspect(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	r := engine.Record{Identity: proof.Identity(), Creator: "op-1", Outcome: "retiring", RetirementID: "retire-1"}
	if _, err := d.Observe(ctx, s, r); !errors.Is(err, diskUnproved) {
		t.Fatal("released claim reported absent without a receipt", err)
	}
	if err = store.TakeClaim(proof); err != nil {
		t.Fatal(err)
	}
	if _, _, err = e.installedRoot(r); !errors.Is(err, diskUnproved) {
		t.Fatal("root without a boot intent", err)
	}
	op := &engine.Operation{ID: "op-" + strings.Repeat("d", 32), Plan: &plan.Plan{}}
	installed := engine.Record{Identity: strings.Repeat("b", 64), Creator: op.ID, Outcome: "done", Attempt: 1}
	if err = active.Save(&engine.State{Last: op, Records: map[string]engine.Record{cluster: installed}}); err != nil {
		t.Fatal(err)
	}
	root, _ := json.Marshal(inspectedDisk{Serial: "alpha", WWN: "0x5000000000000001", Size: size})
	intent := bootIntent{identity: strings.Repeat("c", 64), imageSHA256: strings.Repeat("e", 64), imageIdentity: "image", machines: map[string]string{s.ID: r.Identity}, roots: map[string][]byte{s.ID: root}}
	if err = saveBootIntent(active, cluster, installAttempt(installed), intent); err != nil {
		t.Fatal(err)
	}
	other := r
	other.Identity = strings.Repeat("f", 64)
	if _, _, err = e.installedRoot(other); !errors.Is(err, diskUnproved) {
		t.Fatal("root of another machine identity", err)
	}
	if got, step, err := e.installedRoot(r); err != nil || got.WWN != "0x5000000000000001" || step != cluster {
		t.Fatal(got, step, err)
	}
	if err = d.Remove(ctx, s, engine.Record{Identity: r.Identity, Creator: r.Creator, Outcome: "done"}); !errors.Is(err, retirementBlocked) {
		t.Fatal("erased outside a retirement", err)
	}
	c.powered = true
	if err = d.Remove(ctx, s, r); err == nil {
		t.Fatal("erased a machine found on")
	}
	if held, err := store.CheckClaim(proof); err != nil || !held {
		t.Fatal("released the claim without a verified erase", err)
	}
	c.powered = false
	if err = active.SaveOutputs(s.ID+"/erase", r.RetirementID, map[string][]byte{"owner": []byte(eraseOwner(r)), "receipt": []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	if err = store.ReleaseClaim(proof); err != nil {
		t.Fatal(err)
	}
	if o, err := d.Observe(ctx, s, r); err != nil || o.State != "absent" || !o.Stopped {
		t.Fatal(o, err)
	}
	c.powered = true
	if _, err := d.Observe(ctx, s, r); err == nil {
		t.Fatal("absent while powered on")
	}
}
