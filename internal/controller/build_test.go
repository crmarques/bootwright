//go:build render

package controller

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/crmarques/bootwright"
)

// `make examples` runs this one, because only a build with the tag `render` has the programs.
//
// Proves: CONTROLLER-90
func TestTheBuildHoldsHelmAndKustomize(t *testing.T) {
	for name, args := range map[string][]string{"helm": {"version", "--template", "{{.Version}}"}, "kustomize": {"version"}} {
		program, err := Unpacked(bootwright.Render, name, t.TempDir())
		ok(t, err)
		out, err := exec.Command(program, args...).Output()
		ok(t, err)
		pins, err := os.ReadFile("../../scripts/tools/" + name + "/go.mod")
		ok(t, err)
		if version := strings.TrimSpace(string(out)); !regexp.MustCompile(`(?m)/` + name + `/v[0-9] ` + regexp.QuoteMeta(version) + `( |$)`).Match(pins) {
			t.Errorf("%s has the version %q, which its go.mod does not pin", name, version)
		}
	}
}
