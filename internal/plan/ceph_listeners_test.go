package plan

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: CEPH-103, CEPH-S30
func TestCephListenerSourcesAreALiveUpdate(t *testing.T) {
	b := resolveSource(t, readSource(t, "../../examples/cloud-platform/input-files"))
	before, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var spec *api.CephClusterSpec
	for _, o := range b.Objects {
		if s, ok := o.Spec.(*api.CephClusterSpec); ok && o.Metadata.Name == "ceph-stretch" {
			spec = s
		}
	}
	if spec == nil || spec.Access.AllowedSources != nil {
		t.Fatal("the example must declare no listener sources, so the first build is the plan without listener sources")
	}
	spec.Access.AllowedSources = []string{"192.0.2.64/26"}
	after, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Steps) != len(after.Steps) {
		t.Fatal("listener sources changed the steps")
	}
	moved := 0
	for i, s := range before.Steps {
		a := after.Steps[i]
		if s.ID != a.ID || s.Immutable != a.Immutable || s.Initial != a.Initial || s.Action != a.Action {
			t.Fatalf("%s: listener sources moved an identity digest", s.ID)
		}
		if s.Request != a.Request {
			moved++
			if s.ID != "CephCluster/ceph-stretch" {
				t.Errorf("%s: listener sources moved another request", s.ID)
			}
		}
	}
	if moved != 1 {
		t.Fatal("listener sources must move the cluster's live request once", moved)
	}
	if c, ok := Contract(api.CephCluster); !ok || c.Update == UpdateUnsupported {
		t.Fatal("a CephCluster needs an update path for its listener sources")
	}
}
