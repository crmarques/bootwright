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

func TestPolicyReview(t *testing.T) {
	const policy = `apiVersion: bootwright.io/v1alpha1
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
	preview := run(true, "policy", "set", "--from-file", file, "--dry-run", "-o", "json")
	if !json.Valid([]byte(preview)) || !strings.Contains(preview, "ocp-east-01") || !strings.Contains(preview, "root") {
		t.Fatal(preview)
	}
	empty := run(true, "policy", "show")
	run(true, "policy", "set", "--from-file", file, "--yes")
	installed := run(true, "policy", "show")
	if !strings.Contains(installed, "/usr/bin/uptime") || strings.Contains(installed, "ocp-east-01") {
		t.Fatal(installed)
	}
	for _, bad := range []string{strings.Replace(policy, "ocp-east", "missing", 1), strings.Replace(policy, "root", "bootwright-inexistent-user-217379", 1), policy + policy} {
		write(bad)
		run(false, "policy", "set", "--from-file", file, "--yes")
		if run(true, "policy", "show") != installed {
			t.Fatal("denial changed active policy")
		}
	}
	for range 2 {
		run(true, "policy", "delete", "--yes")
		if run(true, "policy", "show") != empty {
			t.Fatal("policy retained")
		}
	}
}
