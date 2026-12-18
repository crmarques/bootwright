package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type refusingRunner struct {
	resumeRunner
	refusals *int
}

func (f refusingRunner) Local(_ context.Context, bk runner.Book, _ any) ([]byte, error) {
	f.observes = append(f.observes, bk.Path)
	e := f.evidence(f.job)
	if !f.handoff && !f.done {
		e["private"], e["work"], e["hostKey"] = false, false, ""
	}
	return json.Marshal(object{"evidence": e})
}

func (f refusingRunner) Prepared(ctx context.Context, bk runner.Book, vars any, record func([]byte) error) ([]byte, error) {
	if *f.refusals > 0 {
		*f.refusals--
		return nil, refusedPlay("ssh-policy-host-excluded")
	}
	return f.resumeRunner.Prepared(ctx, bk, vars, record)
}

// Proves: OS-S22, OS-73, OS-70, PLAN-73, SAFETY-63.
func TestAnInstallRefusedBeforeEffectsFailsAndRetriesWithoutAStopProof(t *testing.T) {
	ctx := t.Context()
	d, bmc, _, s := resumeFixture(t)
	refusals := 1
	d.run = refusingRunner{resumeRunner{bmc, d.run.(resumeRunner).job}, &refusals}
	noProof := func(plan.Step, engine.Record) error { return errors.New("safety.unknown-state: no stop proof") }
	state := &engine.State{}
	op := &engine.Operation{ID: "op-install", Command: "apply", Scope: "all", Commit: "base", Plan: &plan.Plan{Steps: []plan.Step{s}}}
	apply := engine.Execution{State: state, CheckStopped: noProof, Operation: op, Drivers: map[string]engine.Driver{s.ID: d}, Save: func(*engine.State) error { return nil }}
	err := apply.Execute(ctx, apply.Preview(ctx, true))
	var stalled *engine.CheckProgress
	if !errors.As(err, &stalled) || stalled.Code != "os.install-refused" || stalled.Cause == "" {
		t.Fatalf("the refusal did not name itself: %v", err)
	}
	if rec := state.Records[s.ID]; rec.Outcome != "failed" || rec.StopRequired || refusals != 0 {
		t.Fatalf("a refusal before effects did not fail the step: %+v", rec)
	}
	retry := engine.Execution{State: state, CheckStopped: noProof, Operation: &engine.Operation{ID: "op-retry", Command: "apply", Scope: "all", Commit: "base", Plan: op.Plan, ReplannedFrom: op.ID},
		Drivers: map[string]engine.Driver{s.ID: d}, Save: func(*engine.State) error { return nil }}
	decisions := retry.Preview(ctx, true)
	if decisions[0].Decision != "create" || decisions[0].Continuation != "retry" {
		t.Fatalf("the refused install does not retry: %+v", decisions[0])
	}
	if err := retry.Execute(ctx, decisions); err != nil {
		t.Fatal(err)
	}
	if rec := state.Records[s.ID]; rec.Outcome != "done" || rec.Attempt != 2 || len(bmc.resumes) != 1 || bmc.resumes[0] != "retry" {
		t.Fatalf("the retry did not install: %+v %v", rec, bmc.resumes)
	}
}

func refusedPlay(reason string) error {
	return fmt.Errorf("install: %w", &runner.PlayError{Ending: protocol.Named, Exit: "exit status 2", Reason: protocol.NewText(reason)})
}

func refusalInstall(t *testing.T) (osInstall, plan.Step, engine.Record, osJob) {
	t.Helper()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	s := plan.Step{ID: "Machine/metal-01", Request: "request-a"}
	r := engine.Record{Creator: "op-a", Attempt: 1, Request: s.Request, Outcome: "unknown"}
	j := osJob{hash: "digest-a", pin: "pin-a", values: object{}}
	j.request = object{"address": "192.0.2.10"}
	return osInstall{runtime: &runtime{active: c}, name: "metal-01", profile: &api.MachineInstallProfileSpec{Installer: &api.OSInstaller{}}}, s, r, j
}

func untouchedEvidence(j osJob) object {
	return object{"request": j.hash, "address": j.request["address"], "power": "Off", "marker": "", "hostKey": "", "media": "", "image": false, "private": false, "work": false,
		"resume": map[string]any{"handoff": false, "started": false, "poweredOn": false, "failed": false, "media": "none"}}
}

// Proves: OS-73.
func TestOnlyTheRolesPreEffectRefusalsAreNamedBeforeEffects(t *testing.T) {
	for _, reason := range preEffectRefusals {
		if _, got, ok := preEffectRefusal(refusedPlay(reason)); !ok || got != reason {
			t.Fatalf("%s: %q %v", reason, got, ok)
		}
	}
	for _, err := range []error{
		refusedPlay("installer-unfinished"),
		refusedPlay("media-trust-unavailable"),
		&runner.PlayError{Ending: protocol.FailedExit, Reason: protocol.NewText("ssh-policy-unavailable")},
		errors.New("ssh-policy-unavailable"),
	} {
		if _, _, ok := preEffectRefusal(err); ok {
			t.Fatalf("%v was taken for a refusal before effects", err)
		}
	}
}

// Proves: OS-73, OUTPUT-33.
func TestARefusalKeepsItsCodeAndCauseForItsAttempt(t *testing.T) {
	d, s, r, _ := refusalInstall(t)
	err := d.recordRefusal(s, r, refusedPlay("ssh-policy-host-excluded"))
	var cause interface{ ActionCause() string }
	if !errors.Is(err, diagnostics.ErrInstallRefused) || !errors.As(err, &cause) || cause.ActionCause() == "" {
		t.Fatalf("the refusal lost its code or cause: %v", err)
	}
	retry := r
	retry.Attempt = 2
	if err := d.recordRefusal(s, retry, refusedPlay("tooling-not-installed")); !errors.Is(err, diagnostics.ErrInstallRefused) {
		t.Fatalf("a retry could not keep its own refusal: %v", err)
	}
	other := errors.New("the play ended")
	if got := d.recordRefusal(s, r, other); got != other {
		t.Fatalf("an unnamed failure was recorded as a refusal: %v", got)
	}
}

// Proves: OS-73, OS-S22, SAFETY-62.
func TestARefusedInstallFailsOnlyWhenNothingOfItIsObserved(t *testing.T) {
	d, s, r, j := refusalInstall(t)
	if _, refused, err := d.refusedAttempt(s, r, j, untouchedEvidence(j), installUnverified); refused || err != nil {
		t.Fatalf("an attempt with no recorded refusal was answered: %v %v", refused, err)
	}
	if err := d.recordRefusal(s, r, refusedPlay("ssh-policy-host-excluded")); !errors.Is(err, diagnostics.ErrInstallRefused) {
		t.Fatal(err)
	}
	o, refused, err := d.refusedAttempt(s, r, j, untouchedEvidence(j), installUnverified)
	if err != nil || !refused || o.State != "absent" || !o.Stopped || !o.RetrySafe || o.Pin != j.pin {
		t.Fatalf("an untouched refused attempt did not fail: %+v %v %v", o, refused, err)
	}
	touched := map[string]any{"request": "digest-b", "address": "192.0.2.11", "power": "On", "marker": "{}", "hostKey": "ecdsa-sha2-nistp256 AAAA", "media": "boot.iso", "image": true, "private": true, "work": true}
	for field, value := range touched {
		e := untouchedEvidence(j)
		e[field] = value
		if _, refused, _ := d.refusedAttempt(s, r, j, e, installUnverified); refused {
			t.Fatalf("%s observed still failed the step", field)
		}
	}
	for field, value := range map[string]any{"handoff": true, "started": true, "poweredOn": true, "media": "own"} {
		e := untouchedEvidence(j)
		e["resume"].(map[string]any)[field] = value
		if _, refused, _ := d.refusedAttempt(s, r, j, e, installUnverified); refused {
			t.Fatalf("the %s record of the attempt still failed the step", field)
		}
	}
	e := untouchedEvidence(j)
	delete(e, "resume")
	if _, refused, _ := d.refusedAttempt(s, r, j, e, installUnverified); refused {
		t.Fatal("an installer attempt without its resume records failed the step")
	}
	for _, outcome := range []string{"done", "failed"} {
		rec := r
		rec.Outcome = outcome
		if _, refused, _ := d.refusedAttempt(s, rec, j, untouchedEvidence(j), installUnverified); refused {
			t.Fatalf("a %s record was answered as refused", outcome)
		}
	}
	if _, refused, _ := d.refusedAttempt(s, r, j, nil, installUnverified); refused {
		t.Fatal("an unread observation failed the step")
	}
}

// Proves: OS-73, OS-70, OS-71.
func TestARefusedContinuationOfAnInstalledDiskNeverFails(t *testing.T) {
	d, s, r, j := refusalInstall(t)
	for _, mode := range []string{"proved", "installed", "await", "answer"} {
		rec := r
		rec.Attempt, rec.Continuation = 2, mode
		_ = d.recordRefusal(s, rec, refusedPlay("ssh-policy-host-excluded"))
		if _, refused, _ := d.refusedAttempt(s, rec, j, untouchedEvidence(j), installUnverified); refused {
			t.Fatalf("a refused %s continuation failed the step", mode)
		}
	}
	retry := r
	retry.Attempt, retry.Continuation = 2, "retry"
	_ = d.recordRefusal(s, retry, refusedPlay("ssh-policy-host-excluded"))
	if _, refused, _ := d.refusedAttempt(s, retry, j, untouchedEvidence(j), installUnverified); !refused {
		t.Fatal("a retry refused before effects did not fail")
	}
	if err := d.journal().SaveOutputs(s.ID+"/marker", installAttempt(r), map[string][]byte{"marker": []byte(`{"machine":"metal-01"}`)}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"retry", "proved"} {
		rec := r
		rec.Attempt, rec.Continuation = 2, mode
		_ = d.recordRefusal(s, rec, refusedPlay("ssh-policy-host-excluded"))
		if _, refused, _ := d.refusedAttempt(s, rec, j, untouchedEvidence(j), installUnverified); refused {
			t.Fatalf("a refused %s continuation over a saved owner mark failed the step", mode)
		}
	}
}

// Proves: OS-73, SAFETY-62.
func TestACloneOrSeedRefusalStaysUnknown(t *testing.T) {
	d, s, r, j := refusalInstall(t)
	d.profile = &api.MachineInstallProfileSpec{VSphereClone: &api.VSphereClone{Template: "/inventory/templates/linux"}}
	_ = d.recordRefusal(s, r, refusedPlay("ssh-policy-host-excluded"))
	e := untouchedEvidence(j)
	delete(e, "resume")
	for _, evidence := range []object{e, untouchedEvidence(j)} {
		if _, refused, _ := d.refusedAttempt(s, r, j, evidence, installUnverified); refused {
			t.Fatal("a vSphere clone that the next apply cannot retry failed the step")
		}
	}
	d.profile = &api.MachineInstallProfileSpec{Installer: &api.OSInstaller{}}
	j.request["cloudInit"] = object{}
	if _, refused, _ := d.refusedAttempt(s, r, j, untouchedEvidence(j), installUnverified); refused {
		t.Fatal("a cloud-init seed that the next apply cannot retry failed the step")
	}
}

// Proves: OS-73, OS-70, SAFETY-56.
func TestARefusalLostWithItsCommandContinuesWithRetry(t *testing.T) {
	d, bmc, journal, s := resumeFixture(t)
	refusals := 0
	d.run = refusingRunner{resumeRunner{bmc, d.run.(resumeRunner).job}, &refusals}
	r := lostRecord()
	saveInstallKeys(t, journal, s, r)
	o, err := d.Observe(t.Context(), s, r)
	if err != nil || o.State != "partial" || o.Continuation != "retry" || !o.Stopped || !o.RetrySafe {
		t.Fatalf("an unknown attempt that another run refused does not retry: %+v %v", o, err)
	}
	d.refused.Store(refusalKey(s, r), true)
	if o, err = d.Observe(t.Context(), s, r); err != nil || o.State != "absent" || !o.Stopped {
		t.Fatalf("this run's own refusal did not fail the step: %+v %v", o, err)
	}
}
