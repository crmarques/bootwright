package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: ARCHITECTURE-12, ARCHITECTURE-S8
// Presentation must never rewrite evidence for a retry.
func TestReviewKeepsAcceptanceID(t *testing.T) {
	c := &command{path: "apply"}
	c.dry = true
	effects := []map[string]any{{"class": "trust", "object": "Machine/example", "image": "first"}}
	id := func() string {
		view := &reviewPlan{}
		if err := c.sensitive("owner", "scope", nil, nil, effects, map[string]any{"plan": view}); err != nil {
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

// Proves: SAFETY-19
// The same effects under another pinned commit need another id.
func TestAcceptanceIDCoversPins(t *testing.T) {
	c := &command{path: "apply"}
	c.dry = true
	effects := []map[string]any{{"class": "trust", "object": "Machine/example"}}
	id := func(pins map[string]string) string {
		if err := c.sensitive("owner", "scope", nil, pins, effects, map[string]any{}); err != nil {
			t.Fatal(err)
		}
		return c.operationInfo.AcceptanceID
	}
	base := id(map[string]string{"blueprint": "a1", "platform": "b1"})
	if base != id(map[string]string{"platform": "b1", "blueprint": "a1"}) {
		t.Error("pin order changed the id")
	}
	if base == id(map[string]string{"blueprint": "a2", "platform": "b1"}) {
		t.Error("blueprint commit not in the id")
	}
	if base == id(map[string]string{"blueprint": "a1", "platform": "b2"}) {
		t.Error("GitOps repository commit not in the id")
	}
}

// Proves: SAFETY-S11, SAFETY-47, SAFETY-48
// An ordinary plan shows an id, --accept
// with that id starts it, and a merged commit makes the old id stale.
func TestOrdinaryPlanTakesMatchingAcceptance(t *testing.T) {
	var out bytes.Buffer
	fixture := &timeFixture{t: t}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: fixture, Out: &out, Err: &out}
	run := func(code int, args ...string) string {
		t.Helper()
		out.Reset()
		if actual := app.Run(t.Context(), append(args, "-o", "json")); actual != code {
			t.Fatalf("%v: %d %s", args, actual, out.String())
		}
		var doc struct {
			Operation struct {
				ID string `json:"acceptanceId"`
			}
		}
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Operation.ID
	}
	run(0, "context", "init", "--name", "test", "--from-dir", "../../examples/standalone/input-files", "--yes")
	run(0, "context", "use", "--name", "test")
	id := run(0, "apply", "--dry-run")
	if len(id) != 12 {
		t.Fatal("ordinary plan shows no acceptance id")
	}
	refused := func(args ...string) {
		t.Helper()
		run(3, args...)
		if !bytes.Contains(out.Bytes(), []byte("safety.acceptance-required")) {
			t.Fatalf("%v: %s", args, out.String())
		}
	}
	refused("apply", "--accept", "000000000000")
	run(0, "git", "update", "--from-dir", timeInputs(t, "time.example.test"), "--yes")
	refused("apply", "--accept", id)
	if fixture.writes != 0 {
		t.Fatal("stale or wrong acceptance started the plan")
	}
	fresh := run(0, "apply", "--dry-run")
	if fresh == id || len(fresh) != 12 {
		t.Fatal("merged commit kept the acceptance id")
	}
	run(0, "apply", "--accept", fresh)
	if fixture.writes != 1 {
		t.Fatal("matching acceptance did not start the plan")
	}
}

// Proves: SAFETY-21, SAFETY-47
// forget takes the id only at the question: an ordinary forget plan shows
// no acceptance id, and a forget with a sensitive effect shows it.
func TestForgetShowsAcceptanceIDOnlyForSensitiveEffects(t *testing.T) {
	var out bytes.Buffer
	fixture := &timeFixture{t: t}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: fixture, Out: &out, Err: &out}
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		if actual := app.Run(t.Context(), append(args, "-o", "json")); actual != 0 {
			t.Fatalf("%v: %d %s", args, actual, out.String())
		}
		return out.String()
	}
	run("context", "init", "--name", "test", "--from-dir", "../../examples/standalone/input-files", "--yes")
	run("context", "use", "--name", "test")
	run("apply", "--yes")
	preview := run("forget", "--kind", "NTPServer", "--name", "time", "--dry-run")
	if !strings.Contains(preview, "sensitiveEffects") || !strings.Contains(preview, "acceptanceId") {
		t.Fatal(preview)
	}
	for _, takes := range []bool{false, true} {
		c := &command{path: "forget", takesAccept: takes}
		c.dry = true
		if err := c.sensitive("owner", "scope", nil, map[string]string{"blueprint": "a1"}, nil, map[string]any{}); err != nil {
			t.Fatal(err)
		}
		if shown := c.operationInfo != nil && c.operationInfo.AcceptanceID != ""; shown != takes {
			t.Fatalf("takes --accept %v, shows an id %v", takes, shown)
		}
	}
	root := (&command{}).commands()
	for name, takes := range map[string]bool{"forget": false, "apply": true} {
		cmd, _, err := root.Find([]string{name})
		if err != nil || (cmd.Flags().Lookup("accept") != nil) != takes {
			t.Fatalf("%s: takes --accept should be %v", name, takes)
		}
	}
}
