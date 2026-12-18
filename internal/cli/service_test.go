package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// The fixture substitutes native calls and the independent stop review.
// Admission, scope, consent,
// request pinning, durable storage and creator checks are all real.
type timeFixture struct {
	t                *testing.T
	writes           int
	removed          bool
	stopped, foreign bool
	failApply        bool
	removals         int
	creator          string
	sources          []string
}

func (f *timeFixture) Local(ctx context.Context, bk runner.Book, variables any) ([]byte, error) {
	play := bk.Path
	values := variables.(map[string]any)
	request := values["bootwright_managed_service_request"].(map[string]any)
	creator := values["bootwright_managed_service_values"].(map[string]string)["creator"]
	if request["bindAddress"] != "192.0.2.10" || request["port"] != 123 {
		f.t.Fatal("wrong listener")
	}
	if strings.HasSuffix(play, "_apply.yml") {
		if f.failApply {
			return nil, errors.New("unit failed to start")
		}
		f.writes++
		f.sources, _ = request["sources"].([]string)
		if f.sources == nil {
			f.sources = []string{}
		}
		f.creator = creator
	} else if strings.HasSuffix(play, "_destroy.yml") {
		f.removals++
		if !f.stopped {
			f.stopped = true
			return nil, errors.New("lost reply after stopping service")
		}
		f.removed = true
	} else if !strings.HasSuffix(play, "_observe.yml") {
		return nil, errors.New("unexpected play")
	}
	if f.creator != "" && creator != f.creator {
		f.t.Fatal("lost original creator")
	}
	result := map[string]any{"request": values["bootwright_managed_service_digest"], "postcondition": true, "absent": f.writes == 0 || f.removed}
	if f.stopped && !f.removed {
		if f.foreign {
			return nil, errors.New("foreign unit")
		}
		result["postcondition"] = false
		result["claimHeld"] = true
		return json.Marshal(map[string]any{"evidence": result})
	}
	if f.writes > 0 && !f.removed {
		result["unit"] = "active"
		result["container"] = request["image"]
		result["startedAfterFiles"] = true
		result["firewall"] = map[string]any{"active": false, "opened": false, "zones": []string{}}
		result["claimHeld"] = true
		result["contentRoot"] = true
		result["answers"] = []map[string]any{{"address": request["bindAddress"], "port": 123, "answer": "stratum=10"}}
	}
	return json.Marshal(map[string]any{"evidence": result, "projection": map[string]any{"image": request["image"], "settings": map[string]any{"upstreamSources": f.sources}}})
}

func TestTimeServiceLifecycle(t *testing.T) {
	var out bytes.Buffer
	fixture := &timeFixture{t: t}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: fixture, Out: &out, Err: &out}
	run := func(args ...string) {
		t.Helper()
		if code := app.Run(t.Context(), args); code != 0 {
			t.Fatalf("%v returned %d: %s", args, code, out.String())
		}
	}
	run("context", "init", "--name", "test", "--from-dir", "../../examples/standalone/input-files", "--yes")
	run("apply", "--context", "test", "--dry-run")
	if fixture.writes != 0 {
		t.Fatal("dry run acted")
	}
	for _, want := range []string{"done", "unchanged"} {
		out.Reset()
		run("apply", "--context", "test", "--yes", "-o", "json")
		var result struct {
			Operation struct {
				ID      string
				Commits map[string]string
			}
			Result struct {
				Objects []struct{ Kind, Name, Outcome string }
			}
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || len(result.Result.Objects) != 2 {
			t.Fatalf("incomplete outcomes %v %s", err, out.String())
		}
		ntp := result.Result.Objects[1]
		if ntp.Kind != "NTPServer" || ntp.Name != "time" || ntp.Outcome != want {
			t.Fatal(ntp)
		}
		if want == "done" && (result.Operation.ID == "" || result.Operation.Commits["blueprint"] == "") {
			t.Fatal("missing operation pins")
		}
	}
	if fixture.writes != 1 {
		t.Fatal("expected precisely one installation")
	}
	// Proves: SERVICES-11
	out.Reset()
	run("apply", "--context", "test", "--dry-run")
	if !strings.Contains(out.String(), "services.firewall-inactive") {
		t.Fatalf("missing inactive firewall note: %s", out.String())
	}
	run("diff", "--context", "test", "--exit-code")
	dir := timeInputs(t, "time.example.test")
	run("git", "update", "--context", "test", "--from-dir", dir, "--yes")
	run("apply", "--context", "test", "--yes")
	run("apply", "--context", "test", "--yes")
	if fixture.writes != 2 || len(fixture.sources) != 1 {
		t.Fatal("live change did not converge")
	}
	run("destroy", "--context", "test", "--kind", "NTPServer", "--name", "time", "--dry-run")
	if fixture.removed {
		t.Fatal("preview removed service")
	}
	if code := app.Run(t.Context(), []string{"destroy", "--context", "test", "--kind", "Machine", "--name", "controller", "--yes"}); code == 0 || fixture.removed {
		t.Fatal("removed referenced machine")
	}
	without := t.TempDir()
	for _, file := range []string{"controller.yaml", "environment.yaml"} {
		data, err := os.ReadFile("../../examples/standalone/input-files/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(without, file), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	run("git", "update", "--context", "test", "--from-dir", without, "--yes")
	destroy := []string{"destroy", "--context", "test", "--undeclared", "--yes"}
	if app.Run(t.Context(), destroy) == 0 || !fixture.stopped || fixture.removals != 1 {
		t.Fatal("lost the interrupted stop")
	}
	if app.Run(t.Context(), destroy) == 0 || fixture.removals != 1 {
		t.Fatal("unreviewed worker released")
	}
	app.reviewWorker = func(s plan.Step, r engine.Record) error {
		return admitted(s.ID == "NTPServer/time" && r.StopRequired && r.Outcome == "retiring" && r.RetirementAttempt == 1 && r.RetirementPin != "" && fixture.stopped)
	}
	fixture.foreign = true
	if app.Run(t.Context(), destroy) == 0 || fixture.removals != 1 {
		t.Fatal("removed a replacement unit")
	}
	fixture.foreign = false
	pending, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	interrupted, err := pending.Records()
	if err != nil || interrupted.Last == nil || interrupted.Last.Complete {
		t.Fatal("missing interrupted destroy", err)
	}
	id := interrupted.Last.ID
	run("operation", "show", "--context", "test", "--id", id)
	run("operation", "replan", "--context", "test", "--id", id, "--dry-run")
	run("operation", "resume", "--context", "test", "--id", id, "--yes")
	if !fixture.removed || fixture.removals != 2 {
		t.Fatal("undeclared service still present")
	}
	run("destroy", "--context", "test", "--undeclared", "--yes")
	active, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil || len(state.Records) != 1 || !state.Last.Complete {
		t.Fatal("missing retirement", err)
	}

}

func TestCustomServiceSourceRequiresExactConsent(t *testing.T) {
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
	dir := t.TempDir()
	source := "../../examples/standalone/input-files"
	files, err := os.ReadDir(source)
	if err != nil {
		t.Fatal(err)
	}
	prepare := func(digest string) {
		for _, entry := range files {
			data, err := os.ReadFile(filepath.Join(source, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			data = bytes.Replace(data, []byte("    endpoints:"), []byte("    image: registry.example.test/chrony@sha256:"+strings.Repeat(digest, 64)+"\n\n    endpoints:"), 1)
			if err = os.WriteFile(filepath.Join(dir, entry.Name()), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	prepare("a")
	run(0, "context", "init", "--name", "test", "--from-dir", dir, "--yes")
	run(0, "context", "use", "--name", "test")
	id := run(0, "apply", "--dry-run")
	if len(id) != 12 {
		t.Fatal("missing trust id")
	}
	run(3, "apply", "--yes")
	prepare("b")
	run(0, "git", "update", "--from-dir", dir, "--yes")
	run(3, "apply", "--accept", id)
	if fixture.writes != 0 {
		t.Fatal("stale consent authorized write")
	}
	run(0, "apply", "--accept", run(0, "apply", "--dry-run"))
	if fixture.writes != 1 {
		t.Fatal("approved creation did not run")
	}
}

func timeInputs(t *testing.T, source string) string {
	t.Helper()
	dir := t.TempDir()
	entries, err := os.ReadDir("../../examples/standalone/input-files")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join("../../examples/standalone/input-files", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		data = bytes.Replace(data, []byte("    endpoints:"), []byte("    upstreamSources:\n      - "+source+"\n\n    endpoints:"), 1)
		if err = os.WriteFile(filepath.Join(dir, entry.Name()), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
