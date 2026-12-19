package engine

import (
	"testing"

	"github.com/crmarques/bootwright/internal/plan"
)

// Proves: PLAN-11, APPLY-16, PLAN-31
func TestRebuildCreationEvidence(t *testing.T) {
	for _, cut := range []bool{false, true} {
		e := operation()
		s := plan.Step{ID: "a", Object: "Machine/a", Action: "provision", Request: "new", Initial: "new", Immutable: "same"}
		e.Operation.Plan.Steps = []plan.Step{s}
		e.Drivers["a"] = &fixture{state: "absent", loseReply: cut}
		e.State.Records = map[string]Record{"a": {Creator: "install", Identity: "old", Request: "old", CreationCommit: "old", Initial: "old", Immutable: "same", Outcome: "done"}}
		err := e.Execute(t.Context(), e.Preview(t.Context(), true))
		if (err != nil) != cut {
			t.Fatal("unexpected result", err)
		}
		r := e.State.Records["a"]
		if len(e.State.Generations["a"]) != 1 || e.State.Generations["a"][0].Identity != "old" || r.Creator != e.Operation.ID || r.Initial != s.Initial || r.CreationCommit != e.Operation.Commit {
			t.Errorf("interrupted=%t, record=%s, initial=%s, creationCommit=%s", cut, r.Outcome, r.Initial, r.CreationCommit)
		}
		if cut {
			e.Drivers["a"].(*fixture).state = "present"
			p := e.Preview(t.Context(), true)
			if p[0].Decision != "unchanged" {
				t.Fatalf("cannot resume: %+v", p)
			}
		}
	}
}
