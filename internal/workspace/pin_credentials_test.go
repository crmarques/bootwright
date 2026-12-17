package workspace

import (
	"maps"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Proves: SECRETS-22
//
// PinCredentials reserves one version per produced part of each kind that
// produces credentials, and nothing for any other kind.
func TestPinCredentialsKeysPerKind(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		object string
		want   []string
	}{
		{"OpenShiftCluster/ocp", []string{"OpenShiftCluster/ocp/installer-state", "OpenShiftCluster/ocp/kubeadmin-password", "OpenShiftCluster/ocp/kubeconfig"}},
		{"CephClient/app", []string{"CephClient/app/key"}},
		{"CephCluster/ceph", nil},
		{"Machine/node", nil},
		{"CephPool/pool", nil},
	} {
		op := &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{{Object: tc.object}}}}
		if err = c.PinCredentials(op, false); err != nil {
			t.Fatal(tc.object, err)
		}
		got := slices.Sorted(maps.Keys(op.SecretVersions))
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s pins %v, want %v", tc.object, got, tc.want)
		}
		for key, id := range op.SecretVersions {
			if id == "" {
				t.Errorf("%s: empty version for %s", tc.object, key)
			}
		}
		if err = c.PinCredentials(op, true); err != nil || !slices.Equal(slices.Sorted(maps.Keys(op.SecretVersions)), tc.want) {
			t.Errorf("%s: a continuation changed the pinned keys: %v", tc.object, err)
		}
	}
}
