package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: APPLY-26, APPLY-S12, SECRETS-71
func TestAnInterruptedInstallRebindsARotatedBMCLoginOnlyUnderReview(t *testing.T) {
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	run := func(args ...string) int {
		t.Helper()
		out.Reset()
		return app.Run(t.Context(), args)
	}
	if run("context", "init", "--name", "lab", "--from-dir", "../../examples/cloud-platform/input-files", "--yes") != 0 || run("context", "use", "--name", "lab") != 0 {
		t.Fatal(out.String())
	}
	active, err := app.Store.Open("lab")
	if err != nil {
		t.Fatal(err)
	}
	head, err := active.Head(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	files, err := active.Files(t.Context(), head)
	if err != nil {
		t.Fatal(err)
	}
	packages, err := app.Store.PackagesContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files, packages)
	if err != nil {
		t.Fatal(err)
	}
	scope := &api.TargetSet{Kind: api.Machine, Names: []string{"ocp-east-01"}}
	p, err := plan.Build(b, scope, false)
	if err != nil {
		t.Fatal(err)
	}
	const login, machine = "ocp-bmc-credentials", "Machine/ocp-east-01"
	first, err := active.Set(login, &api.SecretSpec{Type: "usernamePassword"}, "", "", []byte("username: operator\npassword: synthetic-first\n"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	pins := map[string]string{}
	for _, s := range p.Steps {
		if name, ok := strings.CutPrefix(s.Object, "Secret/"); ok {
			pins[name] = "pinned-" + name
		}
	}
	pins[login] = first
	other := ""
	for _, o := range b.Objects {
		if spec, ok := o.Spec.(*api.SecretSpec); ok && o.Metadata.Name != login && spec.Type == "token" && spec.Generate == nil {
			other = o.Metadata.Name
			if pins[other], err = active.Set(other, spec, "", "", []byte("synthetic-token"), "", false); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if other == "" {
		t.Fatal("the example declares no token")
	}
	selection, err := json.Marshal([]any{scope, false})
	if err != nil {
		t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil {
		t.Fatal(err)
	}
	interrupted := &engine.Operation{Command: "apply", Account: "tester", Started: time.Now().UTC(), ID: "op-" + strings.Repeat("5", 32), Commit: head, Commits: map[string]string{api.Blueprint: head}, Scope: string(selection), Plan: p, SecretVersions: pins}
	state.Last = interrupted
	state.Records = map[string]engine.Record{machine: {Object: machine, Outcome: "unknown", Creator: interrupted.ID, Operation: interrupted.ID, Pins: pins}}
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	value := filepath.Join(t.TempDir(), "password")
	if err = os.WriteFile(value, []byte("synthetic-second"), 0600); err != nil {
		t.Fatal(err)
	}
	if code := run("secret", "set", "--name", login, "--part", "password", "--from-file", value, "--yes"); code != 0 {
		t.Fatal("an access login of the unfinished plan was refused", out.String())
	}
	if code := run("secret", "set", "--name", other, "--from-file", value, "--yes"); code == 0 || !strings.Contains(out.String(), "destroy.in-use") {
		t.Fatal("a token that the unfinished plan pins took a new version", out.String())
	}
	ring, err := active.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	second := ring.Current(login).ID
	if second == first || bytes.Contains(out.Bytes(), []byte("synthetic-second")) {
		t.Fatal("rotated login not stored", out.String())
	}
	after, err := active.Records()
	if err != nil || after.Last.SecretVersions[login] != first {
		t.Fatal("secret set moved the pin of the unfinished operation", err)
	}
	run("apply", "--kind", "Machine", "--name", "ocp-east-01", "--dry-run", "-o", "json")
	preview := out.String()
	rebind := `"credentialRebinds":[{"secret":"` + login + `","previous":"` + first + `","next":"` + second + `"}]`
	for _, want := range []string{rebind, `"continuedFrom":"` + interrupted.ID + `"`, machine} {
		if !strings.Contains(preview, want) {
			t.Fatal("missing", want, preview)
		}
	}
	if strings.Contains(preview, `"secret":"`+other) || strings.Contains(preview, "synthetic-second") {
		t.Fatal("rebound a Secret that is not an access login", preview)
	}
	if run("apply", "--kind", "Machine", "--name", "ocp-east-01", "--yes") == 0 {
		t.Fatal("a continuation with a blocked step and an unaccepted rebind acted", out.String())
	}
	after, err = active.Records()
	if err != nil || after.Last.ID != interrupted.ID || after.Last.SecretVersions[login] != first || len(after.Last.Rebound) != 0 {
		t.Fatal("a refused continuation changed the record", err)
	}
}
