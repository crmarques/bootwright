package v1alpha1

import (
	"errors"
	"testing"
)

func problemCodes(err error) []string {
	var codes []string
	if group, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range group.Unwrap() {
			codes = append(codes, problemCodes(child)...)
		}
		return codes
	}
	var problem *ObjectProblem
	if errors.As(err, &problem) {
		codes = append(codes, problem.Code)
	}
	return codes
}

// Proves: OPENSHIFT-58
func TestFIPSClusterRefusesEd25519NodeKey(t *testing.T) {
	ed := "ed25519"
	for _, tc := range []struct {
		name    string
		keyType *string
		want    string
	}{
		{"generated default", nil, "openshift.fips-key-incompatible"},
		{"explicit ed25519", &ed, "openshift.fips-key-incompatible"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects, _ := exampleDocuments(t)
			index := objectIndex(objects)
			cluster, _ := lookup[OpenShiftClusterSpec](index, OpenShiftCluster, "hub-east")
			key, _ := lookup[SecretSpec](index, Secret, cluster.Install.NodeSSH.KeyPairRef)
			key.Generate.KeyType = tc.keyType
			err := ValidateInfrastructure(objects)
			if err == nil || len(problemCodes(err)) != 1 || problemCodes(err)[0] != tc.want {
				t.Fatalf("got %v", err)
			}
		})
	}
	objects, _ := exampleDocuments(t)
	if err := ValidateInfrastructure(objects); err != nil {
		t.Fatal(err)
	}
	index := objectIndex(objects)
	cluster, _ := lookup[OpenShiftClusterSpec](index, OpenShiftCluster, "hub-east")
	cluster.Security.FIPS.Enabled = new(bool)
	key, _ := lookup[SecretSpec](index, Secret, cluster.Install.NodeSSH.KeyPairRef)
	key.Generate.KeyType = nil
	if err := ValidateInfrastructure(objects); err != nil {
		t.Fatal("a cluster outside FIPS mode may use ed25519", err)
	}
}

// Proves: OPENSHIFT-59
func TestReleaseRoutesCoverTheComponents(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prefixes []string
		want     string
	}{
		{"whole prefix", []string{"openshift-release-dev"}, ""},
		{"release alone", []string{"openshift-release-dev/ocp-release"}, "openshift.release-components-unmapped"},
		{"release and components", []string{"openshift-release-dev/ocp-release", "openshift-release-dev/ocp-v4.0-art-dev"}, ""},
		{"release and prefix", []string{"openshift-release-dev/ocp-release", "openshift-release-dev"}, ""},
		{"components alone", []string{"openshift-release-dev/ocp-v4.0-art-dev"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects, _ := exampleDocuments(t)
			cluster, _ := lookup[OpenShiftClusterSpec](objectIndex(objects), OpenShiftCluster, "hub-east")
			base := cluster.Install.Registries.Sources[0]
			var sources []ImageSource
			for _, prefix := range tc.prefixes {
				source := base
				source.RepositoryPrefix = prefix
				sources = append(sources, source)
			}
			cluster.Install.Registries.Sources = append(sources, cluster.Install.Registries.Sources[1:]...)
			err := ValidateInfrastructure(objects)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if codes := problemCodes(err); len(codes) != 1 || codes[0] != tc.want {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// Proves: OPENSHIFT-60
func TestVSphereClusterIsRefused(t *testing.T) {
	vsphereInstallable = true
	defer func() { vsphereInstallable = false }()
	corpus := vsphereExtras(t, refCorpus{"cloud-platform", exampleInputs(t, "cloud-platform/input-files"), nil})
	for _, explicit := range []bool{true, false} {
		b, err := ResolveBlueprint(corpus.files)
		if err != nil {
			t.Fatal(err)
		}
		cluster, _ := lookup[OpenShiftClusterSpec](objectIndex(b.Objects), OpenShiftCluster, "x-vs")
		if !explicit {
			cluster.Install.Platform = nil
		}
		vsphereInstallable = false
		err = ValidateInfrastructure(b.Objects)
		vsphereInstallable = true
		if codes := problemCodes(err); len(codes) != 1 || codes[0] != "openshift.platform-unsupported" {
			t.Fatalf("explicit %v: %v", explicit, err)
		}
	}
}
