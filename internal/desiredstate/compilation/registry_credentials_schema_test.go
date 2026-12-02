package compilation_test

import (
	"slices"
	"strings"
	"testing"
)

const registryCredentialsCluster = "apiVersion: bootwright.io/v1alpha1\nkind: OpenShiftCluster\nmetadata:\n  name: ocp\nspec:\n  install:\n    registries:\n      credentials:\n"

func TestRegistryCredentialsAreUniqueByRegistryAndNameAHostOnly(t *testing.T) {
	duplicate, _ := strictYAMLCompile(t, registryCredentialsCluster+"      - {registry: cp.icr.io, credentialsRef: ibm}\n      - {registry: cp.icr.io, credentialsRef: other}\n")
	if !slices.Contains(duplicate, "api.duplicate $.spec.install.registries.credentials[1]") {
		t.Fatalf("a repeated registry was admitted: %v", duplicate)
	}
	for _, registry := range []string{"cp.icr.io/cp", "https://cp.icr.io", "cp.icr.io/"} {
		refused, _ := strictYAMLCompile(t, registryCredentialsCluster+"      - {registry: "+registry+", credentialsRef: ibm}\n")
		if !slices.Contains(refused, "api.value $.spec.install.registries.credentials[0].registry") {
			t.Fatalf("registry %q was admitted: %v", registry, refused)
		}
	}
	missing, _ := strictYAMLCompile(t, registryCredentialsCluster+"      - {registry: cp.icr.io}\n")
	if !slices.Contains(missing, "api.required $.spec.install.registries.credentials[0].credentialsRef") {
		t.Fatalf("an entry without credentialsRef was admitted: %v", missing)
	}
	admitted, _ := strictYAMLCompile(t, registryCredentialsCluster+"      - {registry: 'cp.icr.io:443', credentialsRef: ibm}\n")
	for _, finding := range admitted {
		if strings.Contains(finding, "$.spec.install.registries.credentials") && !strings.HasPrefix(finding, "api.reference ") {
			t.Fatalf("a host and port was refused: %v", admitted)
		}
	}
}
