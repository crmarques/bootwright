package providers

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type virtFixture struct {
	namespace, disk string
	vm              bool
	writes, applies int
	destroys        int
	hostOffline     bool
	offline, lost   bool
	foreign, drift  bool
	rehomed         bool
	fired           map[string]int
}

func (f *virtFixture) fire(fault string) {
	if f.fired == nil {
		f.fired = map[string]int{}
	}
	f.fired[fault]++
}

func (f *virtFixture) Local(_ context.Context, bk runner.Book, vars any) ([]byte, error) {
	book := bk.Path
	v := vars.(map[string]any)
	host := book == "substrate/kubevirt_host_observe.yml"
	prefix := "bootwright_substrate_kubevirt_machine_"
	if host {
		prefix = "bootwright_substrate_kubevirt_host_"
	}
	if _, err := os.Stat(v[prefix+"material"].(map[string]string)["kubeconfig"]); err != nil {
		return nil, err
	}
	e := map[string]any{"server": "https://example.test", "kubeSystemUID": "cluster", "namespaceUID": f.namespace, "postcondition": true, "request": v[prefix+"digest"], "absent": false}
	if host {
		if f.hostOffline {
			f.fire("hostOffline")
			e["postcondition"], e["kubeSystemUID"] = false, ""
		}
		e["schedulableNodes"] = 1
		e["storageClass"] = "shared"
		e["readWriteMany"] = true
		e["rootAccessModes"] = []string{"ReadWriteMany"}
	} else {
		if book == "substrate/kubevirt_machine_apply.yml" {
			f.applies++
		}
		if book == "substrate/kubevirt_machine_apply.yml" && !f.offline && !f.foreign {
			f.vm = true
			f.writes++
			if f.lost {
				f.fire("lost")
				return nil, errors.New("reply lost")
			}
		}
		if book == "substrate/kubevirt_machine_destroy.yml" && !f.offline && !f.foreign && !f.drift {
			f.vm = false
			f.destroys++
		}
		e["answered"] = true
		e["absent"] = !f.vm
		e["owned"] = f.vm
		if f.offline {
			f.fire("offline")
			e["answered"] = false
		}
		if f.foreign {
			f.fire("foreign")
			e["foreign"] = true
		}
		if f.drift && f.vm {
			f.fire("drift")
			e["owned"] = false
		}
		if f.rehomed {
			f.fire("rehomed")
			e["kubeSystemUID"] = "other"
		}
		r := v[prefix+"request"].(map[string]any)
		if f.vm {
			e["virtualMachine"] = r["name"]
			e["receipts"] = []map[string]any{{"kind": "VirtualMachine", "uid": "machine", "name": r["name"]}, {"kind": "DataVolume", "uid": f.disk, "name": r["rootVolume"]}}
			e["volumes"] = []map[string]any{{"kind": "DataVolume", "present": true, "name": r["rootVolume"]}, {"kind": "PersistentVolumeClaim", "present": true, "name": r["rootVolume"], "uid": "claim"}}
		}
	}
	return json.Marshal(map[string]any{"evidence": e})
}

func TestKubeVirtBlank(t *testing.T) {
	f := &virtFixture{namespace: "original", disk: "root"}
	p := &api.MachineProviderSpec{KubeVirt: &api.KubeVirtProvider{KubeconfigRef: "external", Namespace: "guests", MachineProfiles: []api.MachineProfile{{Name: "small", CPU: 2, MemoryMiB: 4096, DiskGiB: 30}}}}
	host := newVirtHost(f, func(_, _ string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"kubeconfig": []byte("test")}, nil, nil
	}, "test", "ctx-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "host", p, nil)
	guest, err := host.machine("worker", &api.MachineHardware{ProfileRef: "small"})
	if err != nil {
		t.Fatal(err)
	}
	steps := []plan.Step{{ID: "host", Object: "MachineProvider/host", Action: "verify", Request: "host-request"}, {ID: "vm", Object: "Machine/worker", Request: "guest", Needs: []string{"host"}}}
	run := engine.Execution{Drivers: map[string]engine.Driver{"host": host, "vm": guest}, State: &engine.State{}, Operation: &engine.Operation{ID: "op", Started: time.Now(), Plan: &plan.Plan{Steps: steps}}, Save: func(*engine.State) error { return nil }}
	ctx := t.Context()
	preview := run.Preview(ctx, true)
	if preview[1].Decision != "create" || f.writes != 0 {
		t.Fatal(preview)
	}
	if err = run.Execute(ctx, preview); err != nil {
		t.Fatal(err)
	}
	if d := run.Preview(ctx, true)[1]; d.Decision != "unchanged" || f.writes != 1 {
		t.Fatal(d)
	}
	rec := run.State.Records["vm"]
	cluster, serial, err := guest.portIdentities(rec)
	var proof map[string]string
	if err != nil || cluster != "cluster" || json.Unmarshal([]byte(serial), &proof) != nil || proof["vm"] != "machine" || proof["rootVolume"] != "root" || proof["rootClaim"] != "claim" {
		t.Fatal("missing allocation proof", err)
	}
	for i := range rec.Receipts {
		old := rec.Receipts[i]
		rec.Receipts[i].UID = "replacement"
		if _, _, err = guest.portIdentities(rec); err == nil {
			t.Fatal("accepted different allocation", i)
		}
		rec.Receipts[i] = old
	}
	for _, field := range []*string{&rec.Request, &rec.Creator, &rec.ApprovedPin} {
		old := *field
		*field = "replacement"
		if _, _, err = guest.portIdentities(rec); err == nil {
			t.Fatal("accepted different creation request")
		}
		*field = old
	}
	f.disk = "new"
	if d := run.Preview(ctx, true)[1]; d.Decision != "blocked" {
		t.Fatal(d)
	}
	f.namespace = "new"
	if d := run.Preview(ctx, true)[0]; d.Decision != "blocked" {
		t.Fatal(d)
	}
}

type virtRig struct {
	f           *virtFixture
	host        *virtHost
	guest       *virtMachine
	run         engine.Execution
	hostStep, s plan.Step
}

func newVirtRig(t *testing.T) *virtRig {
	t.Helper()
	f := &virtFixture{namespace: "original", disk: "root"}
	p := &api.MachineProviderSpec{KubeVirt: &api.KubeVirtProvider{KubeconfigRef: "external", Namespace: "guests", MachineProfiles: []api.MachineProfile{{Name: "small", CPU: 2, MemoryMiB: 4096, DiskGiB: 30}}}}
	host := newVirtHost(f, func(_, _ string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"kubeconfig": []byte("test")}, nil, nil
	}, "test", "ctx-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "host", p, nil)
	guest, err := host.machine("worker", &api.MachineHardware{ProfileRef: "small"})
	if err != nil {
		t.Fatal(err)
	}
	steps := []plan.Step{{ID: "host", Object: "MachineProvider/host", Action: "verify", Request: "host-request"}, {ID: "vm", Object: "Machine/worker", Request: "guest", Needs: []string{"host"}}}
	run := engine.Execution{Drivers: map[string]engine.Driver{"host": host, "vm": guest}, State: &engine.State{}, Operation: &engine.Operation{ID: "op", Started: time.Now(), Plan: &plan.Plan{Steps: steps}}, Save: func(*engine.State) error { return nil }}
	return &virtRig{f: f, host: host, guest: guest, run: run, hostStep: steps[0], s: steps[1]}
}

func (r *virtRig) install(t *testing.T) engine.Record {
	t.Helper()
	ctx := t.Context()
	if err := r.run.Execute(ctx, r.run.Preview(ctx, true)); err != nil {
		t.Fatal(err)
	}
	rec := r.run.State.Records["vm"]
	if rec.Outcome != "done" || r.f.writes != 1 {
		t.Fatal(rec, r.f.writes)
	}
	return rec
}

func virtBlocked(t *testing.T, decisions []engine.Decision, indexes ...int) {
	t.Helper()
	for _, i := range indexes {
		if decisions[i].Decision != "blocked" {
			t.Fatal(decisions)
		}
	}
}

// Proves: SAFETY-3, SAFETY-8, PLAN-20
func TestKubeVirtUnansweredHost(t *testing.T) {
	rig := newVirtRig(t)
	f, ctx := rig.f, t.Context()
	if _, err := rig.host.Observe(ctx, rig.hostStep, engine.Record{}); err != nil || rig.host.pin.Cluster == "" {
		t.Fatal(err)
	}
	f.hostOffline = true
	if _, err := rig.host.Observe(ctx, rig.hostStep, engine.Record{}); !errors.Is(err, hostNotReady) || f.fired["hostOffline"] != 1 {
		t.Fatal("unanswered host", err, f.fired)
	}
	if rig.host.pin.Cluster != "" {
		t.Fatal("a failed observation kept the earlier pin")
	}
	if o, err := rig.guest.Observe(ctx, rig.s, engine.Record{}); !errors.Is(err, hostNotReady) || o.State != "" {
		t.Fatal("guest observed through an unproved host", o, err)
	}
	if err := rig.guest.Act(ctx, rig.s, engine.Record{Creator: "op", Attempt: 1}); !errors.Is(err, hostNotReady) || f.writes != 0 {
		t.Fatal("guest acted through an unproved host", err)
	}
	if err := rig.host.Act(ctx, rig.hostStep, engine.Record{}); err == nil {
		t.Fatal("external host acted")
	}
	preview := rig.run.Preview(ctx, true)
	virtBlocked(t, preview, 0, 1)
	if err := rig.run.Execute(ctx, preview); err == nil || f.applies != 0 || len(rig.run.State.Records) != 0 {
		t.Fatal("executed on an unanswered host", err)
	}
	f.hostOffline = false
	if d := rig.run.Preview(ctx, true)[1]; d.Decision != "create" {
		t.Fatal("the offline host was the only obstacle", d)
	}
}

// Proves: SAFETY-3, SAFETY-8, PLAN-20
func TestKubeVirtUnansweredMachine(t *testing.T) {
	rig := newVirtRig(t)
	f, ctx := rig.f, t.Context()
	preview := rig.run.Preview(ctx, true)
	if preview[1].Decision != "create" {
		t.Fatal(preview)
	}
	f.offline = true
	o, err := rig.guest.Observe(ctx, rig.s, engine.Record{})
	if err == nil || o.State == "absent" || f.fired["offline"] != 1 {
		t.Fatal("unanswered cluster proved absence", o, err, f.fired)
	}
	virtBlocked(t, rig.run.Preview(ctx, true), 1)
	if err = rig.run.Execute(ctx, preview); err == nil || f.applies != 0 || rig.run.State.Records["vm"].Outcome != "" {
		t.Fatal("approved create ran after the cluster went silent", err)
	}
	_ = rig.guest.Act(ctx, rig.s, engine.Record{Creator: "op", Attempt: 1, Request: "guest"})
	if f.applies != 1 || f.vm {
		t.Fatal("offline apply changed the cluster", f.fired)
	}
	if o, err = rig.guest.Observe(ctx, rig.s, engine.Record{}); err == nil {
		t.Fatal("act on a silent cluster counted as proof", o)
	}
	f.offline = false
	rec := rig.install(t)
	f.offline = true
	if o, err = rig.guest.Observe(ctx, rig.s, rec); err == nil || o.Verified {
		t.Fatal("recorded machine verified without an answer", o, err)
	}
	if err = rig.guest.Remove(ctx, rig.s, rec); f.destroys != 0 || f.vm == false {
		t.Fatal("removal through a silent cluster", err)
	}
}

// Proves: SAFETY-1, SAFETY-3, PLAN-19
func TestKubeVirtLostReply(t *testing.T) {
	rig := newVirtRig(t)
	f, ctx := rig.f, t.Context()
	preview := rig.run.Preview(ctx, true)
	o, err := rig.guest.Observe(ctx, rig.s, engine.Record{})
	if err != nil || o.State != "absent" {
		t.Fatal(o, err)
	}
	r := engine.Record{Creator: "op", Attempt: 1, Request: rig.s.Request, ApprovedPin: o.Pin, Registered: time.Now(), Outcome: "unknown"}
	f.lost = true
	if err = rig.guest.Act(ctx, rig.s, r); err == nil || f.fired["lost"] != 1 || f.writes != 1 {
		t.Fatal("a lost reply was taken as success", err, f.fired)
	}
	f.lost = false
	if o, err = rig.guest.Observe(ctx, rig.s, r); err != nil || !o.Verified || o.State != "present" || len(o.Receipts) != 3 || f.writes != 1 {
		t.Fatal("replay did not find the created machine", o, err)
	}
	f.vm, f.writes, f.fired = false, 0, nil
	f.lost = true
	_ = rig.run.Execute(ctx, preview)
	if rec := rig.run.State.Records["vm"]; f.fired["lost"] != 1 || f.writes != 1 || rec.Outcome != "done" || len(rec.Receipts) != 3 {
		t.Fatal("the lost reply was not settled by observation", rec, f.fired)
	}
	if d := rig.run.Preview(ctx, true)[1]; d.Decision != "unchanged" || f.writes != 1 {
		t.Fatal(d, f.writes)
	}
}

// Proves: SAFETY-1, SAFETY-2, SAFETY-3
func TestKubeVirtLostReplyOverForeign(t *testing.T) {
	rig := newVirtRig(t)
	f, ctx := rig.f, t.Context()
	preview := rig.run.Preview(ctx, true)
	f.lost, f.drift = true, true
	err := rig.run.Execute(ctx, preview)
	rec := rig.run.State.Records["vm"]
	if err == nil || f.fired["lost"] != 1 || f.fired["drift"] == 0 || rec.Outcome == "done" || len(rec.Receipts) != 0 {
		t.Fatal("a lost reply over an unowned machine was recorded", err, rec, f.fired)
	}
}

// Proves: SAFETY-1, SAFETY-2, SAFETY-8, PLAN-20
func TestKubeVirtForeignMachine(t *testing.T) {
	rig := newVirtRig(t)
	f, ctx := rig.f, t.Context()
	preview := rig.run.Preview(ctx, true)
	f.foreign = true
	o, err := rig.guest.Observe(ctx, rig.s, engine.Record{})
	if err != nil || o.State != "foreign" || o.Verified || f.fired["foreign"] != 1 {
		t.Fatal(o, err, f.fired)
	}
	if d := rig.run.Preview(ctx, true)[1]; d.Decision != "blocked" || d.Reason != "safety.foreign" {
		t.Fatal(d)
	}
	if err = rig.run.Execute(ctx, preview); err == nil || f.applies != 0 || rig.run.State.Records["vm"].Outcome != "" {
		t.Fatal("approved create ran over a foreign object", err)
	}
	f.foreign = false
	rec := rig.install(t)
	f.drift = true
	o, err = rig.guest.Observe(ctx, rig.s, rec)
	if err != nil || o.State != "foreign" || o.Verified || f.fired["drift"] != 1 {
		t.Fatal("a machine without the owner mark was not foreign", o, err, f.fired)
	}
	if d := rig.run.Preview(ctx, true)[1]; d.Decision != "blocked" || d.Reason != "safety.foreign" {
		t.Fatal(d)
	}
	f.drift = false
	rec.Receipts[0].UID = "replacement"
	if o, err = rig.guest.Observe(ctx, rig.s, rec); err != nil || o.State != "foreign" || o.Verified {
		t.Fatal("a replaced machine kept the old record", o, err)
	}
}

// Proves: SAFETY-3, SAFETY-8
func TestKubeVirtOtherCluster(t *testing.T) {
	rig := newVirtRig(t)
	f, ctx := rig.f, t.Context()
	rec := rig.install(t)
	f.rehomed = true
	o, err := rig.guest.Observe(ctx, rig.s, rec)
	if err == nil || o.Verified || f.fired["rehomed"] != 1 {
		t.Fatal("evidence from another cluster accepted", o, err, f.fired)
	}
	virtBlocked(t, rig.run.Preview(ctx, true), 1)
}

// Proves: SAFETY-1, SAFETY-2, SAFETY-3
func TestKubeVirtRetirement(t *testing.T) {
	rig := newVirtRig(t)
	f, ctx := rig.f, t.Context()
	rec := rig.install(t)
	step := plan.Step{ID: "vm", Object: "Machine/worker", Action: "destroy", Request: "guest"}
	retire := func() engine.Retirement {
		state := &engine.State{Records: map[string]engine.Record{"vm": rec}}
		return engine.Retirement{State: state, Drivers: map[string]engine.Driver{"vm": rig.guest}, Save: func(*engine.State) error { return nil },
			Operation: &engine.Operation{ID: "gone", Plan: &plan.Plan{Steps: []plan.Step{step}}}}
	}
	for _, fault := range []string{"drift", "foreign", "offline"} {
		switch fault {
		case "drift":
			f.drift = true
		case "foreign":
			f.drift, f.foreign = false, true
		case "offline":
			f.foreign, f.offline = false, true
		}
		if _, err := retire().Preview(ctx); err == nil || f.fired[fault] == 0 || f.destroys != 0 || !f.vm {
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
	if err = r.Execute(ctx, approved); err == nil || f.destroys != 0 || !f.vm {
		t.Fatal("removal ran after the object changed owner", err)
	}
	f.drift = false
	if err = r.Execute(ctx, approved); err != nil || f.destroys != 1 || f.vm {
		t.Fatal(err, f.destroys)
	}
}
