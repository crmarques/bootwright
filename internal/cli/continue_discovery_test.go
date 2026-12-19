package cli

import (
	"strings"
	"testing"
)

// Proves: APPLY-4, DESTROY-55
func TestLifecycleContinuations(t *testing.T) {
	for _, tookOver := range []bool{false, true} {
		g := newGoldenRun(t)
		g.setup()
		g.do(0, "apply", "--yes")
		active, err := g.app.Store.Open("test")
		if err != nil {
			t.Fatal(err)
		}
		s, err := active.Records()
		if err != nil {
			t.Fatal(err)
		}
		s.Last.Complete = false
		if tookOver {
			s.Last.Supersedes = "op-" + strings.Repeat("e", 32)
		}
		if err := active.Save(s); err != nil {
			t.Fatal(err)
		}
		g.do(0, "apply", "--dry-run")
		g.out.Reset()
		code := g.app.Run(t.Context(), []string{"apply", "--yes", "-o", "json"})
		if code != 0 {
			t.Error("expected continuation to complete")
		}
		t.Log("superseded discovery", tookOver, "apply exit", code, "replan required", strings.Contains(g.out.String(), "apply.replan-required"), "supersede conflict", strings.Contains(g.out.String(), "the superseded operation is no longer"))
	}
}
