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
