package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// The service and its prerequisites must be reachable before management enrollment.
func TestBootstrapScopes(t *testing.T) {
	const inputs = "../../examples/cloud-platform/input-files"
	t.Run("gitlab", func(t *testing.T) { checkBootstrapPreview(t, inputs, "gitlab-owner-token") })
	t.Run("gitea", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(inputs)); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"addon-bindings/gitlab-services.yaml", "clusters/ceph-stretch/gitlab-buckets"} {
			if err := os.RemoveAll(filepath.Join(dir, path)); err != nil {
				t.Fatal(err)
			}
		}
		for dest, source := range map[string]string{
			"addon-bindings/git-server.yaml": "git-server.yaml",
			"git/servers/platform-git.yaml":  "platform-git.yaml",
			"secrets/git.yaml":               "secrets.yaml",
		} {
			data, err := os.ReadFile("../../examples/git-servers/gitea/" + source)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, dest), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		checkBootstrapPreview(t, dir, "gitea-management")
	})
}

func checkBootstrapPreview(t *testing.T, dir, token string) {
	t.Helper()
	var out bytes.Buffer
	app := App{Local: offlineRunner{}, Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	run := func(t *testing.T, args ...string) {
		t.Helper()
		out.Reset()
		if code := app.Run(t.Context(), args); code != 0 {
			t.Fatalf("%v exit %d: %.500s", args, code, out.String())
		}
	}
	run(t, "context", "init", "--name", "lab", "--from-dir", dir, "--yes")
	run(t, "context", "use", "--name", "lab")
	// Proves: GIT-6
	if token == "gitlab-owner-token" {
		run(t, "secret", "list", "-o", "json")
		if !strings.Contains(out.String(), `"status":"waiting"`) {
			t.Fatal("expected waiting credential")
		}
		run(t, "apply", "--dry-run", "-o", "json")
		if !strings.Contains(out.String(), `"pendingEnrollment":["gitlab-owner-token"]`) || !strings.Contains(out.String(), `"name":"git-server"`) || strings.Contains(out.String(), `"kind":"GitRepository"`) {
			t.Fatal("fresh apply did not stop at the managed service boundary")
		}
		active, err := app.Store.Open("lab")
		if err != nil {
			t.Fatal(err)
		}
		out.Reset()
		if app.Run(t.Context(), []string{"secret", "enroll", "--name", token, "--user", "42", "--from-file", "unused", "--dry-run"}) == 0 || !strings.Contains(out.String(), "install") {
			t.Fatalf("enrollment before install: %s", out.String())
		}
		run(t, "context", "init", "--name", "enrollment", "--from-dir", dir, "--yes")
		other, err := app.Store.Open("enrollment")
		if err != nil {
			t.Fatal(err)
		}
		verifyEnrollmentReview(t, app, other, token, &out)
		if _, err = active.Set(token, &api.SecretSpec{Type: "token"}, "", "", []byte("synthetic-owner"), "", false); err != nil {
			t.Fatal(err)
		}
		run(t, "apply", "--dry-run", "-o", "json")
		if strings.Contains(out.String(), "pendingEnrollment") || !strings.Contains(out.String(), `"kind":"GitRepository"`) {
			t.Fatal("enrollment did not restore the full plan")
		}
	}
	for _, tc := range []struct{ kind, name string }{
		{"OpenShiftCluster", "ocp-east"}, {"OpenShiftCluster", "hub-east"}, {"AddonBinding", "git-server"}, {"GitServer", "platform-git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run(t, "apply", "--kind", tc.kind, "--name", tc.name, "--dry-run", "-o", "json")
			var preview struct{ Result struct{ Plan reviewPlan } }
			if err := json.Unmarshal(out.Bytes(), &preview); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, o := range preview.Result.Plan.Objects {
				for _, s := range o.Steps {
					if s.Action == "bootstrap" && (s.Candidate == nil || !s.Candidate.Existing || s.Candidate.Digest == "") {
						t.Error("uncommitted bootstrap folder", s.ID)
					}
				}
				if o.Kind == tc.kind && o.Name == tc.name {
					found = true
				}
				if o.Kind == "GitRepository" || o.Kind == "GitOpsBinding" || tc.kind != "GitServer" && o.Name == token {
					t.Error("unexpected dependency", o.Kind, o.Name)
				}
			}
			if !found {
				t.Error("missing requested goal")
			}
		})
	}
}

// Proves: GIT-6
func verifyEnrollmentReview(t *testing.T, app App, active workspace.Context, name string, out *bytes.Buffer) {
	t.Helper()
	c := command{App: app}
	c.context = active.Name
	b, head, err := c.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = active.Generate(b.Objects, []string{"internal-ca", "internal-ca-bundle"}, false, false); err != nil {
		t.Fatal(err)
	}
	ring, err := active.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Build(b, &api.TargetSet{Kind: api.AddonBinding, Names: []string{"git-server"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	state := &engine.State{Records: map[string]engine.Record{}, Last: &engine.Operation{ID: "op-" + strings.Repeat("1", 32), Command: "apply", Commit: head, Complete: true, Plan: p, PendingEnrollment: []string{name}}}
	for _, step := range p.Steps {
		if step.Object == "AddonBinding/git-server" {
			state.Records[step.ID] = engine.Record{Outcome: "done", Object: step.Object, Commit: head, Recipe: &step, Request: step.Request, Pins: map[string]string{"internal-ca-bundle": ring.Current("internal-ca-bundle").ID}}
		}
	}
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	args := []string{"secret", "enroll", "--context", active.Name, "--name", name, "--user", "42", "--from-file", "unused", "--dry-run", "-o", "json"}
	if app.Run(t.Context(), args) != 0 || !strings.Contains(out.String(), `"acceptanceId"`) || !strings.Contains(out.String(), "https://git.example.test") {
		t.Fatalf("review: %.600s", out.String())
	}
	if _, err = active.Generate(b.Objects, []string{"internal-ca", "internal-ca-bundle"}, true, false); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if app.Run(t.Context(), args) == 0 {
		t.Fatal("accepted unverified CA replacement")
	}
}
