package input

import (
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

// In the example, the operators of a pair for Metro-DR are on both hubs. On the active one alone, they are refused: the
// other hub could not restore what they need.
//
// Proves: METRO-DR-2, GROUPS-4
func TestExampleWithAnOperatorOnOneHub(t *testing.T) {
	const file, both = "input-files/addon-bindings/metro-dr-operator.yaml", "    selector:\n      matchLabels:\n        role: hub\n"
	repository := fstest.MapFS{}
	files(t, os.DirFS("../../examples/cloud-platform"), repository, ".")
	if !strings.Contains(string(repository[file].Data), both) {
		t.Fatalf("%s does not select both hubs", file)
	}
	repository[file].Data = []byte(strings.Replace(string(repository[file].Data), both, "    names:\n      - hub-east\n", 1))
	set, err := definition.Load(bootwright.Files, repository)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Load(repository, set)
	if found := fail.All(err); len(found) != 1 || !strings.Contains(found[0].Error(), "no add-on delivers `metroDrHub` on `KubernetesCluster/hub-west`") {
		t.Errorf("it is not refused, or for another reason: %v", err)
	}
}
