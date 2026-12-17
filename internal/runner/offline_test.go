package runner

import (
	"strings"
	"testing"
)

// Proves: OPENSHIFT-56
func TestOfflineRunsWithoutCallerEnvironment(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.example.test:3128")
	out, err := Offline(t.Context(), "/usr/bin/env")
	if err != nil {
		t.Fatal(err)
	}
	env := string(out)
	if strings.Contains(env, "HTTPS_PROXY") || !strings.Contains(env, "PATH=/nonexistent\n") || !strings.Contains(env, "KUBECONFIG=/dev/null\n") {
		t.Fatalf("environment leaked or incomplete:\n%s", env)
	}
	if _, err = Offline(t.Context(), "/usr/bin/false"); err == nil {
		t.Fatal("accepted a failed command")
	}
	if _, err = Offline(t.Context(), "relative/tool"); err == nil {
		t.Fatal("ran an unqualified path")
	}
}
