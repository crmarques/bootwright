package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type observedBook struct {
	evidence object
	books    []string
}

func (b *observedBook) Local(_ context.Context, book runner.Book, _ any) ([]byte, error) {
	b.books = append(b.books, book.Path)
	return json.Marshal(object{"evidence": b.evidence})
}

func (b *observedBook) Prepared(context.Context, runner.Book, any, func([]byte) error) ([]byte, error) {
	return nil, errors.New("an observation never applies")
}

func refusedPlay(reason string) error {
	return fmt.Errorf("install: %w", &runner.PlayError{Ending: protocol.Named, Exit: "exit status 2", Reason: protocol.NewText(reason)})
}

func refusalInstall(t *testing.T, run preparingRunner) (osInstall, plan.Step, engine.Record) {
	t.Helper()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := workspace.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	s := plan.Step{ID: "Machine/metal-01", Request: "request-a"}
	r := engine.Record{Creator: "op-a", Attempt: 1, Request: s.Request}
	if err = c.SaveOutputs(s.ID+"/installation", attempt(r), keys); err != nil {
		t.Fatal(err)
	}
	return osInstall{runtime: &runtime{active: c}, run: run, name: "metal-01"}, s, r
}

func untouchedEvidence(hash string) object {
	return object{"request": hash, "power": "Off", "marker": "", "hostKey": "", "media": "", "image": false, "private": false, "work": false}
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
func TestARefusalBeforeEffectsAdmitsOnlyTheNextAttempt(t *testing.T) {
	d, s, r := refusalInstall(t, nil)
	if _, admitted, err := d.admitsAttempt(s, engine.Record{Creator: "op-a", Attempt: 2, Request: s.Request}); err != nil || admitted {
		t.Fatalf("a second attempt acted after no refusal: %v %v", admitted, err)
	}
	err := d.recordRefusal(s, r, refusedPlay("ssh-policy-host-excluded"))
	var cause interface{ ActionCause() string }
	if !errors.Is(err, diagnostics.ErrInstallRefused) || !errors.As(err, &cause) || cause.ActionCause() == "" {
		t.Fatalf("the refusal lost its code or cause: %v", err)
	}
	next := engine.Record{Creator: "op-a", Attempt: 2, Request: s.Request}
	prior, admitted, err := d.admitsAttempt(s, next)
	if err != nil || !admitted || prior.Attempt != 1 || attempt(prior) != attempt(r) {
		t.Fatalf("the attempt after a refusal is not admitted: %+v %v %v", prior, admitted, err)
	}
	if _, admitted, _ := d.admitsAttempt(s, engine.Record{Creator: "op-a", Attempt: 3, Request: s.Request}); admitted {
		t.Fatal("a refusal admitted an attempt beyond the next")
	}
	other := errors.New("the play ended")
	if got := d.recordRefusal(s, next, other); got != other {
		t.Fatalf("an unnamed failure was recorded as a refusal: %v", got)
	}
}

// Proves: OS-73, SAFETY-62.
func TestARefusedInstallIsRetrySafeOnlyWhenNothingOfItIsObserved(t *testing.T) {
	run := &observedBook{}
	d, s, r := refusalInstall(t, run)
	j := osJob{hash: "digest-a", pin: "pin-a", values: object{}}
	if _, refused, err := d.refusedAttempt(t.Context(), s, r, j); refused || err != nil || len(run.books) != 0 {
		t.Fatalf("an attempt with no recorded refusal was answered: %v %v", refused, err)
	}
	if err := d.recordRefusal(s, r, refusedPlay("tooling-not-installed")); !errors.Is(err, diagnostics.ErrInstallRefused) {
		t.Fatal(err)
	}
	run.evidence = untouchedEvidence(j.hash)
	o, refused, err := d.refusedAttempt(t.Context(), s, r, j)
	if err != nil || !refused || o.State != "absent" || !o.Stopped || !o.RetrySafe || o.Pin != j.pin || len(run.books) != 1 || run.books[0] != "managedos/install_observe.yml" {
		t.Fatalf("an untouched refused attempt is not retry-safe: %+v %v %v %v", o, refused, err, run.books)
	}
	for field, value := range map[string]any{"request": "digest-b", "power": "On", "marker": "{}", "hostKey": "ecdsa-sha2-nistp256 AAAA", "media": "boot.iso", "image": true, "private": true, "work": true} {
		run.evidence = untouchedEvidence(j.hash)
		run.evidence[field] = value
		o, refused, err := d.refusedAttempt(t.Context(), s, r, j)
		var remedy engine.Remedy
		if !refused || o.Stopped || o.RetrySafe || !errors.As(err, &remedy) || !errors.Is(err, installUnverified) {
			t.Fatalf("%s observed did not keep the step blocked: %+v %v", field, o, err)
		}
	}
	done := r
	done.Outcome = "done"
	if _, refused, _ := d.refusedAttempt(t.Context(), s, done, j); refused {
		t.Fatal("a done install was answered as refused")
	}
}
