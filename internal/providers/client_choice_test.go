package providers

import (
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: CONTROLLER-17
// Proves: CONTROLLER-39
func TestClientChoiceIsPinned(t *testing.T) {
	p := &runtime{store: workspace.Store{Root: t.TempDir()}}
	const sum = "a46a344917e7131c5bdebcc186804b16127b9b6606525e39beacfbb9e326e737"

	artifact, version, pair, err := p.clientChoice(toolPolicy{}, "virtctl/lab", engine.ToolPin{})
	if err != nil || artifact != "virtctl" || version != "1.10.0" || pair != (approvedClient{Version: "1.10.0", ServerVersion: "v1.10.0", SHA256: sum}) {
		t.Fatal(artifact, version, pair, err)
	}
	policy := toolPolicy{Virtualization: map[string]approvedClient{
		"lab":    {Version: "1.9.2", ServerVersion: "v1.9.2", SHA256: "b"},
		"nohost": {Version: "1.9.2", SHA256: "b"},
	}}
	if _, version, pair, err = p.clientChoice(policy, "virtctl/lab", engine.ToolPin{}); err != nil || version != "1.9.2" || pair.ServerVersion != "v1.9.2" {
		t.Fatal(version, pair, err)
	}
	if _, _, _, err = p.clientChoice(policy, "virtctl/nohost", engine.ToolPin{}); err == nil {
		t.Fatal("pair without a server version")
	}
	if _, _, _, err = p.clientChoice(policy, "virtctl", engine.ToolPin{}); err == nil {
		t.Fatal("key without a target")
	}
	artifact, version, pair, err = p.clientChoice(policy, "running/4.22.1", engine.ToolPin{})
	if err != nil || artifact != "openshift-clients" || version != "4.22.1" || pair != (approvedClient{}) {
		t.Fatal(artifact, version, pair, err)
	}
	artifact, version, _, err = p.clientChoice(policy, "openshift-install-fips/4.22.1", engine.ToolPin{})
	if err != nil || artifact != "openshift-install-fips" || version != "4.22.1" {
		t.Fatal(artifact, version, err)
	}
}

func TestVendorSourcesAreStable(t *testing.T) {
	for name, want := range map[string]string{
		"helm-4.3.3":                "6cdf79e68da335e67f615c89c9ff090ff4733dbfef5ee8fd5f93ffbdd7460656",
		"kustomize-5.8.3":           "cb9e31198d3f63b44848bd0afc4c8efc56e6cfef9c93a4a39a211940e6decd61",
		"openshift-clients-4.22.22": "dafaca983ff4a1de782fc0f281552789955a2020cdbddd8f505d16f0f7d879aa",
		"openshift-install-4.22.22": "4d7246474b54c041add1a88c99c41b26d5e0e016e0d7e395d74b61f0810445e0",
	} {
		if got := vendorDigests[name]; got != want {
			t.Fatalf("%s: %s", name, got)
		}
	}
	if got := vendorDigests["helm-4.3.4"]; got != "" {
		t.Fatal(got)
	}
	if got := vendorDigests["virtctl-1.10.0"]; got != "" {
		t.Fatal(got)
	}
	for tool, want := range map[string]string{
		"helm":              "https://get.helm.sh/helm-v1.2.3-linux-amd64.tar.gz",
		"virtctl":           "https://github.com/kubevirt/kubevirt/releases/download/v1.2.3/virtctl-v1.2.3-linux-amd64",
		"openshift-clients": "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/1.2.3/openshift-client-linux-1.2.3.tar.gz",
		"openshift-install": "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/1.2.3/openshift-install-linux-1.2.3.tar.gz",
		"oc":                "",
	} {
		if got := vendorURL(tool, "1.2.3"); got != want {
			t.Fatalf("%s: %s", tool, got)
		}
	}
	for name, want := range map[string][2]string{
		"helm-4.3.3":                {"helm", "4.3.3"},
		"openshift-clients-4.22.22": {"openshift-clients", "4.22.22"},
		"openshift-install-4.22.22": {"openshift-install", "4.22.22"},
		"virtctl-1.10.0":            {"", ""},
	} {
		if tool, version := splitDownload(name); tool != want[0] || version != want[1] {
			t.Fatalf("%s: %s %s", name, tool, version)
		}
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
