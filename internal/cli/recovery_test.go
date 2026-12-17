package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

func isolatedController(p *workspace.Point, _ *providers.ControllerReview) (providers.ControllerReview, error) {
	return providers.ControllerReview{Owner: p.Owner, Point: p.ID, Activation: p.Activation, Controller: "test", Mode: "isolated-rehearsal", Evidence: strings.Repeat("a", 64)}, nil
}

func TestBlankControllerRecovery(t *testing.T) {
	var out bytes.Buffer
	fixture := &timeFixture{t: t}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "operator"}, Local: fixture, Out: &out, Err: &out}
	path := filepath.Join(t.TempDir(), "test.bwbackup")
	const pass = "synthetic independent passphrase"
	run := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		app.In = strings.NewReader(pass + "\n")
		code := app.Run(t.Context(), append(args, "-o", "json"))
		if code != want || strings.Contains(out.String(), pass) {
			t.Fatalf("%v returned %d: %s", args, code, out.String())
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
	run(0, "apply", "--yes")
	run(0, "apply", "--yes")
	creator := fixture.creator
	if creator == "" || fixture.writes != 1 {
		t.Fatal("initial apply did not converge")
	}
	change := func(source string, writes int) {
		t.Helper()
		run(0, "git", "update", "--from-dir", timeInputs(t, source), "--local", "--yes")
		run(0, "apply", "--yes")
		run(0, "apply", "--yes")
		run(0, "diff", "--exit-code")
		if fixture.creator != creator || fixture.writes != writes || len(fixture.sources) != 1 || fixture.sources[0] != source {
			t.Fatal("service update failed to converge in place", fixture.writes, fixture.sources)
		}
	}
	change("first.example.test", 2)
	run(3, "context", "delete", "--name", "test", "--dry-run")
	if !strings.Contains(out.String(), "destroy.in-use") {
		t.Fatal(out.String())
	}
	run(0, "recovery", "backup", "--output-file", path)
	c, _ := app.Store.Open("test")
	applied, _, err := c.Marks(t.Context())
	head, headErr := c.Head(t.Context())
	if err != nil || headErr != nil || applied == "" || applied != head {
		t.Fatal("missing full apply mark", err, headErr)
	}
	status, err := c.BackupStatus(t.Context())
	if err != nil || status.Due || status.Independent {
		t.Fatal("incorrect coverage", err, status)
	}
	for _, verb := range []string{"inspect", "verify", "status"} {
		args := []string{"recovery", verb}
		if verb != "status" {
			args = append(args, "--from-file", path)
		}
		run(0, args...)
		if !strings.Contains(out.String(), status.Point.ID) || strings.Contains(out.String(), "Keyring") {
			t.Fatal(out.String())
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("backup permissions", err)
	}
	run(3, "recovery", "backup", "--output-file", path)
	run(0, "secret", "rekey", "--yes")
	if later, err := c.BackupStatus(t.Context()); err != nil || !later.Due || later.Point.ID != status.Point.ID {
		t.Fatal("failed publication advanced backup or rotation ignored")
	}
	receipt := filepath.Join(t.TempDir(), "evidence.yaml")
	now := time.Now().UTC().Format(time.RFC3339Nano)
	content := fmt.Sprintf("copy:\n  pointId: %s\n  file: %s\n  location: vault.example.test\n  copiedAt: %s\n  verifiedAt: %s\n", status.Point.ID, path, now, now)
	writeEvidence := func(value string) {
		if err := os.WriteFile(receipt, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeEvidence(strings.ReplaceAll(content, status.Point.ID, "point-unknown"))
	run(3, "recovery", "backup", "--output-file", path+".next", "--evidence", receipt)
	writeEvidence(content)
	run(0, "recovery", "backup", "--output-file", path+".next", "--evidence", receipt)
	after, err := c.BackupStatus(t.Context())
	if err != nil || after.Point.Previous[status.Point.ID].Copy == nil || after.LatestCopy == nil || after.LatestCopy.Copy.ID != status.Point.ID || after.Independent {
		t.Fatal("receipt attributed to wrong backup", err)
	}
	// The same controller can preserve an edited draft while recovering
	// the previous verified point. Do not execute the later tree.
	run(0, "git", "update", "--from-dir", t.TempDir(), "--local", "--yes")
	draft, err := c.Head(t.Context())
	if err != nil || draft == head {
		t.Fatal("missing draft", err)
	}
	run(0, "recovery", "backup", "--output-file", path+".draft")
	draftStatus, err := c.BackupStatus(t.Context())
	if err != nil || draftStatus.Point.Heads["blueprint"] != draft || draftStatus.Point.Selected["blueprint"] != head || len(draftStatus.Point.Gaps) > 0 {
		t.Fatal("draft replaced selected revision", err, draftStatus)
	}
	run(3, "recovery", "restore", "--from-file", path, "--dry-run")
	accept := run(0, "recovery", "restore", "--from-file", path, "--replace", "--dry-run")
	if len(accept) != 12 || !strings.Contains(out.String(), draft) {
		t.Fatal(out.String())
	}
	run(3, "recovery", "restore", "--from-file", path, "--replace", "--yes")
	run(0, "recovery", "restore", "--from-file", path, "--replace", "--accept", accept)
	run(3, "recovery", "activate", "--point", status.Point.ID, "--dry-run")
	run(3, "diff", "--observe")
	out.Reset()
	if code := app.Run(t.Context(), []string{"machine", "exec", "--name", "node", "--", "uptime"}); code != 255 {
		t.Fatal(code)
	}
	if !strings.Contains(out.String(), "state.recovery-required") {
		t.Fatal(out.String())
	}
	app.reviewController = isolatedController
	accept = run(0, "recovery", "activate", "--point", status.Point.ID, "--dry-run")
	if !strings.Contains(out.String(), draft) || !strings.Contains(out.String(), head) {
		t.Fatal(out.String())
	}
	app.reviewController = func(p *workspace.Point, _ *providers.ControllerReview) (providers.ControllerReview, error) {
		r, _ := isolatedController(p, nil)
		r.Evidence = strings.Repeat("b", 64)
		return r, nil
	}
	run(3, "recovery", "activate", "--point", status.Point.ID, "--accept", accept)
	app.reviewController = isolatedController
	run(0, "recovery", "activate", "--point", status.Point.ID, "--accept", accept)
	if kept, err := c.Head(t.Context()); err != nil || kept != draft || fixture.writes != 2 {
		t.Fatal("replacement changed newer inputs or recreated service", err)
	}
	app.Store.Root = t.TempDir()
	draftArchive := path + ".draft"
	restoreID := run(0, "recovery", "restore", "--from-file", draftArchive, "--dry-run")
	run(0, "recovery", "restore", "--from-file", draftArchive, "--accept", restoreID)
	run(0, "context", "use", "--name", "test")
	recoverID := run(0, "recovery", "activate", "--point", draftStatus.Point.ID, "--dry-run")
	run(0, "recovery", "activate", "--point", draftStatus.Point.ID, "--accept", recoverID)
	restored, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	if kept, err := restored.Head(t.Context()); err != nil || kept != draft || fixture.writes != 2 {
		t.Fatal("activated pending changes", err)
	}
	app.Store.Root = t.TempDir()
	id := run(0, "recovery", "restore", "--from-file", path, "--dry-run")
	if len(id) != 12 {
		t.Fatal("no trust preview")
	}
	run(3, "recovery", "restore", "--from-file", path, "--yes")
	run(3, "recovery", "restore", "--from-file", path, "--accept", "000000000000")
	run(0, "recovery", "restore", "--from-file", path, "--accept", id)
	run(0, "context", "use", "--name", "test")
	run(0, "status")
	if !strings.Contains(out.String(), `"outcome":"unknown"`) {
		t.Fatal("reported stale outcome as current")
	}
	run(3, "apply", "--yes")
	run(3, "recovery", "activate", "--point", "another", "--yes")
	id = run(0, "recovery", "activate", "--point", status.Point.ID, "--dry-run")
	if len(id) != 12 {
		t.Fatal("no recovery preview")
	}
	run(3, "recovery", "activate", "--point", status.Point.ID, "--yes")
	run(0, "recovery", "activate", "--point", status.Point.ID, "--accept", id)
	run(0, "apply", "--yes")
	if fixture.writes != 2 {
		t.Fatal("surviving service recreated")
	}
	change("second.example.test", 3)
}

func deletionFixture(t *testing.T) (*App, *bytes.Buffer, func(int, ...string) string) {
	t.Helper()
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	run := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		if code := app.Run(t.Context(), append(args, "-o", "json")); code != want {
			t.Fatalf("%v %d: %s", args, code, out.String())
		}
		var v struct{ Operation operationInfo }
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v.Operation.AcceptanceID
	}
	return &app, &out, run
}

func TestDeleteContext(t *testing.T) {
	app, out, run := deletionFixture(t)
	run(0, "context", "init", "--name", "old", "--yes")
	run(0, "context", "use", "--name", "old")
	id := run(0, "context", "delete", "--name", "old", "--dry-run")
	if len(id) != 12 || !strings.Contains(out.String(), "blueprint") {
		t.Fatal(out.String())
	}
	run(3, "context", "delete", "--name", "old", "--yes")
	run(0, "git", "update", "--from-dir", "../../examples/standalone/input-files", "--yes")
	run(3, "context", "delete", "--name", "old", "--accept", id)
	id = run(0, "context", "delete", "--name", "old", "--dry-run")
	run(0, "context", "delete", "--name", "old", "--accept", id)
	run(0, "context", "init", "--name", "old", "--yes")
	if _, err := app.Store.Open(""); err == nil {
		t.Fatal("selection silently switched to new context")
	}
	run(3, "context", "delete", "--name", "old", "--accept", id)
}

// Proves: STATE-84, CLI-31, CLI-32.
func TestAbandonContextIsAttendedOnly(t *testing.T) {
	app, out, run := deletionFixture(t)
	run(0, "context", "init", "--name", "old", "--yes")
	active, err := app.Store.Open("old")
	if err != nil {
		t.Fatal(err)
	}
	id := run(0, "context", "delete", "--name", "old", "--abandon", "--dry-run")
	if len(id) != 12 || !strings.Contains(out.String(), "data-loss") || !strings.Contains(out.String(), "blueprint") {
		t.Fatal(out.String())
	}
	run(3, "context", "delete", "--name", "old", "--abandon")
	if !strings.Contains(out.String(), "cli.not-confirmed") {
		t.Fatal(out.String())
	}
	run(2, "context", "delete", "--name", "old", "--abandon", "--accept", id)
	run(2, "controller", "uninstall", "--discard-unreadable", "--yes")
	release, err := active.Hold()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	run(1, "context", "delete", "--name", "old", "--abandon", "--dry-run")
	if !strings.Contains(out.String(), "safety.object-busy") {
		t.Fatal(out.String())
	}
}

// Proves: SAFETY-13, STATE-45, STATE-47, STATE-49, DESTROY-3.
func TestDeleteReservedContext(t *testing.T) {
	app, out, run := deletionFixture(t)
	run(0, "context", "init", "--name", "trial", "--from-dir", "../../examples/standalone/input-files", "--yes")
	run(0, "context", "use", "--name", "trial")
	active, err := app.Store.Open("trial")
	if err != nil {
		t.Fatal(err)
	}
	a := workspace.MachineClaim{Context: active.ID, Machine: "Machine/a", UUID: "a", Endpoint: "a"}
	b := workspace.MachineClaim{Context: active.ID, Machine: "Machine/b", UUID: "b", Endpoint: "b"}
	other := workspace.MachineClaim{Context: "other", Machine: "Machine/c", UUID: "c", Endpoint: "c"}
	// Read a pre-existing reservation independently of today's writer.
	ledger := fmt.Sprintf(`[{"context":%q,"machine":"Machine/a","endpoint":"a","uuid":"a","serial":"","addresses":null,"reserved":true}]`, active.ID)
	if err = os.WriteFile(filepath.Join(app.Store.Root, "claims.json"), []byte(ledger), 0600); err != nil {
		t.Fatal(err)
	}
	run(0, "destroy", "--all")
	if !strings.Contains(out.String(), "bootwright context delete --name trial --dry-run") || !strings.Contains(out.String(), "1 pre-install reservation") {
		t.Fatal(out.String())
	}
	id := run(0, "context", "delete", "--name", "trial", "--dry-run")
	if len(id) != 12 || !strings.Contains(out.String(), "Machine/a") || app.Store.RequireReservation(a) != nil {
		t.Fatal(out.String())
	}
	if err = app.Store.ReserveHardware([]workspace.MachineClaim{b}); err != nil {
		t.Fatal(err)
	}
	run(3, "context", "delete", "--name", "trial", "--accept", id)
	if !strings.Contains(out.String(), "safety.acceptance-required") {
		t.Fatal(out.String())
	}
	if err = app.Store.TakeClaim(b); err != nil {
		t.Fatal(err)
	}
	run(3, "destroy", "--all", "--dry-run")
	if !strings.Contains(out.String(), "destroy.in-use") || !strings.Contains(out.String(), "Machine/b") || strings.Contains(out.String(), "context delete") {
		t.Fatal(out.String())
	}
	run(3, "context", "delete", "--name", "trial", "--dry-run")
	if !strings.Contains(out.String(), "destroy.in-use") || !strings.Contains(out.String(), "Machine/b") ||
		strings.Contains(out.String(), "Machine/Machine/") || strings.Contains(out.String(), "Machine/a") {
		t.Fatal(out.String())
	}
	if err = app.Store.ReleaseClaim(b); err != nil {
		t.Fatal(err)
	}
	id = run(0, "context", "delete", "--name", "trial", "--dry-run")
	if err = app.Store.ReserveHardware([]workspace.MachineClaim{other}); err != nil {
		t.Fatal(err)
	}
	run(0, "context", "delete", "--name", "trial", "--accept", id)
	if app.Store.RequireReservation(a) == nil || app.Store.RequireReservation(other) != nil {
		t.Fatal("wrong reservations released")
	}
}
