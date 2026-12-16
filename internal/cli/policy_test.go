package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace"
)

const sessionPolicyFixture = `apiVersion: bootwright.io/v1alpha1
kind: SessionAccessPolicy
metadata:
  name: support

spec:
  grants:
    - name: diagnostics
      subjects:
        - user: root
      targets:
        - kind: OpenShiftCluster
          names:
            - ocp-east
      remoteUser: core
      exec:
        commands:
          - - /usr/bin/uptime
`

// Proves: CONTROLLER-29.
func TestUninstallWithResidualPolicy(t *testing.T) {
	s := workspace.Store{Root: t.TempDir()}
	dir := filepath.Join(s.Root, "policies")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "ctx-"+strings.Repeat("a", 32)+".yaml")
	if err := os.WriteFile(file, []byte(sessionPolicyFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.CanUninstall(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if s.CanUninstall() == nil {
		t.Fatal("accepted unsafe policy file")
	}
}

func TestPolicyReview(t *testing.T) {
	const policy = sessionPolicyFixture
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	run := func(ok bool, args ...string) string {
		t.Helper()
		out.Reset()
		if code := app.Run(t.Context(), args); (code == 0) != ok {
			t.Fatalf("%v exit %d: %s", args, code, out.String())
		}
		return out.String()
	}
	run(true, "context", "init", "--from-dir", "../../examples/cloud-platform/input-files", "--name", "lab", "--yes")
	run(true, "context", "use", "--name", "lab")
	file := filepath.Join(t.TempDir(), "policy.yaml")
	write := func(p string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(p), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(policy)
	preview := run(true, "access", "set", "--from-file", file, "--dry-run", "-o", "json")
	if !json.Valid([]byte(preview)) || !strings.Contains(preview, "ocp-east-01") || !strings.Contains(preview, "root") {
		t.Fatal(preview)
	}
	empty := run(true, "access", "show")
	run(true, "access", "set", "--from-file", file, "--yes")
	installed := run(true, "access", "show")
	if !strings.Contains(installed, "/usr/bin/uptime") || strings.Contains(installed, "ocp-east-01") {
		t.Fatal(installed)
	}
	for _, bad := range []string{strings.Replace(policy, "ocp-east", "missing", 1), strings.Replace(policy, "root", "bootwright-inexistent-user-217379", 1), policy + policy} {
		write(bad)
		run(false, "access", "set", "--from-file", file, "--yes")
		if run(true, "access", "show") != installed {
			t.Fatal("denial changed active policy")
		}
	}
	for range 2 {
		run(true, "access", "delete", "--yes")
		if run(true, "access", "show") != empty {
			t.Fatal("policy retained")
		}
	}
}
