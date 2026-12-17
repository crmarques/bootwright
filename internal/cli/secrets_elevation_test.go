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

// Each case is the sudo metadata a session of that shape carries. A refusal
// fires on any one variable, so a partial environment cannot bypass it.
// Proves: SECRETS-55.
func TestRevealLoggedRefusesEverySudoShape(t *testing.T) {
	value := []byte("synthetic private bytes\n")
	file := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(file, value, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "operator"}, Out: &out, Err: &out}
	clearSudo(t)
	for _, args := range [][]string{
		{"context", "init", "--name", "lab", "--from-dir", "../../examples/cloud-platform/input-files", "--yes"},
		{"context", "use", "--name", "lab"},
		{"secret", "set", "--of", "OpenShiftCluster/ocp-east", "--part", "kubeconfig", "--from-file", file, "--yes"},
	} {
		out.Reset()
		if exit := app.Run(t.Context(), args); exit != 0 {
			t.Fatalf("%v: %d %s", args, exit, out.String())
		}
	}
	reveal := []string{"secret", "reveal", "--of", "OpenShiftCluster/ocp-east", "--part", "kubeconfig", "-o", "json"}
	set := []string{"secret", "set", "--of", "OpenShiftCluster/ocp-east", "--part", "kubeconfig", "--yes", "-o", "json"}
	shapes := map[string]map[string]string{
		"direct sudo":    {"SUDO_UID": "1000", "SUDO_GID": "1000", "SUDO_USER": "operator", "SUDO_COMMAND": "/usr/bin/bootwright secret reveal"},
		"sudo -i":        {"SUDO_UID": "1000", "SUDO_GID": "1000", "SUDO_USER": "operator", "SUDO_COMMAND": "/bin/bash"},
		"self-elevation": {"SUDO_UID": "1000", "SUDO_GID": "1000", "SUDO_USER": "operator", "SUDO_COMMAND": "/proc/4242/exe secret reveal"},
		"only SUDO_GID":  {"SUDO_GID": "1000"},
		"only SUDO_USER": {"SUDO_USER": "operator"},
	}
	for name, env := range shapes {
		t.Run(name, func(t *testing.T) {
			clearSudo(t)
			for key, v := range env {
				t.Setenv(key, v)
			}
			for _, args := range [][]string{reveal, set} {
				out.Reset()
				app.In = strings.NewReader("synthetic replacement\n")
				exit := app.Run(t.Context(), args)
				var doc document
				if exit == 0 || json.Unmarshal(out.Bytes(), &doc) != nil || len(doc.Diagnostics) != 1 || doc.Diagnostics[0].Code != "secrets.reveal-logged" || bytes.Contains(out.Bytes(), bytes.TrimSpace(value)) {
					t.Fatalf("%v: exit %d %s", args[:2], exit, out.String())
				}
			}
		})
	}
	clearSudo(t)
	out.Reset()
	app.In = nil
	if exit := app.Run(t.Context(), reveal); exit != 0 || !strings.Contains(out.String(), "synthetic private bytes") {
		t.Fatalf("an unelevated reveal is refused: %d %s", exit, out.String())
	}
}

func clearSudo(t *testing.T) {
	t.Helper()
	for _, key := range []string{"SUDO_UID", "SUDO_GID", "SUDO_USER", "SUDO_COMMAND"} {
		t.Setenv(key, "")
	}
}
