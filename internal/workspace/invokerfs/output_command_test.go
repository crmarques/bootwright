package invokerfs

import (
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/nativeexec"
)

// The checkout keeps its exact hardened argv and environment.
func TestCheckoutCommandPinsHardening(t *testing.T) {
	args := []string{"clone", "--template=", "--no-tags", "--", "./history.bundle", "tree"}
	want := nativeexec.Command{
		Path: "/usr/bin/git", Dir: "/stage",
		Args: []string{"--no-replace-objects", "-c", "core.hooksPath=/dev/null", "clone", "--template=", "--no-tags", "--", "./history.bundle", "tree"},
		Env: []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=file"},
	}
	if got := checkoutCommand("/stage", args); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}
