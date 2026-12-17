package providers

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/trust"
	"github.com/crmarques/bootwright/internal/workspace"
)

type hardwareHost struct {
	addresses []string
	uuid      string
	fail      error
	books     []string
}

func (h *hardwareHost) Remote(_ context.Context, _ runner.SSH, book runner.Book, variables any) ([]byte, error) {
	h.books = append(h.books, book.Path)
	if h.fail != nil {
		return nil, h.fail
	}
	vars := variables.(object)
	req := vars["bootwright_machine_hardware_request"].(object)
	if req["version"] != "machine-hardware-v1" || req["placement"].(object)["connection"] != "ssh" {
		return nil, errors.New("unexpected request")
	}
	return json.Marshal(object{"evidence": object{"addresses": h.addresses, "uuid": h.uuid, "postcondition": true,
		"request": vars["bootwright_machine_hardware_digest"], "version": "machine-hardware-evidence-v1"}})
}

type claimProbe struct {
	store workspace.Store
	claim *workspace.MachineClaim
	acted bool
	held  bool
}

func (p *claimProbe) Observe(context.Context, plan.Step, engine.Record) (engine.Observation, error) {
	if p.acted {
		return engine.Observation{State: "present", Identity: "probe", Verified: true}, nil
	}
	return engine.Observation{State: "absent", Stopped: true}, nil
}

func (p *claimProbe) Act(context.Context, plan.Step, engine.Record) error {
	held, err := p.store.CheckClaim(*p.claim)
	p.acted, p.held = true, held && err == nil
	return nil
}

func testHostKey(t *testing.T) trust.HostKey {
	key, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32)).Public())
	if err != nil {
		t.Fatal(err)
	}
	host, err := trust.ParseAuthorizedKey(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))))
	if err != nil {
		t.Fatal(err)
	}
	return host
}

// Proves: SAFETY-14, SAFETY-15, SAFETY-58, SAFETY-S17
func TestProvidedMachineClaimsBeforeAnyEffect(t *testing.T) {
	ctx := t.Context()
	key := testHostKey(t)
	machine := plan.Step{ID: "Machine/ceph-04", Object: "Machine/ceph-04", Action: "verify", Request: strings.Repeat("a", 64)}
	addon := plan.Step{ID: "AddonBinding/tuned on Machine/ceph-04/apply", Object: "AddonBinding/tuned", Target: machine.ID, Action: "ansible", Needs: []string{machine.ID}, Request: strings.Repeat("b", 64)}
	bmc := workspace.MachineClaim{Context: "ctx-lab", Machine: "Machine/srv", Endpoint: "https://bmc.example.test/redfish/v1/Systems/1", UUID: "22222222-2222-2222-2222-222222222222", Serial: "SYN-2", Addresses: []string{"00:00:5e:00:53:02"}}
	setup := func(store workspace.Store, host *hardwareHost) (engine.Execution, *providedMachine, *claimProbe) {
		d := &providedMachine{remoteAccess: remoteAccess{host: runner.SSH{Address: "192.0.2.14", Port: 22, User: "lifecycle", Sudo: true, HostKey: key}},
			check: func(context.Context) error { return nil }, run: host, store: store, owner: "ctx-prod", name: "ceph-04"}
		probe := &claimProbe{store: store, claim: &workspace.MachineClaim{Context: "ctx-prod", Machine: machine.ID, UUID: host.uuid, Addresses: host.addresses}}
		run := engine.Execution{Operation: &engine.Operation{ID: "op", Plan: &plan.Plan{Steps: []plan.Step{machine, addon}}}, State: &engine.State{},
			Drivers: map[string]engine.Driver{machine.ID: d, addon.ID: probe}, Save: func(*engine.State) error { return nil }}
		return run, d, probe
	}

	store := workspace.Store{Root: t.TempDir()}
	host := &hardwareHost{addresses: []string{"00:00:5e:00:53:01", "00:00:5e:00:53:02"}, uuid: "11111111-1111-1111-1111-111111111111"}
	run, _, probe := setup(store, host)
	decisions := run.Preview(ctx, true)
	if decisions[0].Decision != "record" || decisions[1].Decision != "create" {
		t.Fatal(decisions)
	}
	if held, err := store.CheckClaim(*probe.claim); err != nil || held {
		t.Fatal("a preview took the claim", held, err)
	}
	if err := run.Execute(ctx, decisions); err != nil {
		t.Fatal(err)
	}
	if !probe.acted || !probe.held || host.books[0] != "machine/hardware_observe.yml" {
		t.Fatal("the add-on ran before the claim", probe, host.books)
	}
	rec := run.State.Records[machine.ID]
	claimed := engine.Receipt{Kind: "HardwareClaim", Name: "ceph-04", UID: probe.claim.Identity(), Basis: key.Fingerprint()}
	if rec.Identity != key.Fingerprint() || len(rec.Receipts) != 1 || rec.Receipts[0] != claimed || RecordedClaim(rec) != probe.claim.Identity() {
		t.Fatal("record does not carry the claim", rec)
	}
	if err := store.TakeClaim(bmc); err != diagnostics.ErrClaimedElsewhere {
		t.Fatal("a BMC claim took a server used over SSH", err)
	}
	if err := store.ReleaseRecorded("ctx-prod", rec.Object, RecordedClaim(rec)); err != nil {
		t.Fatal(err)
	}
	if err := store.TakeClaim(bmc); err != nil {
		t.Fatal("forget kept the claim", err)
	}

	run, _, probe = setup(store, host)
	if d := run.Preview(ctx, true)[0]; d.Decision != "blocked" || d.Reason != "safety.claimed-elsewhere" {
		t.Fatal("an SSH claim took a server driven through its BMC", d)
	}
	if probe.acted {
		t.Fatal("acted on a claimed server")
	}

	changed := &hardwareHost{addresses: []string{"00:00:5e:00:53:09"}, uuid: host.uuid}
	_, d, _ := setup(workspace.Store{Root: t.TempDir()}, changed)
	if _, err := d.Observe(ctx, machine, rec); err != diagnostics.ErrIdentityMismatch {
		t.Fatal("accepted changed hardware", err)
	}

	// A Machine recorded before it had a claim keeps its identity and takes the claim.
	unclaimed := workspace.Store{Root: t.TempDir()}
	run, _, probe = setup(unclaimed, host)
	run.State.Records = map[string]engine.Record{machine.ID: {Object: machine.ID, Action: machine.Action, Request: machine.Request, Identity: key.Fingerprint(), Outcome: "done"}}
	decisions = run.Preview(ctx, true)
	if decisions[0].Decision != "unchanged" {
		t.Fatal("an unclaimed record did not plan its claim", decisions[0])
	}
	if err := run.Execute(ctx, decisions); err != nil {
		t.Fatal(err)
	}
	if held, err := unclaimed.CheckClaim(*probe.claim); err != nil || !held || !probe.held {
		t.Fatal("apply left an unclaimed record unclaimed", held, err)
	}
	if got := run.State.Records[machine.ID]; got.Identity != key.Fingerprint() || RecordedClaim(got) != probe.claim.Identity() {
		t.Fatal("claim receipt missing", got)
	}

	unread := &hardwareHost{fail: errors.New("interfaces unreadable")}
	run, _, _ = setup(workspace.Store{Root: t.TempDir()}, unread)
	if d := run.Preview(ctx, true)[0]; d.Decision != "blocked" || d.Reason != "safety.unknown-state" {
		t.Fatal("claimed an unread server", d)
	}
	empty := &hardwareHost{}
	run, _, _ = setup(workspace.Store{Root: t.TempDir()}, empty)
	if d := run.Preview(ctx, true)[0]; d.Decision != "blocked" {
		t.Fatal("claimed a server with no hardware identity", d)
	}
}
