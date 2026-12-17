package providers

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: CONTROLLER-17
// Proves: CONTROLLER-39
func TestClientChoiceIsPinned(t *testing.T) {
	p := &runtime{store: workspace.Store{Root: t.TempDir()}}

	artifact, version, pair, err := p.clientChoice(toolpolicy.Policy{}, "virtctl/lab", engine.ToolPin{})
	if err != nil || artifact != "virtctl" || version != "1.10.0" || pair != (toolpolicy.Client{Version: "1.10.0", ServerVersion: "v1.10.0"}) {
		t.Fatal(artifact, version, pair, err)
	}
	sum := strings.Repeat("b", 64)
	policy := toolpolicy.Policy{Virtualization: map[string]toolpolicy.Client{
		"lab": {Version: "1.9.2", ServerVersion: "v1.9.2", SHA256: sum},
	}}
	if _, version, pair, err = p.clientChoice(policy, "virtctl/lab", engine.ToolPin{}); err != nil || version != "1.9.2" || pair.ServerVersion != "v1.9.2" || pair.SHA256 != sum {
		t.Fatal(version, pair, err)
	}
	if _, _, _, err = p.clientChoice(policy, "virtctl", engine.ToolPin{}); err == nil {
		t.Fatal("key without a target")
	}
	artifact, version, pair, err = p.clientChoice(policy, "running/4.22.1", engine.ToolPin{})
	if err != nil || artifact != "openshift-clients" || version != "4.22.1" || pair != (toolpolicy.Client{}) {
		t.Fatal(artifact, version, pair, err)
	}
	artifact, version, _, err = p.clientChoice(policy, "openshift-install-fips/4.22.1", engine.ToolPin{})
	if err != nil || artifact != "openshift-install-fips" || version != "4.22.1" {
		t.Fatal(artifact, version, err)
	}
}

func TestSameMinorKeepsItsRule(t *testing.T) {
	for _, c := range []struct {
		left, right string
		want        bool
	}{
		{"4.22.1", "4.22.9", true},
		{"4.22.1", "4.21.1", false},
		{"4.22", "4.22.1", false},
		{"4.22.1", "4.22.1-rc.1", false},
		{"4.2.1", "4.22.1", false},
	} {
		if got := sameMinor(c.left, c.right); got != c.want {
			t.Fatalf("%s %s: %v", c.left, c.right, got)
		}
	}
}
