//go:build linux && amd64

package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func remainsGolden(out *strings.Builder, label string, remains reconciliation.Remains) {
	out.WriteString("# " + label + "\n")
	for _, target := range remains {
		if target.Machine != "" {
			out.WriteString("Machine " + target.Machine + "\n")
		} else {
			out.WriteString(target.Place + "\n")
		}
		for _, line := range target.Lines {
			out.WriteString("  " + line.Location + " \"" + line.Object + "\" (" + line.Why + ")\n")
		}
	}
}

// TestTheEnvHaShapeDestroyNamesWhatRemains pins what a destroy of the
// environment-ha shape leaves: both released bare-metal clusters, each Ceph
// host's kept root, each cleared data disk and the provided arbiter's lines,
// and under erase=ceph-dc1-01:retain the waived Machine's kept contents.
func TestTheEnvHaShapeDestroyNamesWhatRemains(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	var out strings.Builder
	for _, input := range plannedCorpus(t) {
		if input.name != "env-ha-shape" {
			continue
		}
		for _, render := range []struct {
			label       string
			relaxations map[string]string
		}{{"destroy", nil}, {"destroy --authorize erase=ceph-dc1-01:retain", map[string]string{"ceph-dc1-01": lifecycle.EraseRetain}}} {
			removal, err := lifecycle.RemovalPreview(context.Background(), resolver, input.plan.Plan, render.relaxations)
			if err != nil {
				t.Fatalf("%s: the removal refuses: %v", render.label, diagnostics.Of(err))
			}
			remainsGolden(&out, render.label, reconciliation.RemainsOf(removal.Plan))
		}
	}
	text := out.String()
	if text == "" {
		t.Fatal("the planning corpus plans no env-ha-shape")
	}
	for _, named := range []string{
		"Machine ocp-east-01\n",
		"Machine ocp-west-03\n",
		"machine/ocp-east-01/root \"the installed cluster ocp-east on the disks of ocp-east-01\" (released, left as it is)",
		"machine/ocp-west-03/root \"the installed cluster ocp-west on the disks of ocp-west-03\" (released, left as it is)",
		"machine/ceph-dc2-03/root \"the installed operating system of ceph-dc2-03\"",
		"machine/ceph-dc1-01/disk/EXAMPLE-CEPH-DC1-01-D01 \"serial:EXAMPLE-CEPH-DC1-01-D01\" (cleared, not sanitized)",
		"(kept by erase=ceph-dc1-01:retain)",
		"Machine ceph-dc3-arbiter\n",
		"(your host; Bootwright did not install it)",
	} {
		if !strings.Contains(text, named) {
			t.Errorf("the Remains do not name %q", named)
		}
	}
	if plain, _, _ := strings.Cut(text, "# destroy --authorize"); strings.Contains(plain, "service/") {
		t.Error("the plain Remains name a Ceph effect that leaves with its hosts")
	}
	matchesTextGolden(t, filepath.Join("remains", "env-ha-shape"), []byte(text))
}
