package cli

import (
	"strings"
	"testing"
)

// Proves: CLI-13, CLI-14
func TestVersionFields(t *testing.T) {
	id := strings.Repeat("a", 40)
	for _, tc := range []struct{ commit, source, tag, version, build, state string }{
		{id, "clean", "", "devel+" + id, id, "clean"},
		{id, "clean", "v1.2.3", "v1.2.3", id, "clean"},
		{id, "modified", "v1.2.3", "devel+" + id + ".dirty", id, "modified"},
		{id, "", "", "devel+" + id, id, "unknown"},
		{"", "", "", "devel", "unknown", "unknown"},
		{"", "", "v1.2.3", "v1.2.3", "unknown", "unknown"},
	} {
		got := versionFields(tc.commit, tc.source, tc.tag)
		if got["version"] != tc.version || got["build"] != tc.build || got["source"] != tc.state || got["apiVersion"] != "bootwright.io/v1alpha1" {
			t.Errorf("versionFields(%+v) = %v", tc, got)
		}
	}
}
