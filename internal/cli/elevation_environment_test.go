package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/ambientroute"
	"github.com/crmarques/bootwright/internal/controller/privilege"
)

// The forwarded route survives the filter on both sides of sudo: the
// environment handed to sudo and the assignments the root process keeps.
// Proves: CONTROLLER-41, CLI-38
func TestForwardedProxySurvivesTheElevationFilter(t *testing.T) {
	values := map[string]string{"HTTPS_PROXY": "http://proxy.example.com:3128", "no_proxy": "example.org"}
	withEnvironment(t, values)
	route, err := (&command{path: "controller install"}).ambientRoute()
	if err != nil {
		t.Fatal(err)
	}
	argv := sudoArgv("/usr/bin/sudo", route.Assignments(), "/proc/1/exe", []string{"controller", "install"})
	terminator := slices.Index(argv, "--")
	if terminator < 0 || !slices.Contains(argv[:terminator], "HTTPS_PROXY=http://proxy.example.com:3128") {
		t.Fatalf("argv %q", argv)
	}
	invoker := []string{"HTTPS_PROXY=http://proxy.example.com:3128", "no_proxy=example.org", "GODEBUG=x509sha1=1", "ANSIBLE_CONFIG=/tmp/a.cfg", "TERM=xterm"}
	if got := privilege.ElevationEnvironment(invoker); !slices.Equal(got, []string{"HTTPS_PROXY=http://proxy.example.com:3128", "no_proxy=example.org", "TERM=xterm"}) {
		t.Fatalf("sudo receives %q", got)
	}
	root := map[string]string{}
	for _, assignment := range argv[1:terminator] {
		name, value, _ := strings.Cut(assignment, "=")
		if !privilege.KeptVariable(name) {
			t.Fatalf("the root process removes the forwarded %s", name)
		}
		root[name] = value
	}
	again, err := ambientroute.FromEnvironment(func(name string) (string, bool) { v, ok := root[name]; return v, ok })
	if err != nil || again.Host() != "proxy.example.com:3128" || !slices.Equal(again.Assignments(), route.Assignments()) {
		t.Fatalf("the root process reads %v %v", again, err)
	}
}
