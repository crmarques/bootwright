package installation

import (
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
)

const (
	collectionPlugins = "../../../ansible/collections/ansible_collections/bootwright/core/plugins/"
	protocolPlugin    = collectionPlugins + "action/managedos_install_protocol.py"
)

func pythonSource(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestThePythonNetworkAttributeTupleIsTheGoListInOrder(t *testing.T) {
	tuple := regexp.MustCompile(`(?s)NETWORK_ATTRIBUTES = \((.*?)\n\)`).FindStringSubmatch(pythonSource(t, protocolPlugin))
	if tuple == nil {
		t.Fatal("the protocol plugin declares no NETWORK_ATTRIBUTES tuple")
	}
	var python []string
	for _, quoted := range regexp.MustCompile(`"([a-z0-9.-]+)"`).FindAllStringSubmatch(tuple[1], -1) {
		python = append(python, quoted[1])
	}
	if !slices.Equal(python, NetworkAttribute("").Values()) {
		t.Fatalf("Python attributes %v differ from Go %v", python, NetworkAttribute("").Values())
	}
}

func TestThePythonDifferenceBoundsAreTheGoBounds(t *testing.T) {
	if bound := regexp.MustCompile(`(?m)^VALUE_BOUND = (\d+)$`).FindStringSubmatch(pythonSource(t, collectionPlugins+"module_utils/host_text.py")); bound == nil || bound[1] != "200" || (NetworkValueBound{}).MaxBytes() != 200 {
		t.Fatalf("value bound %v, Go %d", bound, NetworkValueBound{}.MaxBytes())
	}
	if count := regexp.MustCompile(`(?m)^MAX_DIFFERENCES = (\d+)$`).FindStringSubmatch(pythonSource(t, protocolPlugin)); count == nil || count[1] != "16" || maxNetworkDifferences != 16 {
		t.Fatalf("difference count %v, Go %d", count, maxNetworkDifferences)
	}
	if python := regexp.MustCompile(`(?m)^NETWORK_OBJECT = re\.compile\(r"(.*)"\)$`).FindStringSubmatch(pythonSource(t, protocolPlugin)); python == nil ||
		python[1] != `routes|dns|interface/[A-Za-z0-9_.:@+-]{1,64}(/option/[a-z0-9_-]{1,64})?` {
		t.Fatalf("object grammar %v differs from Go %s", python, networkObject)
	}
	var _ adapterprotocol.TextBound = NetworkValueBound{}
}
