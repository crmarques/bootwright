package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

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
