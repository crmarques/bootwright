package cli

import "testing"

// ARCHITECTURE-S8. Presentation must never rewrite evidence for a retry.
func TestReviewKeepsAcceptanceID(t *testing.T) {
	c := &command{path: "apply"}
	c.dry = true
	effects := []map[string]any{{"class": "trust", "object": "Machine/example", "image": "first"}}
	id := func() string {
		view := &reviewPlan{}
		if err := c.sensitive("owner", "scope", nil, effects, map[string]any{"plan": view}); err != nil {
			t.Fatal(err)
		}
		if view.Effects[0]["name"] != "example" {
			t.Fatal("missing review subject")
		}
		return c.operationInfo.AcceptanceID
	}
	first := id()
	if first == "" || id() != first {
		t.Error("formatting changed consent")
	}
	if _, ok := effects[0]["kind"]; ok {
		t.Error("mutated review evidence")
	}
	effects[0]["image"] = "second"
	if id() == first {
		t.Error("changed digest kept consent")
	}
}
