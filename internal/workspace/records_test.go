package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestStaleWriterCannotPublish(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	read := func() *engine.State {
		t.Helper()
		s, err := c.Records()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first, stale := read(), read()
	op := func(id string) *engine.Operation {
		return &engine.Operation{ID: "op-" + strings.Repeat(id, 32), Plan: &plan.Plan{}}
	}
	first.Last = op("1")
	first.Records = map[string]engine.Record{"step": {Outcome: "unknown"}}
	if err = c.Save(first); err != nil {
		t.Fatal(err)
	}
	stale.Last = op("2")
	stale.Records = map[string]engine.Record{}
	if c.Save(stale) == nil {
		t.Fatal("replaced the initial intent")
	}
	if _, err = os.Stat(filepath.Join(c.dir, "operations", stale.Last.ID+".json")); !os.IsNotExist(err) {
		t.Fatal("published unaccepted history", err)
	}
	stale = read()
	first.Records["step"] = engine.Record{Outcome: "done", Identity: "verified"}
	if err = c.Save(first); err != nil {
		t.Fatal(err)
	}
	if c.Save(stale) == nil || read().Records["step"].Identity != "verified" {
		t.Fatal("stale intent overwrote completion")
	}
}
