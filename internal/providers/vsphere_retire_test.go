package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type guestRemoval struct {
	*centerFixture
	books        []string
	registration object
	stuck        bool
}

func (g *guestRemoval) Local(ctx context.Context, bk runner.Book, vars any) ([]byte, error) {
	v := vars.(object)
	switch bk.Path {
	case "machine/power.yml":
		req := v["bootwright_machine_power_request"].(object)
		g.books = append(g.books, fmt.Sprintf("power %s force=%v", req["verb"], req["force"]))
		if !g.stuck {
			g.running = req["verb"] == "start"
		}
		power := map[bool]string{true: "on", false: "off"}[g.running]
		return json.Marshal(object{"evidence": object{"request": v["bootwright_machine_power_digest"], "machine": "guest", "power": power, "postcondition": true}})
	case "managedos/install_destroy.yml":
		g.books = append(g.books, bk.Path)
		return json.Marshal(object{"evidence": object{"request": v["bootwright_os_install_digest"], "absent": true, "postcondition": true, "registration": g.registration}})
	}
	if strings.HasSuffix(bk.Path, "destroy.yml") {
		g.books = append(g.books, bk.Path)
	}
	return g.centerFixture.Local(ctx, bk, vars)
}

type guestRig struct {
	run      *guestRemoval
	d        osInstall
	job      osJob
	s, vm    plan.Step
	r, alloc engine.Record
	journal  journalMap
}

func newGuestRig(t *testing.T, clone, registered bool) *guestRig {
	t.Helper()
	sphere := newSphereRig(t)
	g := &guestRemoval{centerFixture: sphere.f, registration: object{"consumer": testConsumer, "state": "unregistered"}}
	sphere.host.run = g
	vm := plan.Step{ID: "Machine/guest/allocate", Object: "Machine/guest", Action: "allocate", Request: "allocation"}
	sphere.vm.request["identity"].(object)["block"] = vm.ID
	if clone {
		sphere.vm.request["template"] = "/templates/linux"
	}
	sphere.s = vm
	alloc := sphere.install(t)
	s := plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "destroy", Request: strings.Repeat("a", 64)}
	r := engine.Record{Object: s.Object, Action: "provision", Request: s.Request, Identity: digest("installed"), Creator: "op-install", Attempt: 1, Outcome: "retiring", RetirementID: "op-destroy"}
	job := osJob{hash: strings.Repeat("b", 64), values: object{"marker": "{}", "creator": r.Creator},
		parts: map[string][]byte{"fleetIdentity": []byte("fleet"), "controllerUser": []byte("user"), "controllerPassword": []byte("test")}}
	job.request = object{"identity": object{"object": "guest"}, "address": "192.0.2.10"}
	if registered {
		job.request["registration"] = object{}
		r.Receipts = consumerReceipt(job.request, testConsumer, r.Identity)
	}
	state := engine.State{Last: sphere.rt.op, Records: map[string]engine.Record{vm.ID: alloc, s.ID: r}}
	if err := sphere.store.Save(&state); err != nil {
		t.Fatal(err)
	}
	keys, err := workspace.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	journal := journalMap{s.ID + "/installation@" + attempt(r): keys}
	sphere.rt.steps = map[string]plan.Step{vm.ID: vm}
	d := osInstall{runtime: sphere.rt, guest: sphere.vm, run: g, outputs: journal, name: "guest", m: &api.MachineSpec{}}
	vm.Action = "destroy"
	return &guestRig{run: g, d: d, job: job, s: s, vm: vm, r: r, alloc: alloc, journal: journal}
}

func (rig *guestRig) remove(t *testing.T, on bool) (engine.Observation, error) {
	t.Helper()
	return rig.d.removeGuest(t.Context(), rig.s, rig.r, rig.job, rig.vm, rig.alloc, on, true)
}

// Proves: MACHINES-68, MACHINES-S25, OS-50, PROVIDERS-7
func TestInstalledGuestDestroyDeletesItsVM(t *testing.T) {
	for _, clone := range []bool{false, true} {
		rig := newGuestRig(t, clone, true)
		f := rig.run.centerFixture
		f.running = true
		seen, power, err := rig.d.guest.observe(t.Context(), rig.vm, rig.alloc)
		if err != nil || seen.State != "present" || seen.Identity != rig.alloc.Identity || power != "poweredOn" {
			t.Fatal("a running installed guest is not retirable", clone, seen, power, err)
		}
		applied := rig.vm
		applied.Action = "allocate"
		if again, err := rig.d.guest.Observe(t.Context(), applied, rig.alloc); err != nil || !again.Verified || again.Identity != rig.alloc.Identity || again.Pin != rig.alloc.ApprovedPin {
			t.Fatal("a done allocation of this build no longer plans unchanged", clone, again, err)
		}
		single := plan.Step{ID: rig.s.ID, Object: rig.s.Object, Action: "destroy", Request: rig.alloc.Request}
		if _, err = rig.d.guest.Observe(t.Context(), single, rig.alloc); err == nil {
			t.Fatal("the running exemption reached a VM outside the install step", clone)
		}
		pending, err := rig.d.removeGuest(t.Context(), rig.s, rig.r, rig.job, rig.vm, rig.alloc, true, false)
		if err != nil || pending.State != "present" || pending.Identity != rig.r.Identity || pending.Pin == "" || len(rig.run.books) != 0 {
			t.Fatal("preview", clone, pending, err, rig.run.books)
		}
		o, err := rig.remove(t, true)
		want := "managedos/install_destroy.yml,power stop force=false,substrate/vsphere_machine_destroy.yml"
		if err != nil || o.State != "absent" || !o.Stopped || strings.Join(rig.run.books, ",") != want {
			t.Fatal("removal order", clone, o, err, rig.run.books)
		}
		if f.exists || f.destroys != 1 || !withdrawn(rig.journal, rig.s, rig.r) {
			t.Fatal("the VM or its consumer outlived the destroy", clone, f.exists, f.destroys)
		}
		if after, err := rig.d.retireGuest(t.Context(), rig.s, rig.r, false); err != nil || after.State != "absent" || !after.Stopped {
			t.Fatal("absence not read back", clone, after, err)
		}
	}
}

// Proves: MACHINES-68, PROVIDERS-7, PROVIDERS-8
func TestInstalledGuestDestroyStopsHard(t *testing.T) {
	rig := newGuestRig(t, false, false)
	rig.run.running = true
	if _, err := rig.remove(t, true); err != nil || strings.Join(rig.run.books, ",") != "power stop force=true,substrate/vsphere_machine_destroy.yml" || rig.run.exists {
		t.Fatal(err, rig.run.books)
	}
	rig = newGuestRig(t, false, false)
	rig.run.running, rig.run.stuck = true, true
	if _, err := rig.remove(t, true); !errors.Is(err, diagnostics.ErrMachineOn) || rig.run.destroys != 0 || !rig.run.exists {
		t.Fatal("deleted a VM that did not stop", err, rig.run.books)
	}
}

// Proves: MACHINES-68, SAFETY-1, SAFETY-2
func TestInstalledGuestDestroyKeepsForeignVM(t *testing.T) {
	rig := newGuestRig(t, true, false)
	f := rig.run.centerFixture
	f.foreign = true
	if _, err := rig.d.retireGuest(t.Context(), rig.s, rig.r, false); !errors.Is(err, diagnostics.ErrIdentityMismatch) {
		t.Fatal("previewed a VM without this context's mark", err)
	}
	if _, err := rig.remove(t, false); !errors.Is(err, diagnostics.ErrIdentityMismatch) || f.destroys != 0 || !f.exists || f.fired["foreign"] == 0 {
		t.Fatal("removed a VM without this context's mark", err)
	}
	f.foreign, f.drift = false, true
	if _, err := rig.remove(t, false); err == nil || f.destroys != 0 || !f.exists || f.fired["drift"] == 0 {
		t.Fatal("removed a VM with another owner", err)
	}
}

// Proves: MACHINES-68, OS-54
func TestInstalledGuestGoneBeforeUnregistration(t *testing.T) {
	rig := newGuestRig(t, false, true)
	rig.run.exists = false
	_, err := rig.d.retireGuest(t.Context(), rig.s, rig.r, false)
	if !errors.Is(err, registrationUnreachable) || !strings.Contains(err.Error(), testConsumer) {
		t.Fatal("a vanished VM hid its registered consumer", err)
	}
	rig = newGuestRig(t, false, false)
	rig.run.exists = false
	if o, err := rig.d.Observe(t.Context(), rig.s, rig.r); err != nil || o.State != "absent" || !o.Stopped {
		t.Fatal(o, err)
	}
	rig.alloc.Outcome = "unknown"
	state, err := rig.d.active.Records()
	if err != nil {
		t.Fatal(err)
	}
	state.Records[rig.vm.ID] = rig.alloc
	if err = rig.d.active.Save(state); err != nil {
		t.Fatal(err)
	}
	if _, err = rig.d.retireGuest(t.Context(), rig.s, rig.r, false); !errors.Is(err, retirementBlocked) {
		t.Fatal("retired a guest whose allocation is unproved", err)
	}
}
