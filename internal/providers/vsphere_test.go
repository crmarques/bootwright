package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type centerFixture struct {
	center, disk string
	exists       bool
	creates      int
	calls        int
	applies      int
	destroys     int
	offline      bool
	lost         bool
	foreign      bool
	drift        bool
	running      bool
	unready      string
	fired        map[string]int
}

func (f *centerFixture) fire(fault string) {
	if f.fired == nil {
		f.fired = map[string]int{}
	}
	f.fired[fault]++
}

func (f *centerFixture) Local(ctx context.Context, bk runner.Book, vars any) ([]byte, error) {
	book := bk.Path
	return f.invoke(book, vars, nil)
}
func (f *centerFixture) Prepared(ctx context.Context, bk runner.Book, vars any, save func([]byte) error) ([]byte, error) {
	book := bk.Path
	return f.invoke(book, vars, save)
}
func (f *centerFixture) invoke(book string, vars any, save func([]byte) error) ([]byte, error) {
	v := vars.(object)
	const prefix = "bootwright_substrate_vsphere_"
	if _, err := os.Stat(v[prefix+"material"].(map[string]string)["controllerPassword"]); err != nil {
		return nil, err
	}
	f.calls++
	e := object{"answered": true, "postcondition": true, "vcenterUUID": f.center, "request": v[prefix+"digest"]}
	switch f.unready {
	case "":
	case "postcondition":
		e["postcondition"] = false
	case "vcenter":
		e["vcenterUUID"] = ""
	case "inFlight", "retiring":
		e[f.unready] = true
	}
	if f.unready != "" {
		f.fire(f.unready)
	}
	if f.offline {
		f.fire("offline")
		e["answered"] = false
	}
	if f.foreign {
		f.fire("foreign")
		e["foreign"] = true
	}
	if !strings.Contains(book, "host") {
		req := v[prefix+"request"].(object)
		values := v[prefix+"values"].(map[string]string)
		owner := req["owner"].(string) + ":" + values["operation"]
		source := "create"
		if req["template"] != nil {
			source = "vm-72"
			e["sourcePin"] = source + "/" + digest("template")
		}
		refused := f.offline || f.foreign
		if strings.HasSuffix(book, "apply.yml") {
			f.applies++
		}
		if save != nil && !refused {
			var pin object
			if json.Unmarshal([]byte(values["pinned"]), &pin) != nil || pin["vcenterUUID"] != f.center {
				return nil, hostNotReady
			}
			raw, _ := json.Marshal(object{"owner": owner, "block": values["block"], "name": req["name"], "vcenterUUID": f.center, "source": source, "folder": "group-v1", "datacenter": "datacenter-1", "eventSince": object{"time": "2026-01-01T00:00:00Z", "key": 1}})
			if err := save(raw); err != nil {
				return nil, err
			}
			f.creates++
			f.exists = true
			if f.lost {
				f.fire("lost")
				return nil, errors.New("reply lost")
			}
		}
		if strings.HasSuffix(book, "destroy.yml") && !refused && !f.drift && !f.running {
			f.exists = false
			f.destroys++
		}
		e["stagingDatastoreRef"] = "ds-1"
		e["absent"], e["owned"] = !f.exists, f.exists
		if f.exists {
			e["owner"], e["vmHome"], e["power"] = owner, "[ds] test/test.vmx", map[bool]string{false: "poweredOff", true: "poweredOn"}[f.running]
			if f.drift {
				f.fire("drift")
				e["owner"] = "foreign-owner"
			}
			e["moRef"], e["instanceUUID"], e["biosUUID"] = "vm-1", "vm-id", "abcd1234-1234-1234-1234-012345678910"
			e["disks"] = []object{{"name": "root", "uuid": f.disk, "backing": "[ds] test/root.vmdk", "key": 1, "datastore": "ds-1"}}
		}
	}
	return json.Marshal(object{"evidence": e})
}

func TestBlankVSphere(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &centerFixture{center: "vc-1", disk: "disk-1"}
	rt := &runtime{active: c, op: &engine.Operation{ID: "op-" + strings.Repeat("a", 32)}, index: map[string]api.Object{"Network/lan": {Spec: &api.NetworkSpec{}}}, read: func(string, string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("user"), "password": []byte("test")}, nil, nil
	}}
	spec := &api.VSphereProvider{
		VCenters:           []api.VCenter{{Name: "primary", Server: "vc.example.test", CredentialsRef: "access"}},
		Placements:         []api.VSpherePlacement{{Name: "place", VCenterRef: "primary", Datacenter: "/dc", ComputeCluster: "/dc/host/cluster", Datastore: "/dc/datastore/data", Folder: "/dc/vm/test"}},
		NetworkAttachments: []api.VSphereAttachment{{NetworkAttachment: api.NetworkAttachment{Name: "lan", UntaggedNetworkRef: "lan"}, Portgroup: "/dc/network/lan"}},
		MachineProfiles:    []api.MachineProfile{{Name: "small", PlacementRef: "place", CPU: 2, MemoryMiB: 4096, DiskGiB: 40}},
	}
	provider := &sphereHost{runtime: rt, run: f, spec: spec, name: "host"}
	d, err := provider.machine("guest", &api.MachineHardware{ProfileRef: "small", NICs: []api.MachineNIC{{Name: "eth0", AttachmentRef: "lan"}}})
	if err != nil {
		t.Fatal(err)
	}
	isolated, err := provider.machine("standalone", &api.MachineHardware{ProfileRef: "small"})
	if err != nil || len(isolated.request["interfaces"].([]object)) != 0 {
		t.Fatal("blank VM requires no portgroup", err)
	}
	const assigned = "00:50:56:0a:00:01"
	hardware := &api.MachineHardware{ProviderRef: "host", ProfileRef: "small", NICs: []api.MachineNIC{{Name: "eth0", MACAddress: assigned}}}
	fixed, err := provider.machine("fixed", hardware)
	if err != nil || fixed.request["interfaces"].([]object)[0]["macAddress"] != assigned {
		t.Fatal("explicit address did not reach vCenter", err)
	}
	rt.index["Machine/fixed"] = api.Object{Spec: &api.MachineSpec{Hardware: hardware, Network: &api.MachineNetwork{Addresses: []api.MachineAddress{{Name: "management", Interface: "eth0", Address: "192.0.2.12"}}}}}
	rt.index["MachineProvider/host"] = api.Object{Spec: &api.MachineProviderSpec{VSphere: spec}}
	rt.b = &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}}
	rt.b.Objects = []api.Object{{Spec: &api.NetworkSpec{IPv4: &api.Subnet{CIDR: "192.0.2.0/24"}}}}
	net, err := rt.network("fixed")
	if err != nil || len(net.Interfaces) != 1 || net.Interfaces[0]["macAddress"] != assigned {
		t.Fatal("explicit address did not reach installer", err)
	}
	generated := api.Object{Spec: &api.MachineSpec{Hardware: &api.MachineHardware{ProviderRef: "host", NICs: []api.MachineNIC{{Name: "eth0"}}}}}
	generated.Metadata.Name = "guest"
	rt.index["Machine/guest"] = generated
	if err := rt.uniqueMACs(); err != nil {
		t.Fatal(err)
	}
	hardware.NICs[0].MACAddress = d.request["interfaces"].([]object)[0]["macAddress"].(string)
	if err := rt.uniqueMACs(); err == nil {
		t.Fatal("accepted conflict with generated address")
	}
	hardware.NICs[0].MACAddress = assigned
	host, err := provider.Observe(ctx, plan.Step{}, engine.Record{})
	if err != nil || !host.Verified {
		t.Fatal(err)
	}
	rt.op.SecretVersions = map[string]string{"access": "rotated"}
	if changed, err := provider.Observe(ctx, plan.Step{}, engine.Record{Receipts: host.Receipts}); err == nil && changed.Verified {
		t.Fatal("new credentials inherited old rights")
	}
	rt.op.SecretVersions = nil
	s := plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "provision", Request: "request"}
	o, err := d.Observe(ctx, s, engine.Record{})
	if err != nil || o.State != "absent" || o.Pin == "" {
		t.Fatal(o, err)
	}
	r := engine.Record{Creator: rt.op.ID, Attempt: 1, Registered: time.Now(), Request: s.Request, ApprovedPin: o.Pin, Outcome: "unknown"}
	if err = d.Act(ctx, s, r); err != nil {
		t.Fatal(err)
	}
	o, err = d.Observe(ctx, s, r)
	if err != nil || !o.Verified || len(o.Receipts) < 2 {
		t.Fatal(o, err)
	}
	r.Receipts, r.Identity, r.Outcome = o.Receipts, o.Identity, "done"
	o, err = d.Observe(ctx, s, r)
	if err != nil || !o.Verified || f.creates != 1 {
		t.Fatal("replay", o, err)
	}
	j := installJob{media: object{"deliveryKind": "push"}, installParts: map[string][]byte{}, installValues: map[string]string{}}
	node := installNode{spec: api.OpenShiftNode{MachineRef: "guest"}, net: nodeNetwork{Interfaces: []map[string]string{{"name": "eth0", "macAddress": sphereMAC(c.ID, "guest", api.MachineNIC{Name: "eth0"})}}}}
	ci := clusterInstall{runtime: rt}
	target, err := ci.node(ctx, &j, node, 0, d, r, true)
	if err != nil || textField(target, "substrate") != "vsphere" || string(j.installParts["controllerPasswordNode0"]) != "test" {
		t.Fatal(target, err)
	}
	decoded, err := base64.StdEncoding.DecodeString(j.installValues["serialNode0"])
	var native object
	if err != nil || json.Unmarshal(decoded, &native) != nil || native["instanceUUID"] != "vm-id" || native["biosUUID"] != "abcd1234-1234-1234-1234-012345678910" || native["moRef"] != "vm-1" || native["vcenterUUID"] != "vc-1" || native["stagingDatastoreRef"] != "ds-1" || textField(native, "disks[0].uuid") != "disk-1" {
		t.Fatal("incomplete vSphere port", native)
	}
	if serialized, _ := json.Marshal(target); strings.Contains(string(serialized), `"test"`) {
		t.Fatal("password in public request")
	}
	damaged := r
	damaged.Receipts = nil
	if _, err = ci.node(ctx, &j, node, 0, d, damaged, true); err == nil {
		t.Fatal("unproved VM accepted for installation")
	}
	f.disk = "replacement"
	if o, err = d.Observe(ctx, s, r); err == nil && o.Verified {
		t.Fatal("accepted replacement")
	}
	f.disk = "disk-1"
	f.center = "different"
	if o, err = d.Observe(ctx, s, r); err == nil && o.Verified {
		t.Fatal("accepted new vCenter")
	}
	f.center = "vc-1"
	if err = d.Remove(ctx, s, r); err != nil || f.exists {
		t.Fatal("removal", err)
	}
	d.request["template"] = "/templates/test"
	s.ID += "/allocate"
	s.Action = "allocate"
	d.request["identity"].(object)["block"] = s.ID
	absent, err := d.Observe(ctx, s, engine.Record{})
	if err != nil || absent.Pin != "vc-1/vm-72/"+digest("template") {
		t.Fatal("template absent proof", err)
	}
	create := engine.Record{ApprovedPin: absent.Pin, Creator: "new", Attempt: 1, Registered: time.Now()}
	if err = d.Act(ctx, s, create); err != nil || f.creates != 2 {
		t.Fatal("clone intent", err)
	}
}

type sphereRig struct {
	f        *centerFixture
	rt       *runtime
	store    workspace.Context
	state    engine.State
	host     *sphereHost
	vm       *sphereVM
	hostStep plan.Step
	s        plan.Step
}

func newSphereRig(t *testing.T) *sphereRig {
	t.Helper()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(t.Context(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &centerFixture{center: "vc-1", disk: "disk-1"}
	rt := &runtime{active: c, op: &engine.Operation{ID: "op-" + strings.Repeat("a", 32), Plan: &plan.Plan{}}, index: map[string]api.Object{"Network/lan": {Spec: &api.NetworkSpec{}}}, read: func(string, string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("user"), "password": []byte("test")}, nil, nil
	}}
	spec := &api.VSphereProvider{
		VCenters:        []api.VCenter{{Name: "primary", Server: "vc.example.test", CredentialsRef: "access"}},
		Placements:      []api.VSpherePlacement{{Name: "place", VCenterRef: "primary", Datacenter: "/dc", ComputeCluster: "/dc/host/cluster", Datastore: "/dc/datastore/data", Folder: "/dc/vm/test"}},
		MachineProfiles: []api.MachineProfile{{Name: "small", PlacementRef: "place", CPU: 2, MemoryMiB: 4096, DiskGiB: 40}},
	}
	host := &sphereHost{runtime: rt, run: f, spec: spec, name: "host"}
	vm, err := host.machine("guest", &api.MachineHardware{ProfileRef: "small"})
	if err != nil {
		t.Fatal(err)
	}
	return &sphereRig{f: f, rt: rt, store: c, host: host, vm: vm, hostStep: plan.Step{ID: "MachineProvider/host", Object: "MachineProvider/host"},
		s: plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "provision", Request: "request"}}
}

func (r *sphereRig) execution() engine.Execution {
	return engine.Execution{Drivers: map[string]engine.Driver{r.s.ID: r.vm}, State: &engine.State{}, Operation: &engine.Operation{ID: r.rt.op.ID, Started: time.Now(), Plan: &plan.Plan{Steps: []plan.Step{r.s}}}, Save: func(*engine.State) error { return nil }}
}

func (r *sphereRig) recordHost(t *testing.T, outcome string) {
	t.Helper()
	o, err := r.host.Observe(t.Context(), r.hostStep, engine.Record{})
	if err != nil || !o.Verified {
		t.Fatal(o, err)
	}
	host := engine.Record{Outcome: outcome, Receipts: o.Receipts, Identity: o.Identity}
	r.state.Last, r.state.Records = r.rt.op, map[string]engine.Record{r.hostStep.ID: host}
	if err = r.store.Save(&r.state); err != nil {
		t.Fatal(err)
	}
}

func (r *sphereRig) install(t *testing.T) engine.Record {
	t.Helper()
	ctx := t.Context()
	o, err := r.vm.Observe(ctx, r.s, engine.Record{})
	if err != nil || o.State != "absent" {
		t.Fatal(o, err)
	}
	rec := engine.Record{Creator: r.rt.op.ID, Attempt: 1, Registered: time.Now(), Request: r.s.Request, ApprovedPin: o.Pin, Outcome: "unknown", Object: r.s.Object}
	if err = r.vm.Act(ctx, r.s, rec); err != nil {
		t.Fatal(err)
	}
	if o, err = r.vm.Observe(ctx, r.s, rec); err != nil || !o.Verified {
		t.Fatal(o, err)
	}
	rec.Receipts, rec.Identity, rec.Outcome = o.Receipts, o.Identity, "done"
	return rec
}

// Proves: SAFETY-3, SAFETY-8, PLAN-20
func TestSphereUnansweredHost(t *testing.T) {
	rig := newSphereRig(t)
	f, ctx := rig.f, t.Context()
	good, err := rig.host.Observe(ctx, rig.hostStep, engine.Record{})
	if err != nil || !good.Verified {
		t.Fatal(good, err)
	}
	recorded := engine.Record{Receipts: good.Receipts, Identity: good.Identity}
	f.offline = true
	if o, err := rig.host.Observe(ctx, rig.hostStep, recorded); !errors.Is(err, hostNotReady) || o.State != "" || o.Verified || f.fired["offline"] != 1 {
		t.Fatal("unanswered vCenter", o, err, f.fired)
	}
	f.offline = false
	for _, fault := range []string{"postcondition", "vcenter", "inFlight", "retiring"} {
		f.unready = fault
		if o, err := rig.host.Observe(ctx, rig.hostStep, recorded); !errors.Is(err, hostNotReady) || o.Verified || f.fired[fault] != 1 {
			t.Fatal(fault, o, err, f.fired)
		}
	}
	f.unready = ""
	calls := f.calls
	if err = rig.host.Act(ctx, rig.hostStep, engine.Record{}); !errors.Is(err, hostNotReady) || f.calls != calls {
		t.Fatal("the host acted", err)
	}

	rig.recordHost(t, "unknown")
	calls = f.calls
	act := engine.Record{Creator: rig.rt.op.ID, Attempt: 1, ApprovedPin: "vc-1"}
	if _, err = rig.vm.Observe(ctx, rig.s, engine.Record{}); !errors.Is(err, hostNotReady) {
		t.Fatal("observed through an unfinished host", err)
	}
	if err = rig.vm.Act(ctx, rig.s, act); !errors.Is(err, hostNotReady) || f.calls != calls || f.creates != 0 {
		t.Fatal("acted through an unfinished host", err)
	}

	rig.recordHost(t, "done")
	f.offline = true
	if o, err := rig.vm.Observe(ctx, rig.s, engine.Record{}); !errors.Is(err, hostNotReady) || o.State != "" {
		t.Fatal("unanswered vCenter proved absence", o, err)
	}
	if err = rig.vm.Act(ctx, rig.s, act); !errors.Is(err, hostNotReady) || f.applies != 1 || f.creates != 0 || f.fired["offline"] != 3 {
		t.Fatal("acted on an unanswered vCenter", err, f.fired)
	}
}

// Proves: SAFETY-3, SAFETY-8, PLAN-20
func TestSphereUnansweredMachine(t *testing.T) {
	rig := newSphereRig(t)
	f, ctx := rig.f, t.Context()
	run := rig.execution()
	preview := run.Preview(ctx, true)
	if preview[0].Decision != "create" {
		t.Fatal(preview)
	}
	f.offline = true
	if o, err := rig.vm.Observe(ctx, rig.s, engine.Record{}); !errors.Is(err, hostNotReady) || o.State != "" || f.fired["offline"] != 1 {
		t.Fatal("unanswered vCenter proved absence", o, err, f.fired)
	}
	if d := run.Preview(ctx, true)[0]; d.Decision != "blocked" {
		t.Fatal(d)
	}
	if err := run.Execute(ctx, preview); err == nil || f.applies != 0 || run.State.Records[rig.s.ID].Outcome != "" {
		t.Fatal("approved create ran after the vCenter went silent", err)
	}
	f.offline = false
	for _, fault := range []string{"postcondition", "vcenter", "inFlight", "retiring"} {
		f.unready = fault
		if o, err := rig.vm.Observe(ctx, rig.s, engine.Record{}); !errors.Is(err, hostNotReady) || o.State != "" || f.fired[fault] != 1 {
			t.Fatal(fault, o, err, f.fired)
		}
	}
	f.unready = ""
	rec := rig.install(t)
	f.offline = true
	if o, err := rig.vm.Observe(ctx, rig.s, rec); !errors.Is(err, hostNotReady) || o.Verified {
		t.Fatal("recorded machine verified without an answer", o, err)
	}
	if err := rig.vm.Remove(ctx, rig.s, rec); !errors.Is(err, hostNotReady) || f.destroys != 0 || !f.exists {
		t.Fatal("removal through a silent vCenter", err)
	}
}

// Proves: SAFETY-1, SAFETY-3, PLAN-19
func TestSphereLostReply(t *testing.T) {
	rig := newSphereRig(t)
	f, ctx := rig.f, t.Context()
	o, err := rig.vm.Observe(ctx, rig.s, engine.Record{})
	if err != nil || o.State != "absent" {
		t.Fatal(o, err)
	}
	r := engine.Record{Creator: rig.rt.op.ID, Attempt: 1, Registered: time.Now(), Request: rig.s.Request, ApprovedPin: o.Pin, Outcome: "unknown"}
	f.lost = true
	if err = rig.vm.Act(ctx, rig.s, r); err == nil || f.fired["lost"] != 1 || f.creates != 1 {
		t.Fatal("a lost reply was taken as success", err, f.fired)
	}
	f.lost = false
	if o, err = rig.vm.Observe(ctx, rig.s, r); err != nil || !o.Verified || o.State != "present" || len(o.Receipts) < 3 || f.creates != 1 {
		t.Fatal("replay did not find the created machine", o, err)
	}
	r.Receipts, r.Identity, r.Outcome = o.Receipts, o.Identity, "done"
	applies := f.applies
	if err = rig.vm.Act(ctx, rig.s, r); !errors.Is(err, hostNotReady) || f.applies != applies {
		t.Fatal("replay created again", err)
	}

	other := newSphereRig(t)
	g := other.f
	o, err = other.vm.Observe(ctx, other.s, engine.Record{})
	if err != nil {
		t.Fatal(err)
	}
	r = engine.Record{Creator: other.rt.op.ID, Attempt: 1, Registered: time.Now(), Request: other.s.Request, ApprovedPin: o.Pin, Outcome: "unknown"}
	g.lost, g.drift = true, true
	if err = other.vm.Act(ctx, other.s, r); err == nil || g.fired["lost"] != 1 {
		t.Fatal(err, g.fired)
	}
	if o, err = other.vm.Observe(ctx, other.s, r); err == nil || o.Verified || g.fired["drift"] == 0 {
		t.Fatal("a lost reply over an unowned machine was verified", o, err, g.fired)
	}
}

// Proves: SAFETY-1, SAFETY-2, SAFETY-8, PLAN-20
func TestSphereForeign(t *testing.T) {
	rig := newSphereRig(t)
	f, ctx := rig.f, t.Context()
	f.foreign = true
	if _, err := rig.host.Observe(ctx, rig.hostStep, engine.Record{}); !errors.Is(err, diagnostics.ErrIdentityMismatch) || f.fired["foreign"] != 1 {
		t.Fatal("foreign vCenter", err, f.fired)
	}
	if _, err := rig.vm.Observe(ctx, rig.s, engine.Record{}); !errors.Is(err, diagnostics.ErrIdentityMismatch) {
		t.Fatal(err)
	}
	act := engine.Record{Creator: rig.rt.op.ID, Attempt: 1, ApprovedPin: "vc-1"}
	if err := rig.vm.Act(ctx, rig.s, act); !errors.Is(err, diagnostics.ErrIdentityMismatch) || f.applies != 1 || f.creates != 0 {
		t.Fatal("acted on a foreign object", err)
	}
	if d := rig.execution().Preview(ctx, true)[0]; d.Decision != "blocked" {
		t.Fatal(d)
	}
	f.foreign = false
	approved := rig.execution().Preview(ctx, true)
	f.foreign = true
	run := rig.execution()
	if err := run.Execute(ctx, approved); err == nil || f.creates != 0 || run.State.Records[rig.s.ID].Outcome != "" {
		t.Fatal("approved create ran over a foreign object", err)
	}
	f.foreign = false
	rec := rig.install(t)
	f.foreign = true
	if _, err := rig.vm.Observe(ctx, rig.s, rec); !errors.Is(err, diagnostics.ErrIdentityMismatch) {
		t.Fatal(err)
	}
	if err := rig.vm.Remove(ctx, rig.s, rec); !errors.Is(err, diagnostics.ErrIdentityMismatch) || f.destroys != 0 || !f.exists {
		t.Fatal("removed a foreign object", err)
	}
	f.foreign = false

	f.drift = true
	if o, err := rig.vm.Observe(ctx, rig.s, rec); err == nil || o.Verified || f.fired["drift"] == 0 {
		t.Fatal("a machine with another owner was verified", o, err, f.fired)
	}
	if err := rig.vm.Remove(ctx, rig.s, rec); err == nil || f.destroys != 0 || !f.exists {
		t.Fatal("removed a machine with another owner", err)
	}
	f.drift = false

	f.disk = "replacement"
	if o, err := rig.vm.Observe(ctx, rig.s, rec); err != nil || o.State != "foreign" || o.Verified {
		t.Fatal("a replaced disk kept the old record", o, err)
	}
	f.disk = "disk-1"

	good, err := rig.host.Observe(ctx, rig.hostStep, engine.Record{})
	if err != nil {
		t.Fatal(err)
	}
	f.center = "different"
	if o, err := rig.host.Observe(ctx, rig.hostStep, engine.Record{Receipts: good.Receipts}); err != nil || o.State != "foreign" || o.Verified {
		t.Fatal("another vCenter kept the old record", o, err)
	}
}

// Proves: SAFETY-1, SAFETY-2, SAFETY-3
func TestSphereRetirement(t *testing.T) {
	rig := newSphereRig(t)
	f, ctx := rig.f, t.Context()
	rec := rig.install(t)
	step := rig.s
	step.Action = "destroy"
	retire := func() engine.Retirement {
		state := &engine.State{Records: map[string]engine.Record{step.ID: rec}}
		return engine.Retirement{State: state, Drivers: map[string]engine.Driver{step.ID: rig.vm}, Save: func(*engine.State) error { return nil },
			Operation: &engine.Operation{ID: "gone", Plan: &plan.Plan{Steps: []plan.Step{step}}}}
	}
	for _, fault := range []string{"drift", "foreign", "offline"} {
		f.drift, f.foreign, f.offline = fault == "drift", fault == "foreign", fault == "offline"
		if _, err := retire().Preview(ctx); err == nil || f.fired[fault] == 0 || f.destroys != 0 || !f.exists {
			t.Fatal("retirement proceeded on", fault, err)
		}
	}
	f.offline = false
	r := retire()
	approved, err := r.Preview(ctx)
	if err != nil || approved[0].Decision != "remove" {
		t.Fatal(approved, err)
	}
	f.drift = true
	if err = r.Execute(ctx, approved); err == nil || f.destroys != 0 || !f.exists {
		t.Fatal("removal ran after the object changed owner", err)
	}
	f.drift = false
	if err = r.Execute(ctx, approved); err != nil || f.destroys != 1 || f.exists {
		t.Fatal(err, f.destroys)
	}
}

func TestVSphereRootHint(t *testing.T) {
	disks := []sphereDisk{{Name: "root", UUID: "6000C29a-aaaa-bbbb-cccc-000000000001"}, {Name: "data", UUID: "6000c29aaaaabbbbcccc000000000002"}}
	wwn, err := sphereRootWWN(disks)
	if err != nil || wwn != "0x6000c29aaaaabbbbcccc000000000001" {
		t.Fatal(wwn, err)
	}
	for _, bad := range []string{"", "6000c29aaaaabbbbcccc000000000001", "not-hex", "00000000000000000000000000000000"} {
		disks[1].UUID = bad
		if _, err = sphereRootWWN(disks); err == nil {
			t.Fatal("accepted ambiguous root")
		}
	}
}

func TestTemplatePin(t *testing.T) {
	version := digest("template and disk revision")
	ticket := "center/vm-72/" + version
	for _, bad := range []string{"center", "center/create/" + version, "center/vm-72/", "center/vm-72/" + version + "/other"} {
		if _, _, _, err := templatePin(bad); err == nil {
			t.Fatal("accepted invalid template pin")
		}
	}
	if vc, source, revision, err := templatePin(ticket); err != nil || vc != "center" || source != "vm-72" || revision != version {
		t.Fatal(err)
	}
}
