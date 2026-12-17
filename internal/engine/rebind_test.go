package engine

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/plan"
)

func rebindFixture() (*State, *Operation) {
	p := &plan.Plan{Steps: []plan.Step{{ID: "Secret/bmc", Object: "Secret/bmc"}, {ID: "BareMetalHost/r1", Object: "BareMetalHost/r1", Needs: []string{"Secret/bmc"}}}}
	old := &Operation{Command: "apply", ID: "op-1", Commit: "c", Plan: p, SecretVersions: map[string]string{"bmc": "v1", "key": "k1"}}
	return &State{Last: old, Records: map[string]Record{"BareMetalHost/r1": {Outcome: "unknown"}}}, old
}

func continuation(old *Operation) *Operation {
	next := *old
	next.ID, next.ContinuedFrom = "op-2", old.PlanID()
	next.SecretVersions = map[string]string{"bmc": "v1", "key": "k1"}
	next.Rebound = slices.Clone(old.Rebound)
	return &next
}

// Proves: APPLY-26
func TestContinuationMovesAPinOnlyThroughARecordedRebind(t *testing.T) {
	state, old := rebindFixture()
	next := continuation(old)
	next.SecretVersions["bmc"] = "v2"
	if state.checkPlan(next) == nil {
		t.Fatal("a pin moved without a recorded rebind")
	}
	next.Rebound = []Rebind{{Secret: "bmc", Previous: "v1", Next: "v2"}}
	if err := state.checkPlan(next); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Rebind{
		{Secret: "bmc", Previous: "v0", Next: "v2"},
		{Secret: "bmc", Previous: "v1", Next: "v3"},
		{Secret: "bmc", Previous: "v1", Next: "v1"},
		{Secret: "key", Previous: "k1", Next: "v2"},
	} {
		next.Rebound = []Rebind{bad}
		if state.checkPlan(next) == nil {
			t.Fatal("accepted", bad)
		}
	}
	next.Rebound = []Rebind{{Secret: "bmc", Previous: "v1", Next: "v2"}}
	next.SecretVersions["key"] = "k2"
	if state.checkPlan(next) == nil {
		t.Fatal("a rebind moved a second pin")
	}
}

// Proves: APPLY-26
func TestALaterContinuationKeepsTheRecordedRebind(t *testing.T) {
	state, old := rebindFixture()
	old.SecretVersions["bmc"] = "v2"
	old.Rebound = []Rebind{{Secret: "bmc", Previous: "v1", Next: "v2"}}
	next := continuation(old)
	next.SecretVersions["bmc"] = "v2"
	if err := state.checkPlan(next); err != nil {
		t.Fatal(err)
	}
	next.Rebound = nil
	if state.checkPlan(next) == nil {
		t.Fatal("dropped a recorded rebind")
	}
	next.Rebound = []Rebind{{Secret: "bmc", Previous: "v1", Next: "v2"}, {Secret: "bmc", Previous: "v2", Next: "v3"}}
	next.SecretVersions["bmc"] = "v3"
	if err := state.checkPlan(next); err != nil {
		t.Fatal("a second rotation needs its own rebind", err)
	}
	next.Rebound = append(next.Rebound, Rebind{Secret: "bmc", Step: "BareMetalHost/r1", Previous: "v0", Next: "v9"})
	if err := state.checkPlan(next); err != nil {
		t.Fatal("a removal's step rebind is not a continuation pin", err)
	}
}

// Proves: APPLY-26
func TestARebindIsRecordedBeforeTheFirstEffect(t *testing.T) {
	state, old := rebindFixture()
	old.Plan = &plan.Plan{Steps: []plan.Step{{ID: "Secret/bmc", Object: "Secret/bmc", Request: "s"}, {ID: "BareMetalHost/r1", Object: "BareMetalHost/r1", Request: "h", Needs: []string{"Secret/bmc"}}}}
	next := continuation(old)
	next.SecretVersions["bmc"] = "v2"
	next.Rebound = []Rebind{{Secret: "bmc", Previous: "v1", Next: "v2"}}
	var saved []*Operation
	host := &fixture{state: "absent"}
	e := Execution{State: state, Operation: next, Drivers: map[string]Driver{"Secret/bmc": &fixture{state: "present"}, "BareMetalHost/r1": host}, Save: func(s *State) error {
		if host.calls == 0 {
			saved = append(saved, s.Last)
		}
		return nil
	}}
	state.Records = map[string]Record{"Secret/bmc": {Outcome: "done", Identity: "Secret/bmc", Request: "s"}}
	if err := e.Execute(t.Context(), e.Preview(t.Context(), true)); err != nil {
		t.Fatal(err)
	}
	if len(saved) == 0 || saved[0] != next || len(saved[0].Rebound) != 1 || host.calls != 1 {
		t.Fatal("rebind not recorded before the effect", saved)
	}
	if state.Records["BareMetalHost/r1"].Pins["bmc"] != "v2" {
		t.Fatal("step did not record the rebound version")
	}
}

// Installed records: an operation and a done record written before rebinds
// existed decode, continue and plan unchanged.
func TestARecordWithoutRebindsPlansUnchanged(t *testing.T) {
	data := []byte(`{"last":{"command":"apply","account":"tester","started":"2026-12-16T00:00:00Z","secretVersions":{"bmc":"v1"},"commits":{"blueprint":"c"},"id":"op-1","commit":"c","scope":"[null,false]","plan":{"steps":[{"id":"Secret/bmc","object":"Secret/bmc","request":"s"},{"id":"BareMetalHost/r1","object":"BareMetalHost/r1","request":"h","needs":["Secret/bmc"]}]},"complete":false},"records":{"Secret/bmc":{"outcome":"done","identity":"Secret/bmc","request":"s","pins":{"bmc":"v1"}},"BareMetalHost/r1":{"outcome":"done","identity":"BareMetalHost/r1","request":"h","pins":{"bmc":"v1"}}}}`)
	var state State
	if err := json.Unmarshal(data, &state); err != nil || state.Last.Rebound != nil {
		t.Fatal(err)
	}
	copied := *state.Last
	copied.ID, copied.ContinuedFrom = "op-2", state.Last.ID
	next := &copied
	e := Execution{State: &state, Operation: next, Drivers: map[string]Driver{"Secret/bmc": &fixture{state: "present"}, "BareMetalHost/r1": &fixture{state: "present"}}, Save: func(*State) error { return nil }}
	decisions := e.Preview(t.Context(), true)
	for _, d := range decisions {
		if d.Decision != "unchanged" {
			t.Fatal(decisions)
		}
	}
	if err := state.checkPlan(next); err != nil {
		t.Fatal(err)
	}
}
