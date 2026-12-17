package engine

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/plan"
)

type markedFixture struct {
	mark, creator string
	claimed       bool
	acts          int
	saved         []Record
}

func (f *markedFixture) Observe(_ context.Context, s plan.Step, r Record) (Observation, error) {
	o := Observation{State: "present", Identity: "native-" + s.ID, Pin: "native-" + s.ID, Verified: true, Claimed: f.claimed}
	if r.Creator == "" && (f.mark != "" || f.creator != "") {
		o.TakeBack = &TakeBack{Mark: f.mark, Creator: f.creator}
	}
	return o, nil
}

func (f *markedFixture) Act(context.Context, plan.Step, Record) error {
	f.acts++
	return nil
}

func takeBackRun(f *markedFixture, action string) Execution {
	p := &plan.Plan{Steps: []plan.Step{{ID: "pool", Object: "CephPool/fdf-hub-west-rbd", Action: action, Request: "r1"}}}
	e := Execution{State: &State{}, Operation: &Operation{ID: "op-new", Plan: p}, Drivers: map[string]Driver{"pool": f}}
	e.Save = func(s *State) error {
		f.saved = append(f.saved, s.Records["pool"])
		return nil
	}
	return e
}

// Proves: SAFETY-2, SAFETY-8
func TestPresentWithoutRecordIsForeign(t *testing.T) {
	ctx := t.Context()
	for _, action := range []string{"configure", "provision", "install", ""} {
		f := &markedFixture{}
		e := takeBackRun(f, action)
		preview := e.Preview(ctx, true)
		if preview[0].Decision != "blocked" || preview[0].Reason != "safety.foreign" || preview[0].TakeBack != nil {
			t.Fatal(action, preview)
		}
		forced := []Decision{{Step: "pool", Decision: "unchanged", Pin: "native-pool"}}
		if err := e.Execute(ctx, forced); err == nil || f.acts != 0 || e.State.Records["pool"].Identity != "" {
			t.Fatal(action, err, e.State.Records)
		}
	}
	for _, f := range []*markedFixture{{mark: "ctx-a"}, {creator: "op-old"}} {
		if d := takeBackRun(f, "configure").Preview(ctx, true)[0]; d.Reason != "safety.foreign" {
			t.Fatal("a take back without both mark and creation", d)
		}
	}
	claimed := takeBackRun(&markedFixture{claimed: true}, "provision").Preview(ctx, true)[0]
	verified := takeBackRun(&markedFixture{}, "verify").Preview(ctx, true)[0]
	if claimed.Decision == "blocked" || verified.Decision == "blocked" {
		t.Fatal(claimed, verified)
	}
}

// Proves: SAFETY-9, SAFETY-10, SAFETY-11, SAFETY-S7, PLAN-S21
func TestTakeBackRecordsFirst(t *testing.T) {
	ctx := t.Context()
	f := &markedFixture{mark: "ctx-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", creator: "op-old"}
	e := takeBackRun(f, "configure")
	preview := e.Preview(ctx, true)
	want := TakeBack{Identity: "native-pool", Mark: f.mark, Creator: "op-old"}
	if d := preview[0]; d.Decision != "record" || d.TakeBack == nil || *d.TakeBack != want {
		t.Fatal(preview)
	}
	for _, unaccepted := range [][]Decision{
		{{Step: "pool", Decision: "record", Pin: "native-pool"}},
		{{Step: "pool", Decision: "prepare", Pin: "native-pool"}},
		{{Step: "pool", Decision: "record", Pin: "native-pool", TakeBack: &TakeBack{Identity: "native-pool", Mark: f.mark, Creator: "op-other"}}},
	} {
		if err := e.Execute(ctx, unaccepted); err == nil || f.acts != 0 || e.State.Records["pool"].Outcome != "" {
			t.Fatal("take back without its accepted effect", err, e.State.Records)
		}
	}
	f.saved = nil
	if err := e.Execute(ctx, preview); err != nil {
		t.Fatal(err)
	}
	r := e.State.Records["pool"]
	if f.acts != 0 || r.Outcome != "done" || r.Identity != "native-pool" || r.Creator != "op-old" || r.Request != "r1" {
		t.Fatal(f.acts, r)
	}
	if len(f.saved) < 2 || f.saved[1].Identity != "native-pool" {
		t.Fatal("the take back is not the first record", f.saved)
	}
	if d := e.Preview(ctx, true)[0]; d.Decision != "unchanged" || d.TakeBack != nil {
		t.Fatal(d)
	}
}
