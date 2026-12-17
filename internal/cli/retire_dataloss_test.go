package cli

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: PLAN-9
//
// The kinds whose destroy is reviewed as data loss come from the Contract
// DataLoss column and match the set the retirement review used before.
func TestDestroyLosesDataByKind(t *testing.T) {
	for _, kind := range api.Kinds() {
		name := string(kind)
		want := name == "Machine" || strings.HasPrefix(name, "Ceph") || name == "OpenShiftCluster" || name == "Registry" || name == "ArtifactServer"
		if got := destroyLosesData(name + "/x"); got != want {
			t.Fatalf("%s: %v, want %v", kind, got, want)
		}
	}
	if destroyLosesData("Unknown/x") || destroyLosesData("") {
		t.Fatal("unknown kind loses data")
	}
}
