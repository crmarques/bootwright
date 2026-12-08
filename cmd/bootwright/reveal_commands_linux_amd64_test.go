//go:build linux && amd64

package main

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Every output a binding declares a reveal for exports through a complete
// command the CLI's own catalog admits as a reveal, with the context, the
// cluster and the object's own flag, so the export a withdrawal names runs as
// written; an output with no reveal is a pending administrator candidate,
// which custody never reveals.
func TestEveryRevealIsACompleteCommandTheCatalogAdmits(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	revealed := 0
	for _, binding := range resolver.Bindings() {
		bound, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		for _, output := range bound.Contract().Outputs {
			if output.Reveal == "" {
				if !output.Borrowable && !strings.HasSuffix(output.Name, "-update") {
					t.Errorf("%s/%s declares %s with no reveal", binding.Kind, binding.Implementation, output.Name)
				}
				continue
			}
			revealed++
			command := lifecycle.ExportCommand("lab", output, reconciliation.LocationCluster+"/target", "object-1")
			args := strings.Fields(command)
			class := cli.ClassifyInvocation(args[1:])
			if args[0] != "bootwright" || !class.SecretOutput || class.Command != strings.Join(strings.Fields(output.Reveal)[:2], " ") ||
				!strings.Contains(command, " --context lab ") || !strings.Contains(command, " --name target") {
				t.Errorf("%s/%s exports %s with %q, which the catalog classifies %+v", binding.Kind, binding.Implementation, output.Name, command, class)
			}
		}
	}
	if revealed == 0 {
		t.Fatal("no binding declares a reveal")
	}
}
