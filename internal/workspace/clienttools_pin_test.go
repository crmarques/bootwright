package workspace

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: CONTROLLER-17
// Proves: CONTROLLER-19
func TestClientToolResolutionIsPinned(t *testing.T) {
	for name, want := range map[string][]string{
		"openshift-clients-4.22.22":      {"oc", "kubectl"},
		"openshift-install-4.22.22":      {"openshift-install"},
		"openshift-install-fips-4.22.22": {"openshift-install-fips"},
		"virtctl-1.10.0":                 {"virtctl"},
		"helm-4.3.3":                     {"helm"},
		"kustomize-5.8.3":                {"kustomize"},
		"openshift-clients-x":            {"media"},
		"coreos-9.6":                     {"media"},
	} {
		if got := outputs(name); !slices.Equal(got, want) {
			t.Fatalf("%s: %v != %v", name, got, want)
		}
	}
	if version, _ := ClientDefault("virtctl"); version != "1.10.0" {
		t.Fatal(version)
	}
	if got := preferredRenderer("helm"); got != "4.3.3" {
		t.Fatal(got)
	}
	if got := preferredRenderer("kustomize"); got != "5.8.3" {
		t.Fatal(got)
	}
	if len(rendererPolicy) != 2 {
		t.Fatal(len(rendererPolicy))
	}
}

func TestCatalogRemovalReadsTheClientToolDefaults(t *testing.T) {
	env := func(helm, kustomize string) api.Object {
		return api.Object{Spec: &api.EnvironmentSpec{BuildTools: &api.BuildTools{Helm: helm, Kustomize: kustomize}}}
	}
	cluster := api.Object{Spec: &api.OpenShiftClusterSpec{Release: api.OpenShiftRelease{Version: "4.22.22"}}}
	provider := api.Object{Spec: &api.MachineProviderSpec{KubeVirt: &api.KubeVirtProvider{}}}
	for _, c := range []struct {
		name string
		obj  api.Object
		want bool
	}{
		{"helm-4.3.3", env("", ""), true},
		{"kustomize-5.8.3", env("", ""), true},
		{"helm-4.2.9", env("4.2.9", ""), true},
		{"helm-4.3.3", env("4.2.9", ""), false},
		{"kustomize-5.7.1", env("", "5.7.1"), true},
		{"openshift-clients-4.22.22", cluster, true},
		{"openshift-install-4.22.22", cluster, true},
		{"openshift-install-fips-4.22.22", cluster, true},
		{"openshift-clients-4.22.21", cluster, false},
		{"virtctl-1.10.0", provider, true},
		{"virtctl-1.9.0", provider, false},
		{"virtctl-1.10.0", api.Object{Spec: &api.MachineProviderSpec{}}, false},
		{"helm-4.3.3", cluster, false},
	} {
		if got := (CatalogRemoval{Name: c.name}).referenced(c.obj); got != c.want {
			t.Fatalf("%s %T: %v", c.name, c.obj.Spec, got)
		}
	}
	if (CatalogRemoval{Name: "virtctl-1.10.0", Version: "1"}).referenced(provider) {
		t.Fatal("versioned name matched a client tool")
	}
}
