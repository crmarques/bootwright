package v1alpha1

import (
	"slices"
	"strings"
	"testing"
)

func singleHostCeph(t *testing.T) ([]Object, *CephClusterSpec) {
	t.Helper()
	docs, c := cephExample(t)
	docs = slices.DeleteFunc(docs, func(o Object) bool {
		_, member := o.Spec.(CephMember)
		return member
	})
	c.Topology.SingleHostDefaults = true
	c.Topology.Stretch = nil
	c.Topology.Hosts = c.Topology.Hosts[:1]
	c.Access.Dashboard.OIDC = nil
	var kept []map[string]any
	for _, s := range c.Orchestration.Services {
		switch s["service_type"] {
		case "mon", "mgr":
			kept = append(kept, s)
		case "osd":
			if s["service_id"] == "data-ceph-dc1-01" {
				kept = append(kept, s)
			}
		}
	}
	c.Orchestration.Services = kept
	c.Orchestration.ServiceSecrets = nil
	c.AuxiliaryImages = nil
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
	return docs, c
}

// Proves: CEPH-1, CEPH-110
func TestCephSingleHostAdmission(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*CephClusterSpec)
		accept bool
	}{
		{"one host with two data disks", func(*CephClusterSpec) {}, true},
		{"a second host", func(c *CephClusterSpec) {
			c.Topology.Hosts = append(c.Topology.Hosts, CephHost{MachineRef: "ceph-dc1-02", Labels: []string{"osd"}})
		}, false},
		{"stretch", func(c *CephClusterSpec) {
			c.Topology.Stretch = &CephStretch{DataSiteRefs: []string{"dc1", "dc2"}, TiebreakerMachineRef: "ceph-dc1-01"}
		}, false},
		{"one data disk", func(c *CephClusterSpec) {
			for _, s := range c.Orchestration.Services {
				if s["service_type"] == "osd" {
					devices := s["spec"].(map[string]any)["data_devices"].(map[string]any)
					devices["paths"] = devices["paths"].([]any)[:1]
				}
			}
		}, false},
		{"the bootstrap host is not the host", func(c *CephClusterSpec) { c.Topology.BootstrapMachineRef = "ceph-dc1-02" }, false},
		{"not declared, one host", func(c *CephClusterSpec) { c.Topology.SingleHostDefaults = false }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, c := singleHostCeph(t)
			tc.mutate(c)
			err := ValidateCeph(docs)
			if err == nil && c.validate() != nil {
				err = c.validate()
			}
			if (err == nil) != tc.accept {
				t.Fatalf("accept=%v want %v: %v", err == nil, tc.accept, err)
			}
		})
	}
}

// Proves: CEPH-111
func TestCephSingleHostPools(t *testing.T) {
	size := func(n int) *CephReplicated { return &CephReplicated{Size: &n} }
	for _, tc := range []struct {
		name   string
		pool   CephPoolSpec
		accept bool
		reason string
	}{
		{"default replication", CephPoolSpec{Role: "rbd"}, true, ""},
		{"as many replicas as disks", CephPoolSpec{Role: "rbd", Replicated: size(2)}, true, ""},
		{"more replicas than disks", CephPoolSpec{Role: "rbd", Replicated: size(3)}, false, "exceeds OSD hosts"},
		{"erasure coding", CephPoolSpec{Role: "rbd", Erasure: &CephErasure{DataChunks: 1, CodingChunks: 1}}, false, "single-host Ceph admits"},
		{"a placement policy", CephPoolSpec{Role: "rbd", PlacementPolicyRef: "other"}, false, "single-host Ceph admits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, _ := singleHostCeph(t)
			tc.pool.ClusterRef = "ceph-stretch"
			docs = append(docs, cephObject(CephPool, "lab", &tc.pool))
			err := ValidateCeph(docs)
			if (err == nil) != tc.accept || err != nil && !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("accept=%v want %v: %v", err == nil, tc.accept, err)
			}
		})
	}
}

// Proves: CEPH-1
func TestCephClusterWithoutSingleHostStillNeedsThreeHosts(t *testing.T) {
	_, c := singleHostCeph(t)
	c.Topology.SingleHostDefaults = false
	if c.validate() == nil {
		t.Fatal("one host without the profile")
	}
}
