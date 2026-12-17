package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace"
)

// A fresh-context dry run lists the ArtifactServer, the inventory boots and
// the installations in one plan, and machine discover plans the
// ArtifactServer as a prerequisite of its inventory step instead of refusing.
//
// Proves: MACHINES-33, MACHINES-58, MACHINES-S30.
func TestFreshContextPlansTheInventoryBoots(t *testing.T) {
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "operator"}, Local: offlineRunner{}, Out: &out, Err: &out}
	if code := app.Run(t.Context(), []string{"context", "init", "--default", "--yes", "--name", "trial", "--from-dir", "../plan/testdata/fixtures/baremetal-inventory"}); code != 0 {
		t.Fatal(out.String())
	}
	out.Reset()
	app.Run(t.Context(), []string{"apply", "--dry-run"})
	text := out.String()
	t.Log(text)
	order := []string{"ArtifactServer/artifact-server", "Machine/machine-01\n      inventory", "Machine/node-01\n      inventory", "OpenShiftCluster/sno"}
	at := -1
	for _, want := range order {
		i := strings.Index(text, want)
		if i <= at {
			t.Fatalf("the dry run must list %s after the earlier steps:\n%s", want, text)
		}
		at = i
	}
	if strings.Contains(text, "machine discover") || strings.Contains(text, "bmc info") || !strings.Contains(text, "Resolve the blocked step of Machine/node-01 first") {
		t.Fatal("a fresh apply must not ask for a separate discovery", text)
	}

	out.Reset()
	app.Run(t.Context(), []string{"machine", "discover", "--name", "node-01", "--dry-run"})
	text = out.String()
	t.Log(text)
	if !strings.Contains(text, "ArtifactServer/artifact-server") || !strings.Contains(text, "inventory") || strings.Contains(text, "prepare the inventory listener first") || strings.Contains(text, "OpenShiftCluster/sno") {
		t.Fatal("machine discover must plan the ArtifactServer before the inventory step", text)
	}
}
