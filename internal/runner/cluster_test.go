package runner

import (
	"strings"
	"testing"
)

func TestAccessIsolation(t *testing.T) {
	const wire = `apiVersion: v1
kind: Config
current-context: admin

clusters:
  - name: cluster
    cluster:
      server: https://api.example.test:6443
      certificate-authority-data: eA==

contexts:
  - name: admin
    context:
      cluster: cluster
      user: admin

users:
  - name: admin
    user:
      token: fake
`
	endpoint := "https://api.example.test:6443"
	if err := ValidateAccess([]byte(wire), endpoint); err != nil {
		t.Fatal(err)
	}
	// Proves: OPENSHIFT-16
	if err := ValidateAccess([]byte(strings.Replace(wire, "apiVersion: v1\nkind: Config\n", "", 1)), endpoint); err != nil {
		t.Fatal("refused the installer's headerless kubeconfig:", err)
	}
	for _, input := range []string{strings.Replace(wire, "apiVersion: v1", "apiVersion: v2", 1), strings.Replace(wire, "kind: Config", "kind: Other", 1), strings.Replace(wire, "kind: Config\n", "", 1), wire + "      exec: {}\n", strings.Replace(wire, "token: fake", "tokenFile: /tmp/private", 1), strings.Replace(wire, "api.example", "other.example", 1), wire + "---\nkind: Config\n"} {
		if ValidateAccess([]byte(input), endpoint) == nil {
			t.Fatal("accepted indirect access")
		}
	}
}
