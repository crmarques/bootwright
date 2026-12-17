package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: SAFETY-5, SAFETY-33, SAFETY-S4
func TestBusyOperationNamesHolder(t *testing.T) {
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	run := func(args ...string) int {
		t.Helper()
		out.Reset()
		return app.Run(t.Context(), args)
	}
	if code := run("context", "init", "--name", "lab", "--from-dir", "../../examples/cloud-platform/input-files", "--yes"); code != 0 {
		t.Fatal(code, out.String())
	}
	holder := app.Store
	holder.Command = "apply"
	active, err := holder.Open("lab")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := active.OperationLock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	id := "op-" + strings.Repeat("c", 32)
	active.NoteOperation(id)
	code := run("machine", "power", "stop", "--name", "ceph-dc1-01", "--context", "lab", "-o", "json")
	var doc document
	if json.Unmarshal(out.Bytes(), &doc) != nil || code == 0 || len(doc.Diagnostics) != 1 {
		t.Fatal(code, out.String())
	}
	d := doc.Diagnostics[0]
	if d.Code != "safety.object-busy" || d.Class != "blocked" {
		t.Fatalf("%s %s", d.Code, d.Class)
	}
	for _, want := range []string{"bootwright apply", id, "since ", "operation show --id " + id} {
		if !strings.Contains(d.Message, want) {
			t.Fatalf("%q lacks %q", d.Message, want)
		}
	}
}
