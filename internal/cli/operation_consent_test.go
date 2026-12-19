package cli

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
)

// Proves: SAFETY-19
func TestLifecycleFullConsent(t *testing.T) {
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
	s.Records = map[string]engine.Record{}
	g.fixture.creator = ""
	g.fixture.writes = 0
	var prior, explicit string
	for _, letter := range []string{"a", "b"} {
		s.Last.ID = "op-" + strings.Repeat(letter, 32)
		if err = active.Save(s); err != nil {
			t.Fatal(err)
		}
		c := g.capture("apply", "--dry-run")
		if prior == c.operationInfo.AcceptanceID {
			t.Error("plain apply reused approval ID across operations")
		}
		prior = c.operationInfo.AcceptanceID
		c = g.capture("operation", "resume", "--id", s.Last.ID, "--dry-run")
		if explicit == c.operationInfo.AcceptanceID {
			t.Error("explicit resume reused approval ID across operations")
		}
		explicit = c.operationInfo.AcceptanceID
	}
}
