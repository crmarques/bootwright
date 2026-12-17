package providers

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type narrowingDriver struct{ o engine.Observation }

func (n narrowingDriver) Observe(context.Context, plan.Step, engine.Record) (engine.Observation, error) {
	return n.o, nil
}

func (narrowingDriver) Act(context.Context, plan.Step, engine.Record) error { return nil }

func narrowingDecision(t *testing.T, r engine.Record, o engine.Observation) engine.Decision {
	t.Helper()
	id := "CephCluster/store"
	state := &engine.State{Records: map[string]engine.Record{id: r}}
	step := plan.Step{ID: id, Object: id, Action: "install", Request: "req"}
	run := engine.Execution{State: state, Operation: &engine.Operation{ID: "plan", Command: "plan", Scope: "all", Plan: &plan.Plan{Steps: []plan.Step{step}}},
		Drivers: map[string]engine.Driver{id: narrowingDriver{o}}, Save: func(*engine.State) error { return nil }}
	decisions := run.Preview(t.Context(), true)
	if len(decisions) != 1 {
		t.Fatal(decisions)
	}
	return decisions[0]
}

// Proves: CEPH-94
func TestCephNarrowingJoinsListenerDrift(t *testing.T) {
	live := object{"sshNarrowing": object{"pending": true, "dropped": object{}}}
	r := engine.Record{Outcome: "done", Identity: "fsid-1", Request: "req", ApprovedPin: "pin"}
	signed := engine.Observation{State: "present", Identity: "fsid-1", Pin: "pin", LiveDrift: true, Note: "Add the dashboard sign-on of CephCluster/store"}
	o := pendingChanges(signed, r, "store", live, false, true)
	want := "Add the dashboard sign-on of CephCluster/store; Narrow cephadm's SSH sessions of CephCluster/store to the image's crypto policy; " +
		"Narrow the listener sources of CephCluster/store"
	if o.State != "present" || o.Verified || !o.LiveDrift || o.Note != want {
		t.Fatal("pending sign-on, narrowing and listener changes must plan one update naming each", o)
	}
	if d := narrowingDecision(t, r, o); d.Decision != "update" {
		t.Fatal(d)
	}
	plain := engine.Observation{State: "present", Verified: true, Identity: "fsid-1", Pin: "pin"}
	if o := pendingChanges(plain, r, "store", object{"sshNarrowing": object{"pending": false, "dropped": object{}}}, true, true); !o.LiveDrift ||
		o.Note != "Narrow cephadm's SSH sessions of CephCluster/store to the image's crypto policy; Narrow the listener sources of CephCluster/store" {
		t.Fatal("a host profile pending with listener drift must name both", o)
	}
	if o := pendingChanges(plain, r, "store", object{"sshNarrowing": object{"pending": false, "dropped": object{}}}, false, true); o.Note != "Narrow the listener sources of CephCluster/store" {
		t.Fatal("listener drift alone keeps its own note", o)
	}
	interrupted := r
	interrupted.Outcome = "unknown"
	again := pendingChanges(plain, interrupted, "store", live, false, true)
	if again.State != "partial" || !again.Stopped || !again.RetrySafe {
		t.Fatal("an interrupted combined update must resume", again)
	}
	if d := narrowingDecision(t, interrupted, again); d.Decision != "create" {
		t.Fatal(d)
	}
}

// Proves: CEPH-94, CEPH-S22
func TestCephNarrowingPlansAnUpdate(t *testing.T) {
	live := object{"sshNarrowing": object{"pending": true, "dropped": object{"KexAlgorithms": []any{"mlkem768x25519-sha256"}}}}
	pending, dropped := narrowingOf(live)
	if !pending {
		t.Fatal("an old-shape cluster must read as pending")
	}
	r := engine.Record{Outcome: "done", Identity: "fsid-1", Request: "req", ApprovedPin: "pin"}
	o := narrowingObservation(engine.Observation{State: "present", Verified: true, Identity: "fsid-1", Pin: "pin"}, r, "store", dropped)
	if o.State != "present" || o.Verified || !o.LiveDrift || !strings.Contains(o.Note, "KexAlgorithms mlkem768x25519-sha256") {
		t.Fatal("a pending narrowing of a done cluster must plan an update naming the left-out names", o)
	}
	if d := narrowingDecision(t, r, o); d.Decision != "update" {
		t.Fatal("the narrowing must plan an update, not a refusal", d)
	}
	interrupted := r
	interrupted.Outcome = "unknown"
	again := narrowingObservation(o, interrupted, "store", dropped)
	if again.State != "partial" || !again.Stopped || !again.RetrySafe || again.Pin != "pin" {
		t.Fatal("an interrupted narrowing must be retryable", again)
	}
	if d := narrowingDecision(t, interrupted, again); d.Decision != "create" {
		t.Fatal("an interrupted narrowing must resume at the next apply", d)
	}
	if pending, _ := narrowingOf(object{"sshNarrowing": object{"pending": false, "dropped": object{}}}); pending {
		t.Fatal("a narrowed cluster is not pending")
	}
	if note := narrowingNote("store", object{}, false); note != "" {
		t.Fatal("a narrowed cluster that drops nothing needs no note", note)
	}
}
