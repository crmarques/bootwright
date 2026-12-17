package providers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type domainRemoval struct {
	*libvirtFixture
	books        []string
	registration object
	stuck        bool
	// What an interrupted removal left after it undefined the domain.
	held     bool
	media    int
	retiring []bool
}

func (g *domainRemoval) Prepared(context.Context, runner.Book, any, func([]byte) error) ([]byte, error) {
	return nil, errors.New("no installer runs in this test")
}

func (g *domainRemoval) Local(ctx context.Context, bk runner.Book, vars any) ([]byte, error) {
	v := vars.(object)
	switch {
	case bk.Path == "managedos/install_destroy.yml":
		g.books = append(g.books, bk.Path)
		return json.Marshal(object{"evidence": object{"request": v["bootwright_os_install_digest"], "absent": true, "postcondition": true, "registration": g.registration}})
	case strings.HasSuffix(bk.Path, "machine_control.yml"):
		g.books = append(g.books, "virsh "+v["bootwright_substrate_machine_values"].(object)["command"].(string))
		raw, err := g.libvirtFixture.Local(ctx, bk, vars)
		if err != nil || !g.stuck {
			return raw, err
		}
		g.running = true
		var out struct{ Evidence libvirtEvidence }
		if err = json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		out.Evidence.State = "running"
		return json.Marshal(object{"evidence": out.Evidence})
	case strings.HasSuffix(bk.Path, "machine_destroy.yml"):
		g.books = append(g.books, bk.Path)
		if g.running {
			return nil, errors.New("machine-not-shut-off")
		}
		g.held, g.media = false, 0
	case strings.HasSuffix(bk.Path, "machine_observe.yml"):
		retiring := v["bootwright_substrate_machine_values"].(object)["retiring"] == true
		g.retiring = append(g.retiring, retiring)
		raw, err := g.libvirtFixture.Local(ctx, bk, vars)
		if err != nil || g.created || !g.held && g.media == 0 {
			return raw, err
		}
		var out struct{ Evidence libvirtEvidence }
		if err = json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		if g.held {
			out.Evidence.Absent, out.Evidence.Postcondition = false, false
		}
		if retiring {
			out.Evidence.Held, out.Evidence.Media = g.held, g.media
		}
		return json.Marshal(object{"evidence": out.Evidence})
	}
	return g.libvirtFixture.Local(ctx, bk, vars)
}

type domainRig struct {
	run      *domainRemoval
	d        osInstall
	job      osJob
	s, vm    plan.Step
	r, alloc engine.Record
	journal  journalMap
}

func newDomainRig(t *testing.T, registered bool) *domainRig {
	t.Helper()
	f := &libvirtFixture{}
	install := api.MachineOS{Install: &api.MachineInstall{ProfileRef: "rhel"}}
	h, hw := libvirtPortGuest(t, install, f)
	g := &domainRemoval{libvirtFixture: f, registration: object{"consumer": testConsumer, "state": "unregistered"}}
	h.run = g
	m := &api.MachineSpec{Hardware: hw, OS: install}
	vm := plan.Step{ID: "Machine/guest/allocate", Object: "Machine/guest", Action: "allocate", Request: "allocation"}
	bound, err := h.guest(vm, "guest", m, &api.MachineInstallProfileSpec{})
	if err != nil {
		t.Fatal(err)
	}
	guest := bound.(*domain)
	installed, err := h.guest(plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "provision"}, "guest", m, &api.MachineInstallProfileSpec{})
	if err != nil {
		t.Fatal(err)
	}
	d := installed.(osInstall)
	f.created = true
	seen, err := guest.Observe(t.Context(), vm, engine.Record{Creator: h.op.ID})
	if err != nil || seen.State != "present" {
		t.Fatal(seen, err)
	}
	alloc := engine.Record{Object: vm.Object, Action: "allocate", Request: vm.Request, Creator: h.op.ID, Outcome: "done", Attempt: 1, Identity: seen.Identity, ApprovedPin: seen.Pin, Receipts: seen.Receipts}
	s := plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "destroy", Request: strings.Repeat("a", 64)}
	r := engine.Record{Object: s.Object, Action: "provision", Request: s.Request, Identity: digest("installed"), Creator: "op-install", Attempt: 1, Outcome: "retiring", RetirementID: "op-destroy"}
	job := osJob{hash: strings.Repeat("b", 64), values: object{"marker": "{}", "creator": r.Creator}, parts: map[string][]byte{"fleetIdentity": []byte("fleet")}}
	job.request = object{"identity": object{"object": "guest"}, "address": "192.0.2.10"}
	if registered {
		job.request["registration"] = object{}
		r.Receipts = consumerReceipt(job.request, testConsumer, r.Identity)
	}
	state, err := h.active.Records()
	if err != nil {
		t.Fatal(err)
	}
	state.Records[vm.ID], state.Records[s.ID] = alloc, r
	if err = h.active.Save(state); err != nil {
		t.Fatal(err)
	}
	keys, err := workspace.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	journal := journalMap{s.ID + "/installation@" + attempt(r): keys}
	h.steps = map[string]plan.Step{vm.ID: vm}
	d.outputs, d.run = journal, g
	vm.Action = "destroy"
	return &domainRig{run: g, d: d, job: job, s: s, vm: vm, r: r, alloc: alloc, journal: journal}
}

func (rig *domainRig) remove(t *testing.T, on bool) (engine.Observation, error) {
	t.Helper()
	return rig.d.removeGuest(t.Context(), rig.s, rig.r, rig.job, rig.vm, rig.alloc, on, true)
}

// Proves: MACHINES-68, MACHINES-S28, OS-50, PROVIDERS-7
func TestInstalledDomainDestroyDeletesIt(t *testing.T) {
	rig := newDomainRig(t, true)
	f := rig.run.libvirtFixture
	f.running = true
	seen, on, undefined, err := rig.d.observeGuest(t.Context(), rig.vm, rig.alloc)
	if err != nil || seen.State != "present" || seen.Identity != rig.alloc.Identity || !on || undefined {
		t.Fatal("a running installed domain is not retirable", seen, on, undefined, err)
	}
	applied := rig.vm
	applied.Action = "allocate"
	if again, err := rig.d.domain.Observe(t.Context(), applied, rig.alloc); err != nil || !again.Verified || again.Identity != rig.alloc.Identity || again.Pin != rig.alloc.ApprovedPin || !slices.Equal(again.Receipts, rig.alloc.Receipts) {
		t.Fatal("a done allocation of this build no longer plans unchanged", again, err)
	}
	single := plan.Step{ID: rig.s.ID, Object: rig.s.Object, Action: "destroy", Request: rig.alloc.Request}
	if _, err = rig.d.domain.Observe(t.Context(), single, rig.alloc); !errors.Is(err, diagnostics.ErrMachineOn) {
		t.Fatal("the running exemption reached a domain outside the install step", err)
	}
	pending, err := rig.d.removeGuest(t.Context(), rig.s, rig.r, rig.job, rig.vm, rig.alloc, true, false)
	if err != nil || pending.State != "present" || pending.Identity != rig.r.Identity || pending.Pin == "" || len(rig.run.books) != 0 {
		t.Fatal("preview", pending, err, rig.run.books)
	}
	o, err := rig.remove(t, true)
	want := "managedos/install_destroy.yml,virsh shutdown,substrate/libvirt_machine_destroy.yml"
	if err != nil || o.State != "absent" || !o.Stopped || strings.Join(rig.run.books, ",") != want {
		t.Fatal("removal order", o, err, rig.run.books)
	}
	if f.created || !withdrawn(rig.journal, rig.s, rig.r) {
		t.Fatal("the domain or its consumer outlived the destroy", f.created)
	}
	if after, err := rig.d.retireGuest(t.Context(), rig.s, rig.r, false); err != nil || after.State != "absent" || !after.Stopped {
		t.Fatal("absence not read back", after, err)
	}
}

// Proves: MACHINES-68, PROVIDERS-7, PROVIDERS-8
func TestInstalledDomainDestroyStopsHard(t *testing.T) {
	rig := newDomainRig(t, false)
	rig.run.running = true
	if _, err := rig.remove(t, true); err != nil || strings.Join(rig.run.books, ",") != "virsh destroy,substrate/libvirt_machine_destroy.yml" || rig.run.created {
		t.Fatal(err, rig.run.books)
	}
	rig = newDomainRig(t, false)
	rig.run.running, rig.run.stuck = true, true
	if _, err := rig.remove(t, true); !errors.Is(err, diagnostics.ErrMachineOn) || slices.Contains(rig.run.books, "substrate/libvirt_machine_destroy.yml") || !rig.run.created {
		t.Fatal("deleted a domain that did not stop", err, rig.run.books)
	}
}

// Proves: MACHINES-68, SAFETY-1, SAFETY-2
func TestInstalledDomainDestroyKeepsForeignDomain(t *testing.T) {
	for name, foreign := range map[string]func(*domainRig){
		"other apply":   func(rig *domainRig) { rig.run.markedBy = "op-" + strings.Repeat("d", 32) },
		"custody drift": func(rig *domainRig) { rig.run.drift = true },
		"other receipt": func(rig *domainRig) {
			rig.alloc.Receipts = []engine.Receipt{{Kind: "LibvirtDomain", UID: rig.alloc.Identity, Basis: "other"}}
		},
		"other identity": func(rig *domainRig) {
			rig.alloc.Identity = libvirtID("other", "domain", "guest")
		},
	} {
		rig := newDomainRig(t, false)
		foreign(rig)
		state, err := rig.d.active.Records()
		if err != nil {
			t.Fatal(err)
		}
		state.Records[rig.vm.ID] = rig.alloc
		if err = rig.d.active.Save(state); err != nil {
			t.Fatal(err)
		}
		for _, write := range []bool{false, true} {
			if _, err := rig.d.retireGuest(t.Context(), rig.s, rig.r, write); !errors.Is(err, diagnostics.ErrIdentityMismatch) {
				t.Fatal("retired a domain this context's apply does not own:", name, write, err)
			}
		}
		if len(rig.run.books) != 0 || !rig.run.created {
			t.Fatal("touched a domain this context's apply does not own:", name, rig.run.books)
		}
	}
}

// Proves: MACHINES-75, MACHINES-68, PROVIDERS-23
func TestInterruptedDomainRemovalFinishesOnRerun(t *testing.T) {
	for name, left := range map[string]struct {
		held  bool
		media int
	}{"media": {false, 1}, "storage and media": {true, 1}, "storage": {true, 0}} {
		rig := newDomainRig(t, false)
		rig.run.created, rig.run.held, rig.run.media = false, left.held, left.media
		pending, err := rig.d.Observe(t.Context(), rig.s, rig.r)
		if err != nil || pending.State != "present" || !pending.Verified || pending.Identity != rig.r.Identity || len(rig.run.books) != 0 {
			t.Fatal("the rerun does not plan to finish the interrupted removal:", name, pending, err, rig.run.books)
		}
		single := plan.Step{ID: rig.vm.ID, Object: rig.vm.Object, Action: "destroy", Request: rig.alloc.Request}
		if o, err := rig.d.domain.Observe(t.Context(), single, rig.alloc); err != nil || o.State != "present" || o.Identity != rig.alloc.Identity || !slices.Equal(o.Receipts, rig.alloc.Receipts) {
			t.Fatal("the domain's own removal does not finish:", name, o, err)
		}
		if err = rig.d.Remove(t.Context(), rig.s, rig.r); err != nil || strings.Join(rig.run.books, ",") != "substrate/libvirt_machine_destroy.yml" {
			t.Fatal("the rerun did not run the removal alone:", name, err, rig.run.books)
		}
		if rig.run.held || rig.run.media != 0 {
			t.Fatal("the removal left the domain's storage or media:", name)
		}
		if after, err := rig.d.Observe(t.Context(), rig.s, rig.r); err != nil || after.State != "absent" || !after.Stopped {
			t.Fatal("absence not read back:", name, after, err)
		}
	}
}

// Proves: MACHINES-75, SAFETY-1, OS-54
func TestInterruptedDomainRemovalKeepsWhatItCannotProve(t *testing.T) {
	rig := newDomainRig(t, true)
	rig.run.created, rig.run.media = false, 1
	if _, err := rig.d.retireGuest(t.Context(), rig.s, rig.r, false); !errors.Is(err, registrationUnreachable) {
		t.Fatal("deleted the media of a domain whose consumer is still registered", err)
	}
	rig = newDomainRig(t, false)
	rig.run.created, rig.run.held, rig.run.media = false, true, 1
	rig.alloc.Receipts = []engine.Receipt{{Kind: "LibvirtDomain", UID: rig.alloc.Identity, Basis: "other"}}
	state, err := rig.d.active.Records()
	if err != nil {
		t.Fatal(err)
	}
	state.Records[rig.vm.ID] = rig.alloc
	if err = rig.d.active.Save(state); err != nil {
		t.Fatal(err)
	}
	for _, write := range []bool{false, true} {
		if _, err := rig.d.retireGuest(t.Context(), rig.s, rig.r, write); !errors.Is(err, diagnostics.ErrIdentityMismatch) {
			t.Fatal("removed storage that the allocation record does not prove", write, err)
		}
	}
	if len(rig.run.books) != 0 || rig.run.media != 1 {
		t.Fatal("touched unproved storage", rig.run.books)
	}
	applied := rig.vm
	applied.Action = "allocate"
	rig.run.retiring = nil
	rig.run.created = true
	if _, err = rig.d.domain.Observe(t.Context(), applied, engine.Record{Creator: rig.alloc.Creator}); err != nil || slices.Contains(rig.run.retiring, true) {
		t.Fatal("an apply reading looked for retiring media", err, rig.run.retiring)
	}
}

// Proves: MACHINES-68, OS-54
func TestInstalledDomainGoneBeforeUnregistration(t *testing.T) {
	rig := newDomainRig(t, true)
	rig.run.created = false
	if _, err := rig.d.retireGuest(t.Context(), rig.s, rig.r, false); !errors.Is(err, registrationUnreachable) || !strings.Contains(err.Error(), testConsumer) {
		t.Fatal("a vanished domain hid its registered consumer", err)
	}
	rig = newDomainRig(t, false)
	rig.run.created = false
	if o, err := rig.d.Observe(t.Context(), rig.s, rig.r); err != nil || o.State != "absent" || !o.Stopped {
		t.Fatal(o, err)
	}
	partial := rig.r
	partial.Identity = ""
	if _, err := rig.d.Observe(t.Context(), rig.s, partial); !errors.Is(err, retirementBlocked) {
		t.Fatal("retired an install record that proves no system", err)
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
		t.Fatal("retired a domain whose allocation is unproved", err)
	}
}
