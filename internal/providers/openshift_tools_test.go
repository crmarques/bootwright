package providers

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestRequiredToolKeysPinInstallerAndClientNames(t *testing.T) {
	yes := true
	cases := []struct {
		name string
		fips *api.OpenShiftSecurity
		want []string
	}{
		{"absent", nil, []string{"openshift-clients/4.22.22", "openshift-clients/4.22.30", "openshift-install/4.22.22"}},
		{"disabled", &api.OpenShiftSecurity{FIPS: &api.FIPSConfig{}}, []string{"openshift-clients/4.22.22", "openshift-clients/4.22.30", "openshift-install/4.22.22"}},
		{"enabled", &api.OpenShiftSecurity{FIPS: &api.FIPSConfig{Enabled: &yes}}, []string{"openshift-clients/4.22.22", "openshift-clients/4.22.30", "openshift-install-fips/4.22.22"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spec := &api.OpenShiftClusterSpec{Release: api.OpenShiftRelease{Version: "4.22.22"}, Security: c.fips}
			rt := &runtime{
				index: map[string]api.Object{"OpenShiftCluster/c": {Kind: "OpenShiftCluster", Metadata: api.Metadata{Name: "c"}, Spec: spec}},
				op: &engine.Operation{
					Plan:     &plan.Plan{Steps: []plan.Step{{Object: "OpenShiftCluster/c"}}},
					Rebuilds: map[string]engine.Rebuild{"c": {Steps: []engine.ReleaseHop{{To: "4.22.30"}}}},
				},
			}
			keys, _ := rt.requiredTools(&engine.State{})
			if !slices.Equal(keys, c.want) {
				t.Fatalf("%v != %v", keys, c.want)
			}
		})
	}
}

func TestInstallerAndArtifactNamesAreStable(t *testing.T) {
	for fips, want := range map[bool][2]string{
		false: {"openshift-install-4.22.22", "openshift-clients-4.22.22"},
		true:  {"openshift-install-fips-4.22.22", "openshift-clients-4.22.22"},
	} {
		installer, clients := openshiftArtifacts("4.22.22", fips)
		if installer != want[0] || clients != want[1] {
			t.Fatalf("fips=%v: %s %s", fips, installer, clients)
		}
	}
	if installerName(false) != "openshift-install" || installerName(true) != "openshift-install-fips" {
		t.Fatal(installerName(false), installerName(true))
	}
}

func TestInstallDocumentsReadTheSingleFIPSDerivation(t *testing.T) {
	yes := true
	for _, c := range []struct {
		security *api.OpenShiftSecurity
		want     bool
		present  bool
	}{
		{nil, false, false},
		{&api.OpenShiftSecurity{}, false, false},
		{&api.OpenShiftSecurity{FIPS: &api.FIPSConfig{}}, false, true},
		{&api.OpenShiftSecurity{FIPS: &api.FIPSConfig{Enabled: &yes}}, true, true},
	} {
		spec := &api.OpenShiftClusterSpec{Security: c.security}
		if openshiftFIPS(spec) != c.want {
			t.Fatalf("%+v", c)
		}
		docs := installDocuments{install: object{}}
		if c.security != nil && c.security.FIPS != nil {
			docs.install["fips"] = openshiftFIPS(spec)
		}
		if _, ok := docs.install["fips"]; ok != c.present || docs.fips() != c.want {
			t.Fatalf("%+v", c)
		}
	}
}
