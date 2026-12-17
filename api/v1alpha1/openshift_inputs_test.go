package v1alpha1

import (
	"errors"
	"strings"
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

func vsphereCluster(t *testing.T) ([]Object, map[string]Object, *OpenShiftClusterSpec, *VSphereProvider) {
	t.Helper()
	corpus := vsphereExtras(t, refCorpus{"cloud-platform", exampleInputs(t, "cloud-platform/input-files"), nil})
	b, err := ResolveBlueprint(corpus.files)
	if err != nil {
		t.Fatal(err)
	}
	index := objectIndex(b.Objects)
	cluster, _ := lookup[OpenShiftClusterSpec](index, OpenShiftCluster, "x-vs")
	provider, _ := lookup[MachineProviderSpec](index, MachineProvider, "x-vsphere")
	return b.Objects, index, cluster, provider.VSphere
}

// Proves: OPENSHIFT-60, OPENSHIFT-S20
func TestVSphereClusterValidatesWithOneDomain(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		objects, index, cluster, _ := vsphereCluster(t)
		if !explicit {
			cluster.Install.Platform = nil
		}
		if err := ValidateInfrastructure(objects); err != nil {
			t.Fatalf("explicit %v: %v", explicit, err)
		}
		domain, err := cluster.VSphereDomain(index, func(ref string) string {
			m, _ := lookup[MachineSpec](index, Machine, ref)
			return m.Network.Addresses[0].Address
		})
		if err != nil || domain.Placement.Name != "compute" || domain.VCenter.Name != "main" || domain.Portgroup != "machine-east" || domain.CredentialsRef != "v-cred2" {
			t.Fatalf("domain %+v err %v", domain, err)
		}
	}
}

// Proves: OPENSHIFT-60, OPENSHIFT-S27
func TestVSphereClusterAcrossPlacementsIsRefused(t *testing.T) {
	objects, index, _, provider := vsphereCluster(t)
	second := provider.Placements[0]
	second.Name = "compute-b"
	second.ComputeCluster = "/dc/host/compute-b"
	provider.Placements = append(provider.Placements, second)
	profile := provider.MachineProfiles[0]
	profile.Name, profile.PlacementRef = "master-b", "compute-b"
	provider.MachineProfiles = append(provider.MachineProfiles, profile)
	machine, _ := lookup[MachineSpec](index, Machine, "x-vs-master-02")
	machine.Hardware.ProfileRef = "master-b"
	err := ValidateInfrastructure(objects)
	if codes := problemCodes(err); len(codes) != 1 || codes[0] != "openshift.platform-unsupported" || !strings.Contains(err.Error(), "spec.nodes[1]") {
		t.Fatalf("got %v", err)
	}
}

// Proves: OPENSHIFT-60, OPENSHIFT-S27
func TestVSphereClusterOnATaggedInstallNetworkIsRefused(t *testing.T) {
	_, index, cluster, provider := vsphereCluster(t)
	attachment := &provider.NetworkAttachments[0]
	attachment.TaggedNetworkRefs, attachment.UntaggedNetworkRef = []string{attachment.UntaggedNetworkRef}, ""
	_, err := cluster.VSphereDomain(index, func(ref string) string {
		m, _ := lookup[MachineSpec](index, Machine, ref)
		return m.Network.Addresses[0].Address
	})
	var coded *codedError
	if !errors.As(err, &coded) || coded.code != "openshift.platform-unsupported" || !strings.Contains(err.Error(), "spec.nodes[0]") {
		t.Fatalf("got %v", err)
	}
}
