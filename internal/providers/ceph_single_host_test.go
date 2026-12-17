package providers

import (
	"reflect"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func singleHostMutation(single bool) func(*runtime, *api.CephClusterSpec) {
	return func(_ *runtime, spec *api.CephClusterSpec) {
		spec.Topology.SingleHostDefaults = single
		spec.Topology.Stretch = nil
		spec.Topology.Hosts = spec.Topology.Hosts[:1]
		var kept []map[string]any
		for _, s := range spec.Orchestration.Services {
			switch s["service_type"] {
			case "mon", "mgr":
				kept = append(kept, s)
			case "osd":
				if s["service_id"] == "data-ceph-dc1-01" {
					kept = append(kept, s)
				}
			}
		}
		spec.Orchestration.Services = kept
		spec.Orchestration.ServiceSecrets = nil
		spec.Access.Dashboard.OIDC = nil
	}
}

func TestCephRequestCarriesSingleHostDefaults(t *testing.T) {
	// Proves: CEPH-112
	layout, err := cephFieldsLayout(t, func(*runtime, *api.CephClusterSpec) {})
	if err != nil {
		t.Fatal(err)
	}
	if layout.core["singleHostDefaults"] != false {
		t.Fatal("the profile without a declaration", layout.core["singleHostDefaults"])
	}
	layout, err = cephFieldsLayout(t, singleHostMutation(false))
	if err != nil {
		t.Fatal(err)
	}
	if layout.core["singleHostDefaults"] != false {
		t.Fatal("the profile on a false declaration", layout.core["singleHostDefaults"])
	}
	if err := workerAdmitsCore(t, layout); err != nil {
		t.Fatal("the worker refuses a false profile", err)
	}
	layout, err = cephFieldsLayout(t, singleHostMutation(true))
	if err != nil {
		t.Fatal(err)
	}
	if layout.core["singleHostDefaults"] != true {
		t.Fatalf("lost the declaration: %v", layout.core["singleHostDefaults"])
	}
	if err := workerAdmitsCore(t, layout); err != nil {
		t.Fatal("the worker refuses the one-host request", err)
	}
	if !reflect.DeepEqual(layout.hostRequest("h")["cluster"].(object)["singleHostDefaults"], true) {
		t.Fatal("the host request lost the profile")
	}
}

func TestCephSingleHostPoolDefaultsToTwoReplicas(t *testing.T) {
	// Proves: CEPH-111
	two := 2
	for name, tc := range map[string]struct {
		single     bool
		replicated *api.CephReplicated
		size, min  int
	}{
		"ordinary":                    {false, nil, 3, 2},
		"single host":                 {true, nil, 2, 2},
		"single host with a declared": {true, &api.CephReplicated{Size: &two}, 2, 2},
	} {
		t.Run(name, func(t *testing.T) {
			layout, err := cephFieldsLayout(t, singleHostMutation(tc.single))
			if err != nil {
				t.Fatal(err)
			}
			rt := platformRuntime(t)
			d := storage{runtime: rt, cluster: "ceph-stretch"}
			unit, err := d.poolUnit(layout, "lab", &api.CephPoolSpec{ClusterRef: "ceph-stretch", Role: "rbd", Replicated: tc.replicated})
			if err != nil {
				t.Fatal(err)
			}
			pool := unit.request["pool"].(object)
			if pool["size"] != tc.size || pool["minSize"] != tc.min || pool["crushRule"] != "replicated_rule" {
				t.Fatalf("pool %v", pool)
			}
			if (unit.request["singleHostDefaults"] == true) != tc.single {
				t.Fatalf("request %v", unit.request["singleHostDefaults"])
			}
		})
	}
}
