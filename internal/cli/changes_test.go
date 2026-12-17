package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func changedSection(t *testing.T, text string) string {
	t.Helper()
	_, after, ok := strings.Cut(text, "  Changed inputs\n")
	if !ok {
		t.Fatalf("no changed inputs section:\n%s", text)
	}
	section, _, _ := strings.Cut(after, "\n\n")
	return "  Changed inputs\n" + strings.TrimRight(section, "\n") + "\n"
}

func matchesChangesGolden(t *testing.T, name, text string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *updateAcceptance {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != text {
		t.Fatalf("--- golden\n%s--- got\n%s", want, text)
	}
}

// Proves: PLAN-71
func TestChangedInputsTextIsBounded(t *testing.T) {
	paths := []plan.FieldChange{{Path: "spec.siteRef", Class: plan.ClassImmutable}, {Path: "spec.os.install.profileRef", Class: plan.ClassInitial}, {Path: "metadata.labels.role"}, {Path: "spec.network.addresses[ssh].address", Class: plan.ClassImmutable}}
	changes := []inputChange{
		{Step: "Machine/m1", Objects: []plan.ObjectChange{{Object: "Machine/m1", Change: plan.ObjectChanged, Fields: paths}, {Object: "BareMetalHost/m1", Change: plan.ObjectChanged, Fields: paths[:1]}}},
		{Step: "Secret/token", Objects: []plan.ObjectChange{{Object: "Secret/token", Change: plan.SecretVersionChanged}}},
		{Step: "Machine/m2", Objects: []plan.ObjectChange{{Object: "Machine/m2", Change: plan.PreviousUnavailable}}},
		{Step: "Machine/m3", Objects: []plan.ObjectChange{{Object: "Machine/m3", Change: plan.ObjectChanged, Fields: paths[2:3]}}},
		{Step: "Machine/m4", Objects: []plan.ObjectChange{{Object: "Machine/m4", Change: plan.ObjectChanged, Fields: paths[2:3]}, {Object: "Machine/m1", Change: plan.ObjectChanged, Fields: paths[:1]}}},
	}
	c := &command{}
	c.Out = &bytes.Buffer{}
	var b strings.Builder
	c.textChanges(&b, changes)
	matchesChangesGolden(t, "plan-changes-bounded", strings.TrimPrefix(b.String(), "\n"))
	view := &reviewPlan{Objects: []reviewObject{{Kind: "Machine", Name: "m1", Steps: []reviewStep{{Reason: "apply.immutable-field-changed", Step: plan.Step{ID: "Machine/m1", Object: "Machine/m1"}}}}, {Kind: "Machine", Name: "m3", Steps: []reviewStep{{Note: "apply.initial-field-changed: new settings apply at the next creation", Step: plan.Step{ID: "Machine/m4", Object: "Machine/m4"}}}}}}
	annotateChanges(view, changes)
	if got := view.Objects[0].Steps[0].Note; got != "immutable: spec.siteRef, spec.network.addresses[ssh].address, BareMetalHost/m1 spec.siteRef" {
		t.Fatal(got)
	}
	if got := view.Objects[1].Steps[0].Note; got != "apply.initial-field-changed: new settings apply at the next creation" {
		t.Fatal("named a path of another class", got)
	}
}

// Proves: PLAN-71, PLAN-72, PLAN-34
// PLAN-S24.
func TestDiffNamesChangedFields(t *testing.T) {
	var out bytes.Buffer
	fixture := &timeFixture{t: t}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: fixture, Out: &out, Err: &out}
	run := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		if code := app.Run(t.Context(), args); code != want {
			t.Fatalf("%v returned %d: %s", args, code, out.String())
		}
		return out.String()
	}
	run(0, "context", "init", "--name", "test", "--from-dir", "../../examples/standalone/input-files", "--yes")
	run(0, "apply", "--context", "test", "--yes")
	run(0, "git", "update", "--context", "test", "--from-dir", timeInputs(t, "time.example.test"), "--yes")

	text := run(0, "diff", "--context", "test")
	section := changedSection(t, text)
	path := filepath.Join("testdata", "plan-changes.golden")
	if *updateAcceptance {
		if err := os.WriteFile(path, []byte(section), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != section {
		t.Fatalf("--- golden\n%s--- got\n%s", want, section)
	}
	if preview := run(0, "apply", "--context", "test", "--dry-run"); changedSection(t, preview) != section {
		t.Fatal("a preview explains the change differently", preview)
	}

	var doc struct {
		Result struct {
			InputChanges []inputChange `json:"inputChanges"`
		}
	}
	if err = json.Unmarshal([]byte(run(0, "diff", "--context", "test", "-o", "json")), &doc); err != nil {
		t.Fatal(err)
	}
	active, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil {
		t.Fatal(err)
	}
	record := state.Records["NTPServer/time"]
	changes := doc.Result.InputChanges
	if len(changes) != 1 || changes[0].Step != "NTPServer/time" || changes[0].Base != record.Commit || len(changes[0].Objects) != 1 ||
		changes[0].Objects[0].Object != "NTPServer/time" || len(changes[0].Objects[0].Fields) != 1 || changes[0].Objects[0].Fields[0].Path != "spec.managed.upstreamSources" {
		t.Fatalf("%+v", changes)
	}

	dir := filepath.Join(t.TempDir(), "review")
	run(0, "diff", "--context", "test", "--output-dir", dir)
	for side, has := range map[string]bool{"applied": false, "desired": true} {
		file := filepath.Join(dir, side, "NTPServer", "time.yaml")
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatal(side, err)
		}
		data, err := os.ReadFile(file)
		if err != nil || !bytes.HasPrefix(data, []byte("apiVersion: ")) || bytes.Contains(data, []byte("time.example.test")) != has {
			t.Fatalf("%s: %s %v", side, data, err)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "applied")); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal("output folder readable by others", err)
	}
	run(2, "diff", "--context", "test", "--output-dir", dir)

	record.Commit = strings.Repeat("0", len(record.Commit))
	state.Records["NTPServer/time"] = record
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	unavailable := changedSection(t, run(0, "diff", "--context", "test"))
	if !strings.Contains(unavailable, "NTPServer/time  "+plan.PreviousUnavailable) {
		t.Fatal(unavailable)
	}
	if fixture.writes != 1 {
		t.Fatal("diff acted", fixture.writes)
	}
}
