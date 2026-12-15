package v1alpha1

import "testing"

// Proves: ENVIRONMENT-15, ENVIRONMENT-16
func TestBuildToolVersions(t *testing.T) {
	for _, value := range []string{"5", "5.8", "5.8.3", "4.10", "4.0.0", "v4", "05.8", "5.08", "5.8.03", "5.8.x", "latest", "5.8.1.2", "5.8.3-rc.1", "5.", "*"} {
		e := EnvironmentSpec{Domains: Domains{Base: "example.test"}, BuildTools: &BuildTools{Helm: value, Kustomize: value}}
		valid := value == "5" || value == "5.8" || value == "5.8.3" || value == "4.10" || value == "4.0.0"
		if err := e.validate(); (err == nil) != valid {
			t.Errorf("selector %q: %v", value, err)
		}
	}
}
