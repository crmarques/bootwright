package workspace

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestInterruptedPublication(t *testing.T) {
	for stage := 0; stage < 3; stage++ {
		store := Store{Root: t.TempDir(), Account: "tester"}
		c, err := store.Init(t.Context(), "lab", nil)
		if err != nil {
			t.Fatal(err)
		}
		id := "op-" + strings.Repeat("a", 32)
		state := &engine.State{Last: &engine.Operation{ID: id, Plan: &plan.Plan{}}, Records: map[string]engine.Record{}}
		if err = c.Save(state); err != nil {
			t.Fatal(err)
		}
		stale := *state
		state.Records["a"] = engine.Record{Outcome: "unknown"}
		data, _ := json.Marshal(state)
		if err = c.prepareRecords(state.Revision, data); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"operations/" + id + ".json", "records"}[:stage] {
			if err = writeFile(filepath.Join(c.dir, name), data); err != nil {
				t.Fatal(err)
			}
		}
		next, err := c.Records()
		if err != nil || next.Revision != sha256.Sum256(data) || next.Records["a"].Outcome != "unknown" {
			t.Fatal(stage, err)
		}
		if err = c.Save(&stale); err == nil {
			t.Fatal("stale writer")
		}
		if err = c.Save(next); err != nil {
			t.Fatal(err)
		}
		if _, err = os.Stat(filepath.Join(c.dir, "records.pending")); !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err = writeFile(filepath.Join(c.dir, "records.pending"), []byte("damaged")); err != nil {
			t.Fatal(err)
		}
		if _, err = c.Records(); err == nil {
			t.Fatal("accepted broken transaction")
		}
	}
}

func TestRetiredOutputRequiresConfirmedRetirement(t *testing.T) {
	const id = "CephClient/test"
	r := engine.Record{Object: id, Outcome: "removed", RetirementID: "op", Pins: map[string]string{"secret": "v1"}}
	state := &engine.State{Retired: map[string][]engine.Record{id: {r}}}
	if !retiredOutput(state, id, "secret", "v1") || retiredOutput(state, id, "secret", "v2") {
		t.Fatal("credential version scope")
	}
	r.Outcome = "detached"
	state.Retired[id] = append(state.Retired[id], r)
	if retiredOutput(state, id, "secret", "v1") {
		t.Fatal("detached owner still requires credential")
	}
}
