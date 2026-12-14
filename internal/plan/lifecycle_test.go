package plan

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"testing"
)

func TestLifecycleContracts(t *testing.T) {
	for _, k := range api.Kinds() {
		c, ok := Contract(k)
		if !ok || c.Create == "" || c.Observe == "" || c.Update == "" || c.Replace == "" || c.Remove == "" || c.Recover == "" {
			t.Fatal(k)
		}
	}
	for _, s := range []Step{{Object: "CephCluster/a", Action: "configure"}, {Object: "Machine/m", Action: "join"}, {Object: "Unknown/x", Action: "verify"}} {
		if (&Plan{Steps: []Step{s}}).CheckLifecycle() == nil {
			t.Fatal(s)
		}
	}
	for _, s := range []Step{{Object: "GitServer/g", Action: "configure"}, {Object: "CephObjectUser/a", Action: "configure"}, {Object: "OpenShiftCluster/a", Action: "join"}} {
		if s.CheckRemoval() == nil {
			t.Fatal(s)
		}
	}
	if err := (Step{Object: "CephCluster/a", Action: "install"}).CheckRemoval(); err != nil {
		t.Fatal(err)
	}
}
