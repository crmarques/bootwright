package v1alpha1

import (
	"strings"
	"testing"
)

var releaseVersionCases = []struct {
	version string
	valid   bool
}{
	{"4.22.1", true},
	{"4.0.0", true},
	{"0.0.0", true},
	{"10.20.30", true},
	{"3.9.1", true},
	{"99999999999999999999.0.0", true},
	{"4.22", false},
	{"4", false},
	{"", false},
	{"4.22.1.2", false},
	{"04.22.1", false},
	{"4.022.1", false},
	{"4.22.01", false},
	{"4.22.1-rc.1", false},
	{"v4.22.1", false},
	{" 4.22.1", false},
	{"4.22.1 ", false},
	{"4.22.1\n", false},
	{"4.22.x", false},
	{"4..1", false},
}

var releaseChannelCases = []struct {
	version, channel string
	valid            bool
}{
	{"4.22.1", "stable-4.22", true},
	{"4.22.1", "fast-4.22", true},
	{"4.22.1", "candidate-4.22", true},
	{"4.22.1", "eus-4.22", true},
	{"4.22.1", "stable-4.23", true},
	{"4.22.1", "stable-5.0", true},
	{"4.22.1", "stable-4.21", false},
	{"4.22.1", "stable-4.9", false},
	{"4.9.1", "stable-4.10", true},
	{"4.22.1", "stable-4.022", false},
	{"4.22.1", "stable-04.22", false},
	{"4.22.1", "stable-4.22.1", true},
	{"4.22.1", "stable-4", true},
	{"4.22.1", "custom", true},
	{"4.22.1", "Custom.1-a", true},
	{"4.22.1", "unknown-4.1", true},
	{"4.22.1", "-bad", false},
	{"4.22.1", ".bad", false},
	{"4.22.1", "bad_name", false},
	{"4.22.1", "bad name", false},
	{"4.22.1", "", false},
	{"4.22.1", "a" + strings.Repeat("b", 126), true},
	{"4.22.1", "a" + strings.Repeat("b", 127), false},
	{"4.22", "stable-4.22", false},
	{"", "stable-4.22", false},
}

// Proves: VERSIONS-8
func TestReleaseGrammarClusterVersion(t *testing.T) {
	for _, c := range releaseVersionCases {
		err := OpenShiftClusterSpec{Release: OpenShiftRelease{Version: c.version}}.validate()
		refused := err != nil && err.Error() == "spec.release.version requires major.minor.patch"
		if refused == c.valid {
			t.Errorf("cluster version %q: valid=%v, refusal=%v", c.version, c.valid, err)
		}
	}
}

// Proves: VERSIONS-8
func TestReleaseGrammarChannel(t *testing.T) {
	for _, c := range releaseChannelCases {
		if got := (OpenShiftRelease{Version: c.version, Channel: c.channel}).ValidChannel(); got != c.valid {
			t.Errorf("version %q channel %q: got %v, want %v", c.version, c.channel, got, c.valid)
		}
	}
}

// Proves: VERSIONS-8
func TestReleaseGrammarRouteStep(t *testing.T) {
	const top = "99999999999999999999.99999999999999999999.99999999999999999999"
	for _, c := range releaseVersionCases {
		from := ReleasePathSpec{Steps: []ReleaseStep{{From: c.version, To: top, Channel: "custom"}}}.validate() == nil
		if from != c.valid {
			t.Errorf("route from %q: got %v, want %v", c.version, from, c.valid)
		}
		to := ReleasePathSpec{Steps: []ReleaseStep{{From: "0.0.0", To: c.version, Channel: "custom"}}}.validate() == nil
		if want := c.valid && c.version != "0.0.0"; to != want {
			t.Errorf("route to %q: got %v, want %v", c.version, to, want)
		}
	}
	for _, c := range releaseChannelCases {
		got := ReleasePathSpec{Steps: []ReleaseStep{{From: "0.0.0", To: c.version, Channel: c.channel}}}.validate() == nil
		if got != c.valid {
			t.Errorf("route to %q channel %q: got %v, want %v", c.version, c.channel, got, c.valid)
		}
	}
}

// Proves: VERSIONS-8
func TestReleaseGrammarAdvances(t *testing.T) {
	for _, c := range []struct {
		from, to string
		want     bool
	}{
		{"4.9.8", "4.9.10", true},
		{"4.9.10", "4.9.8", false},
		{"4.9.8", "4.9.8", false},
		{"4.9.10", "4.10.0", true},
		{"4.10.0", "4.9.10", false},
		{"4.22.1", "5.0.0", true},
		{"9.0.0", "10.0.0", true},
		{"10.0.0", "9.0.0", false},
		{"99999999999999999999.0.0", "99999999999999999999.0.1", true},
	} {
		if got := advances(c.from, c.to); got != c.want {
			t.Errorf("advances(%q, %q) = %v, want %v", c.from, c.to, got, c.want)
		}
	}
}

// Proves: VERSIONS-8
func TestReleaseGrammarBuildToolSelector(t *testing.T) {
	for selector, want := range map[string]bool{
		"1": true, "1.2": true, "1.2.3": true, "0": true, "0.0.0": true, "10.20.30": true,
		"": false, "1.2.3.4": false, "01": false, "1.02": false, "1.2.03": false, "v1": false, "1.x": false, "1.2.3-rc": false, " 1": false, "1\n": false,
	} {
		if got := ValidBuildToolSelector(selector); got != want {
			t.Errorf("build tool selector %q: got %v, want %v", selector, got, want)
		}
	}
}

// Proves: VERSIONS-8
func TestReleaseGrammarDerivedChannel(t *testing.T) {
	for _, c := range []struct{ version, channel, want string }{
		{"4.22.1", "", "stable-4.22"},
		{"4.22.1", "fast-4.22", "fast-4.22"},
		{"4.22", "", "stable-4.22"},
		{"4.22.1.2", "", "stable-4.22"},
		{"4", "", ""},
		{"", "", ""},
		{"4", "custom", "custom"},
		{"04.022.1", "", "stable-04.022"},
	} {
		object := Object{Kind: OpenShiftCluster, Spec: &OpenShiftClusterSpec{Release: OpenShiftRelease{Version: c.version, Channel: c.channel}}}
		ApplyDerivedDefaults([]Object{object})
		if got := object.Spec.(*OpenShiftClusterSpec).Release.Channel; got != c.want {
			t.Errorf("version %q channel %q: derived %q, want %q", c.version, c.channel, got, c.want)
		}
	}
}
