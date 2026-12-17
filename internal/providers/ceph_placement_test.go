package providers

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func cephService(t *testing.T, spec *api.CephClusterSpec, key string) map[string]any {
	t.Helper()
	for _, doc := range spec.Orchestration.Services {
		id := doc["service_type"].(string)
		if s, ok := doc["service_id"].(string); ok {
			id += "." + s
		}
		if id == key {
			return doc
		}
	}
	t.Fatal("missing service", key)
	return nil
}

func TestCephPlacementValidateAgreesWithLayout(t *testing.T) {
	const suffix = ".machines.example.test"
	flat := func(rt *runtime, spec *api.CephClusterSpec) {
		spec.Topology.Stretch = nil
		for _, o := range rt.b.Objects {
			switch s := o.Spec.(type) {
			case *api.MachineSpec:
				s.SiteRef = ""
			case *api.NetworkSpec:
				s.SiteRefs = nil
			}
		}
	}
	place := func(service string, placement any) func(*testing.T, *runtime, *api.CephClusterSpec) {
		return func(t *testing.T, rt *runtime, spec *api.CephClusterSpec) {
			flat(rt, spec)
			cephService(t, spec, service)["placement"] = placement
		}
	}
	add := func(service string, placement any) func(*testing.T, *runtime, *api.CephClusterSpec) {
		return func(t *testing.T, rt *runtime, spec *api.CephClusterSpec) {
			flat(rt, spec)
			doc := map[string]any{"service_type": service, "spec": map[string]any{}}
			if placement != nil {
				doc["placement"] = placement
			}
			spec.Orchestration.Services = append(spec.Orchestration.Services, doc)
		}
	}
	hosts := func(names ...any) map[string]any { return map[string]any{"hosts": names} }
	cases := []struct {
		name   string
		mutate func(*testing.T, *runtime, *api.CephClusterSpec)
		accept bool
	}{
		{"stretch example", func(*testing.T, *runtime, *api.CephClusterSpec) {}, true},
		{"labels without any site", place("mgr", map[string]any{"label": "mgr"}), true},
		{"fqdn list without any site", place("mgr", hosts("ceph-dc1-01"+suffix, "ceph-dc1-02"+suffix, "ceph-dc2-01"+suffix)), true},
		{"fqdn list with counts", place("mgr", map[string]any{"hosts": []any{"ceph-dc1-01" + suffix, "ceph-dc1-02" + suffix}, "count": 2, "count_per_host": 1}), true},
		{"machine names resolve to host names", place("mgr", hosts("ceph-dc1-01", "ceph-dc1-02")), true},
		{"label and hosts", place("mgr", map[string]any{"label": "mgr", "hosts": []any{"ceph-dc1-01" + suffix}}), false},
		{"host pattern", place("mgr", map[string]any{"host_pattern": "ceph-dc1-*"}), false},
		{"hostname object", place("mgr", hosts(map[string]any{"hostname": "ceph-dc1-01" + suffix})), false},
		{"unknown host", place("mgr", hosts("ceph-dc1-01"+suffix, "other"+suffix)), false},
		{"repeated host", place("mgr", hosts("ceph-dc1-01"+suffix, "ceph-dc1-01")), false},
		{"empty host list", place("mgr", map[string]any{"hosts": []any{}}), false},
		{"unknown placement key", place("mgr", map[string]any{"label": "mgr", "unique": true}), false},
		{"empty placement", place("mgr", map[string]any{}), false},
		{"no placement", add("crash", nil), false},
		{"smb service", add("smb", map[string]any{"label": "mgr"}), false},
		{"iscsi service", add("iscsi", map[string]any{"label": "mgr"}), false},
		{"cephfs-mirror service", add("cephfs-mirror", map[string]any{"label": "mgr"}), false},
		{"stretch tiebreaker without a site", func(t *testing.T, rt *runtime, spec *api.CephClusterSpec) {
			rt.index["Machine/ceph-dc3-arbiter"].Spec.(*api.MachineSpec).SiteRef = ""
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Proves: CEPH-S13
			rt := platformRuntime(t)
			d := storage{runtime: rt, cluster: "ceph-stretch"}
			spec := rt.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
			tc.mutate(t, rt, spec)
			verr := api.ValidateCeph(rt.b.Objects)
			_, lerr := d.layout("op-" + strings.Repeat("a", 32))
			if (verr == nil) != tc.accept {
				t.Fatalf("validate accept=%v want %v: %v", verr == nil, tc.accept, verr)
			}
			if (lerr == nil) != tc.accept {
				t.Fatalf("layout accept=%v want %v: %v", lerr == nil, tc.accept, lerr)
			}
		})
	}
}

func TestCephPlacementResolvesMachineNames(t *testing.T) {
	// Proves: CEPH-10
	rt := platformRuntime(t)
	d := storage{runtime: rt, cluster: "ceph-stretch"}
	spec := rt.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
	cephService(t, spec, "mgr")["placement"] = map[string]any{"hosts": []any{"ceph-dc2-01", "ceph-dc1-02.machines.example.test"}}
	layout, err := d.layout("op-" + strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := layout.docs["mgr"]["placement"].(object)["hosts"].([]string)
	if len(got) != 2 || got[0] != "ceph-dc2-01.machines.example.test" || got[1] != "ceph-dc1-02.machines.example.test" {
		t.Fatalf("unresolved placement %v", got)
	}
}
