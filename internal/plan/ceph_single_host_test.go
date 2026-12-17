package plan

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: CEPH-110, CEPH-112
func TestCephSingleHostDefaultsLeaveInstalledPlansUnchanged(t *testing.T) {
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
	if spec == nil || spec.Topology.SingleHostDefaults {
		t.Fatal("the example must not declare the profile, so a cluster recorded by this build plans unchanged")
	}
	same, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range before.Steps {
		a := same.Steps[i]
		if s.ID != a.ID || s.Request != a.Request || s.Immutable != a.Immutable || s.Initial != a.Initial {
			t.Fatalf("%s: a rebuilt plan moved a digest", s.ID)
		}
	}
	spec.Topology.SingleHostDefaults = true
	after, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	moved := 0
	for i, s := range before.Steps {
		a := after.Steps[i]
		if s.ID != "CephCluster/ceph-stretch" {
			if s.Request != a.Request || s.Immutable != a.Immutable || s.Initial != a.Initial {
				t.Errorf("%s: the profile moved another step", s.ID)
			}
			continue
		}
		if s.Initial != a.Initial || s.Immutable == a.Immutable {
			t.Error("the profile must move the immutable digest of its own cluster only")
		}
		moved++
	}
	if moved != 1 {
		t.Fatal("the cluster step is missing", moved)
	}
}
