package delivery

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
)

// Proves: VERSIONS-5
func TestTargetFactReleaseChannel(t *testing.T) {
	for _, c := range []struct {
		version, channel, want string
		ok                     bool
	}{
		{"4.22.1", "", "stable-4.22", true},
		{"4.22.1", "fast-4.22", "fast-4.22", true},
		{"4.22", "", "stable-4.22", true},
		{"4.22.1.2", "", "stable-4.22", true},
		{"04.022.1", "", "stable-04.022", true},
		{"4", "", "", false},
		{"4", "custom", "", false},
		{"", "", "", false},
	} {
		cluster := api.Object{Kind: api.OpenShiftCluster, Metadata: api.Metadata{Name: "east"}, Spec: &api.OpenShiftClusterSpec{Release: api.OpenShiftRelease{Version: c.version, Channel: c.channel}}}
		env := api.Object{Kind: api.Environment, Metadata: api.Metadata{Name: "env"}, Spec: &api.EnvironmentSpec{}}
		b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{Objects: []api.Object{env, cluster}}}
		got, ok := TargetFact(b, cluster, "releaseChannel")
		if got != c.want || ok != c.ok {
			t.Errorf("version %q channel %q: got %q, %v, want %q, %v", c.version, c.channel, got, ok, c.want, c.ok)
		}
	}
}
