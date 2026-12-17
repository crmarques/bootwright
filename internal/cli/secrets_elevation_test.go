package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/privilege"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Each policy is what `sudo -ll` reported for the invoking account. Only the
// direction it logs refuses; an unlisted policy refuses both.
// Proves: SECRETS-55.
func TestSecretStreamsFollowTheSudoLoggingPolicy(t *testing.T) {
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
	for _, test := range []struct {
		name             string
		policy           privilege.Logging
		revealed, stored string
	}{
		{"no logging", privilege.Logging{Listed: true}, "", ""},
		{"input logged", privilege.Logging{Input: "log_ttyin", Listed: true}, "", "secrets.input-logged"},
		{"stdin logged", privilege.Logging{Input: "log_stdin", Listed: true}, "", "secrets.input-logged"},
		{"output logged", privilege.Logging{Output: "log_output", Listed: true}, "secrets.reveal-logged", ""},
		{"unlisted", privilege.Logging{}, "secrets.reveal-logged", "secrets.input-logged"},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := app
			app.sudoLogging = func(context.Context) privilege.Logging { return test.policy }
			for _, run := range []struct {
				args []string
				code string
			}{{reveal, test.revealed}, {set, test.stored}} {
				out.Reset()
				input := strings.NewReader("synthetic replacement\n")
				app.In = input
				exit := app.Run(t.Context(), run.args)
				var doc document
				if json.Unmarshal(out.Bytes(), &doc) != nil {
					t.Fatalf("%v: %s", run.args[:2], out.String())
				}
				if run.code == "" {
					if exit != 0 {
						t.Fatalf("%v refused: %s", run.args[:2], out.String())
					}
					continue
				}
				if exit == 0 || len(doc.Diagnostics) != 1 || doc.Diagnostics[0].Code != run.code || bytes.Contains(out.Bytes(), bytes.TrimSpace(value)) || input.Len() == 0 {
					t.Fatalf("%v: exit %d %s", run.args[:2], exit, out.String())
				}
			}
		})
	}
}

// Proves: SECRETS-55.
func TestHiddenInputRefusesBeforeReading(t *testing.T) {
	for _, policy := range []privilege.Logging{{Input: "log_input", Listed: true}, {}} {
		input := strings.NewReader("synthetic passphrase\n")
		c := &command{App: App{In: input, sudoLogging: func(context.Context) privilege.Logging { return policy }}}
		c.output = "text"
		if _, err := c.hiddenPrompt(t.Context(), "SSH password"); err == nil || !strings.HasPrefix(err.Error(), "secrets.input-logged:") {
			t.Fatalf("prompt under %+v: %v", policy, err)
		}
		if pass, err := c.password(t.Context()); err == nil || pass != nil || !strings.HasPrefix(err.Error(), "secrets.input-logged:") {
			t.Fatalf("passphrase under %+v: %v", policy, err)
		}
		if input.Len() != len("synthetic passphrase\n") {
			t.Fatalf("input was read under %+v", policy)
		}
	}
	c := &command{App: App{In: strings.NewReader("synthetic passphrase\n"), sudoLogging: func(context.Context) privilege.Logging { return privilege.Logging{Output: "log_output", Listed: true} }}}
	c.output = "json"
	if pass, err := c.password(t.Context()); err != nil || string(pass) != "synthetic passphrase" {
		t.Fatalf("output logging refused the passphrase: %q %v", pass, err)
	}
}

func clearSudo(t *testing.T) {
	t.Helper()
	for _, key := range []string{"SUDO_UID", "SUDO_GID", "SUDO_USER", "SUDO_COMMAND"} {
		t.Setenv(key, "")
	}
}
