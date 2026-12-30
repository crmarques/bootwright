package input

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
)

// Proves: INPUT-14
func TestExample(t *testing.T) {
	const folder = "../../examples/cloud-platform"
	repository := os.DirFS(folder)
	set, err := definition.Load(bootwright.Files, repository)
	if err != nil {
		t.Fatal("the shipped definitions are wrong, see the test of internal/definition")
	}
	_, err = Load(repository, set)
	for _, e := range fail.All(err) {
		t.Error(e)
	}
}

// In the example, two clusters are a pair for Metro-DR. Without a part that the pair needs on each cluster, the input is
// refused, and nothing stops in the middle of a build: the hub that waits could not restore the pair, or no hub could trust
// the object store of a member.
//
// Proves: METRO-DR-2, METRO-DR-3, GROUPS-4
func TestExampleOfAPairLacksAPart(t *testing.T) {
	for _, c := range []struct{ binding, old, now, want string }{
		{"metro-dr-operator", "    selector:\n      matchLabels:\n        role: hub\n", "    names:\n      - hub-east\n",
			"no add-on delivers `metroDrHub` on `KubernetesCluster/hub-west`"},
		// The hubs get the certificate, and the members do not.
		{"applications-certificate", "        role: workload\n", "        role: hub\n",
			"no add-on delivers `trustedIngress` on `KubernetesCluster/"},
	} {
		repository, file := fstest.MapFS{}, "input-files/addon-bindings/"+c.binding+".yaml"
		files(t, os.DirFS("../../examples/cloud-platform"), repository, ".")
		text := string(repository[file].Data)
		if !strings.Contains(text, c.old) {
			t.Fatalf("%s does not hold %q", file, c.old)
		}
		text = strings.Replace(text, c.old, c.now, 1)
		if at := strings.Index(text, "\n  overrides:\n"); at > 0 {
			_, inputs, _ := strings.Cut(text[at:], "\n      inputs:\n        secrets:\n") // the ones of the first cluster, for all
			first, _, _ := strings.Cut(inputs, "\n")
			text = text[:at] + "\n  inputs:\n    secrets:\n" + first[4:] + "\n"
		}
		repository[file].Data = []byte(text)
		set, err := definition.Load(bootwright.Files, repository)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = Load(repository, set); err == nil || !strings.Contains(fmt.Sprint(fail.All(err)), c.want) {
			t.Errorf("%s: %v", c.binding, fail.All(err))
		}
	}
}
