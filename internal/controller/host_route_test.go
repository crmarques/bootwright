package controller

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/ambientroute"
)

// Proves: CLI-38, CLI-39
func TestOnlyDnfUnderAnAmbientRouteGetsProxyVariables(t *testing.T) {
	route, err := ambientroute.FromEnvironment(func(name string) (string, bool) {
		return map[string]string{"HTTPS_PROXY": "http://proxy.example.com:3128", "NO_PROXY": "example.org"}[name], true
	})
	if err != nil {
		t.Fatal(err)
	}
	routed := ambientroute.WithContext(t.Context(), route)
	if got := childEnvironment(routed, "dnf"); !slices.Contains(got, "https_proxy=http://proxy.example.com:3128") || !slices.Contains(got, "no_proxy=example.org") {
		t.Fatalf("dnf env %q", got)
	}
	for _, name := range []string{"rpm", "systemctl"} {
		if got := childEnvironment(routed, name); len(got) != 4 {
			t.Fatalf("%s env %q", name, got)
		}
	}
	if got := childEnvironment(t.Context(), "dnf"); len(got) != 4 {
		t.Fatalf("a context-bound call gets no proxy: %q", got)
	}
}
