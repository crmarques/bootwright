package engine

import "testing"

// PLAN-S11. Diff and apply request the same pinned operation.
func TestPendingPlan(t *testing.T) {
	old := &Operation{Command: "apply", Scope: "one", ID: "retry", ContinuedFrom: "original"}
	state := State{Last: old}
	for _, tc := range []struct{ command, scope, replan string }{
		{"apply", "another", ""}, {"destroy", "one", ""}, {"apply", "one", "retry"}, {"apply", "another", "original"},
	} {
		if op, err := state.PendingPlan(tc.command, tc.scope, tc.replan); err == nil || op != nil {
			t.Errorf("accepted %+v", tc)
		}
	}
	for _, replan := range []string{"", "original"} {
		if op, err := state.PendingPlan("apply", "one", replan); err != nil || op != old {
			t.Fatalf("lost pins: %v", err)
		}
	}
	old.Complete = true
	if op, err := state.PendingPlan("apply", "another", ""); op != nil || err != nil {
		t.Fatal("blocked new work")
	}
	if _, err := state.PendingPlan("apply", "one", "original"); err == nil {
		t.Fatal("replanned completed work")
	}
}
