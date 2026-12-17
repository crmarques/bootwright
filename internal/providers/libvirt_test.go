package providers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type libvirtFixture struct {
	command, markedBy                   string
	running                             bool
	pool, created, offline, drift, lost bool
	memory, disk, creates               int
}

func (f *libvirtFixture) Local(_ context.Context, bk runner.Book, variables any) ([]byte, error) {
	book := bk.Path
	v := variables.(object)
	kind := "host"
	if strings.Contains(book, "machine_") {
		kind = "machine"
	}
	prefix := "bootwright_substrate_" + kind + "_"
	req := v[prefix+"request"].(object)
	hash := digest(req)
	if strings.HasSuffix(book, "control.yml") {
		f.command = v[prefix+"values"].(object)["command"].(string)
		f.running = f.command != "destroy" && f.command != "shutdown"
		hash = digest(object{"command": f.command, "domainRequest": req})
	}
	e := libvirtEvidence{Request: hash, Postcondition: true}
	if v[prefix+"digest"] != e.Request || req["controller"] != nil {
		return nil, hostNotReady
	}
	if kind == "host" {
		if strings.HasSuffix(book, "apply.yml") {
			f.pool = true
		}
		if strings.HasSuffix(book, "destroy.yml") {
			f.pool = false
		}
		e.Hypervisor, e.URI, e.PoolAnswered = true, !f.offline, !f.offline
		e.Absent, e.PoolOwned, e.Directory = !f.pool, f.pool, f.pool
		if f.pool {
			e.Pool = "active"
		}
	} else {
		if !f.pool {
			return nil, hostNotReady
		}
		if strings.HasSuffix(book, "apply.yml") {
			f.created = true
			f.creates++
			if f.lost {
				return nil, errors.New("reply lost")
			}
		}
		if strings.HasSuffix(book, "destroy.yml") {
			f.created = false
		}
		e.MemoryMiB, e.DiskGiB = f.memory, f.disk
		e.Absent, e.Answered, e.Owned = !f.created, !f.offline, f.created && !f.drift
		if creator := v[prefix+"values"].(object)["creator"]; f.created && f.markedBy != "" && creator != f.markedBy {
			e.Owned, e.MarkedCreator = false, f.markedBy
		}
		if f.created {
			e.Domain, e.System, e.State = textField(req, "domain"), textField(req, "uuid"), "shut off"
			if f.running {
				e.State = "running"
			}
		}
	}
	return json.Marshal(object{"evidence": e})
}

func TestLibvirtBlank(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	op := &engine.Operation{ID: "op-" + strings.Repeat("c", 32), Plan: &plan.Plan{}}
	rt := &runtime{active: c, op: op, index: map[string]api.Object{"Machine/controller": {Spec: &api.MachineSpec{Access: &api.MachineAccess{Local: &struct{}{}}}}}}
	profile := api.MachineProfile{Name: "medium", CPU: 2, MemoryMiB: 4096, DiskGiB: 40, TPM: &api.ProfileTPM{}, DataDisks: []api.ProfileDisk{{Name: "cache", Media: "ssd", SizeGiB: 10}, {Name: "archive", Media: "hdd", SizeGiB: 25}}}
	ram, disk := 256, 10
	spec := &api.LibvirtProvider{MachineRef: "controller", MachineProfiles: []api.MachineProfile{profile}, CapacityReserve: &api.CapacityReserve{MemoryMiB: &ram, DiskGiB: &disk}}
	hw := &api.MachineHardware{ProviderRef: "local", ProfileRef: "medium"}
	for _, name := range []string{"guest", "sibling"} {
		rt.index["Machine/"+name] = api.Object{Spec: &api.MachineSpec{Hardware: hw}}
	}
	f := &libvirtFixture{memory: 8448, disk: 160}
	provider, err := rt.libvirt(f, "local", spec)
	if err != nil {
		t.Fatal(err)
	}
	m, err := provider.machine("guest", hw)
	if err != nil {
		t.Fatal(err)
	}
	disks := m.guest["disks"].([]object)
	if len(disks) != 3 || disks[1]["rotationRate"] != 1 || disks[2]["target"] != "sdb" || m.guest["tpm"] != true || m.ExclusiveResource() != provider.ExclusiveResource() {
		t.Fatal(m.guest)
	}
	s := plan.Step{ID: "Machine/guest", Object: "Machine/guest"}
	if _, err = m.Observe(ctx, s, engine.Record{}); !errors.Is(err, engine.AwaitingInput) {
		t.Fatal(err)
	}
	step := plan.Step{ID: "MachineProvider/local", Object: "MachineProvider/local"}
	o, err := provider.Observe(ctx, step, engine.Record{})
	if err != nil || o.State != "absent" {
		t.Fatal(o, err)
	}
	host := engine.Record{Creator: op.ID, ApprovedPin: o.Pin, Attempt: 1}
	if err = provider.Act(ctx, step, host); err != nil {
		t.Fatal(err)
	}
	o, err = provider.Observe(ctx, step, host)
	if err != nil || !o.Verified {
		t.Fatal(o, err)
	}
	host.Outcome, host.Identity, host.Receipts = "done", o.Identity, o.Receipts
	if err = c.Save(&engine.State{Last: op, Records: map[string]engine.Record{step.ID: host}}); err != nil {
		t.Fatal(err)
	}
	f.offline = true
	if _, err = m.Observe(ctx, s, engine.Record{}); err == nil {
		t.Fatal("unanswered host proved absence")
	}
	f.offline = false
	for _, bad := range [][2]int{{8447, 160}, {8448, 159}, {0, 160}} {
		f.memory, f.disk = bad[0], bad[1]
		if _, err = m.Observe(ctx, s, engine.Record{}); err == nil {
			t.Fatal("capacity", bad)
		}
	}
	f.memory, f.disk = 8448, 160
	o, err = m.Observe(ctx, s, engine.Record{})
	if err != nil || o.State != "absent" || o.Pin == "" {
		t.Fatal(o, err)
	}
	r := engine.Record{Creator: op.ID, ApprovedPin: o.Pin, Attempt: 1}
	f.lost = true
	if m.Act(ctx, s, r) == nil {
		t.Fatal("expected lost reply")
	}
	o, err = m.Observe(ctx, s, r)
	if err != nil || !o.Verified || f.creates != 1 {
		t.Fatal(o, err)
	}
	r.Outcome, r.Identity, r.Receipts = "done", o.Identity, o.Receipts
	mctl := &Control{name: "guest", driver: m, record: r, step: plan.Step{Action: "check"}}
	for _, test := range []struct {
		verb, command, power string
		hard                 bool
	}{
		{"start", "start", "on", false}, {"restart", "reboot", "on", false}, {"restart", "reset", "on", true},
		{"stop", "shutdown", "off", false}, {"start", "start", "on", false}, {"stop", "destroy", "off", true},
	} {
		before, err := mctl.Check(ctx, test.verb)
		if err != nil {
			t.Fatal(err)
		}
		after, err := mctl.Change(ctx, test.verb, test.hard, before)
		if err != nil || after.Power != test.power || f.command != test.command || !f.created {
			t.Fatal(test, after, err)
		}
	}
	f.drift = true
	if o, err = m.Observe(ctx, s, r); err != nil || o.State != "foreign" {
		t.Fatal(o, err)
	}
	f.drift = false
	if err = m.Remove(ctx, s, r); err != nil || f.created {
		t.Fatal(err)
	}
	if err = provider.Remove(ctx, step, host); err != nil || f.pool {
		t.Fatal(err)
	}
}

// Proves: SAFETY-9, SAFETY-10, SAFETY-11, SAFETY-S7
func TestLibvirtTakeBack(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	op := &engine.Operation{ID: "op-" + strings.Repeat("c", 32), Plan: &plan.Plan{}}
	rt := &runtime{active: c, op: op, index: map[string]api.Object{"Machine/controller": {Spec: &api.MachineSpec{Access: &api.MachineAccess{Local: &struct{}{}}}}}}
	profile := api.MachineProfile{Name: "small", CPU: 2, MemoryMiB: 2048, DiskGiB: 20}
	spec := &api.LibvirtProvider{MachineRef: "controller", MachineProfiles: []api.MachineProfile{profile}}
	hw := &api.MachineHardware{ProviderRef: "local", ProfileRef: "small"}
	rt.index["Machine/guest"] = api.Object{Spec: &api.MachineSpec{Hardware: hw}}
	f := &libvirtFixture{memory: 8192, disk: 100, pool: true}
	provider, err := rt.libvirt(f, "local", spec)
	if err != nil {
		t.Fatal(err)
	}
	host := plan.Step{ID: "MachineProvider/local", Object: "MachineProvider/local", Action: "provision"}
	hostRecord := engine.Record{Creator: op.ID, Outcome: "done", Identity: textField(provider.request, "poolUUID"), Receipts: provider.receipts()}
	if err = c.Save(&engine.State{Last: op, Records: map[string]engine.Record{host.ID: hostRecord}}); err != nil {
		t.Fatal(err)
	}
	m, err := provider.machine("guest", hw)
	if err != nil {
		t.Fatal(err)
	}
	older := "op-" + strings.Repeat("a", 32)
	f.created, f.markedBy = true, older
	s := plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "provision", Request: "guest"}
	o, err := m.Observe(ctx, s, engine.Record{})
	if err != nil || o.State != "present" || o.TakeBack == nil || o.TakeBack.Creator != older || o.TakeBack.Mark != c.ID || o.Identity != textField(m.guest, "uuid") {
		t.Fatal(o, err)
	}
	f.drift = true
	if o, err = m.Observe(ctx, s, engine.Record{}); err != nil || o.State != "foreign" || o.TakeBack != nil {
		t.Fatal("a mark that does not hold again was offered for take back", o, err)
	}
	f.drift = false
	run := engine.Execution{State: &engine.State{Records: map[string]engine.Record{}}, Operation: &engine.Operation{ID: op.ID, Plan: &plan.Plan{Steps: []plan.Step{s}}},
		Drivers: map[string]engine.Driver{s.ID: m}, Save: func(*engine.State) error { return nil }}
	preview := run.Preview(ctx, true)
	effects, err := ReviewEffects(run, preview)
	if err != nil || preview[0].Decision != "record" || len(effects) != 1 || effects[0]["class"] != "trust" || effects[0]["identity"] != textField(m.guest, "uuid") || effects[0]["mark"] != c.ID || effects[0]["creator"] != older {
		t.Fatal(preview, effects, err)
	}
	if err = run.Execute(ctx, preview); err != nil || f.creates != 0 {
		t.Fatal(err, f.creates)
	}
	r := run.State.Records[s.ID]
	if r.Creator != older || r.Identity != textField(m.guest, "uuid") || r.Outcome != "done" {
		t.Fatal(r)
	}
	if o, err = m.Observe(ctx, s, r); err != nil || o.State != "present" || o.TakeBack != nil {
		t.Fatal(o, err)
	}
	f.markedBy = ""
	if o, err = m.Observe(ctx, s, engine.Record{}); err != nil || o.State != "foreign" {
		t.Fatal("a domain without this context's mark was not foreign", o, err)
	}
}

func TestProfileAllocationByGuest(t *testing.T) {
	old := &api.MachineProfile{Name: "worker", CPU: 2, DiskGiB: 20, MemoryMiB: 1024}
	profile := api.MachineProfile{Name: "worker", CPU: 4, DiskGiB: 40, MemoryMiB: 2048}
	spec := &api.LibvirtProvider{MachineRef: "controller", MachineProfiles: []api.MachineProfile{profile}}
	rt := &runtime{allocated: map[string]*api.MachineProfile{"Machine/first": old}, index: map[string]api.Object{
		"Machine/controller": {Spec: &api.MachineSpec{Access: &api.MachineAccess{Local: &struct{}{}}}},
	}}
	hw := &api.MachineHardware{ProviderRef: "local", ProfileRef: "worker"}
	for _, name := range []string{"first", "second"} {
		rt.index["Machine/"+name] = api.Object{Spec: &api.MachineSpec{Hardware: hw}}
	}
	h, err := rt.libvirt(&libvirtFixture{}, "local", spec)
	if err != nil {
		t.Fatal(err)
	}
	if h.memory != 3072 || h.disk != 60 {
		t.Fatal("capacity used the wrong guest sizes")
	}
	for name, want := range map[string]*api.MachineProfile{"first": old, "second": &profile} {
		vm, err := h.machine(name, hw)
		if err != nil || vm.guest["vcpu"] != want.CPU || vm.guest["disks"].([]object)[0]["sizeGiB"] != want.DiskGiB {
			t.Fatal("wrong allocation", name, err)
		}
	}
}
