package providers

import (
	"strings"
	"testing"
)

// Proves: VERSIONS-9
func TestRenderedTargetReleaseGrammar(t *testing.T) {
	for _, c := range []struct {
		version, channel string
		valid            bool
	}{
		{"4.22.27", "stable-4.22", true},
		{"4.0.0", "stable-4.0", true},
		{"4.0.0", "custom", true},
		{"4.22.27", "stable-4.23", true},
		{"4.22.27", "stable-4.21", false},
		{"4.22.27", "", false},
		{"4.22.27", "-bad", false},
		{"4.22.27", "a" + strings.Repeat("b", 127), false},
		{"3.9.1", "stable-3.9", false},
		{"5.0.0", "stable-5.0", false},
		{"10.1.1", "stable-10.1", false},
		{"0.0.0", "custom", false},
		{"4.22", "stable-4.22", false},
		{"4", "stable-4.22", false},
		{"4.22.27.1", "stable-4.22", false},
		{"04.22.27", "stable-4.22", false},
		{"4.022.27", "stable-4.22", false},
		{"4.22.027", "stable-4.22", false},
		{"4.22.27-rc.1", "stable-4.22", false},
		{"v4.22.27", "stable-4.22", false},
		{"4.22.27\n", "stable-4.22", false},
		{"", "stable-4.22", false},
	} {
		cv := object{"apiVersion": "config.openshift.io/v1", "kind": "ClusterVersion", "metadata": object{"name": "version"}, "spec": object{"channel": c.channel, "desiredUpdate": object{"version": c.version}}}
		_, err := renderedTarget([]object{cv})
		if (err == nil) != c.valid {
			t.Errorf("version %q channel %q: error %v, want valid=%v", c.version, c.channel, err, c.valid)
		}
	}
}
