package v1alpha1

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

const cephExampleFile = "../../examples/cloud-platform/input-files/clusters/ceph-stretch/cluster.yaml"

func decodeCephExample(t *testing.T, edit func(string) string) (*CephClusterSpec, error) {
	t.Helper()
	b, err := os.ReadFile(cephExampleFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	edited := edit(text)
	if edited == text {
		t.Fatal("the edit changed nothing")
	}
	objects, err := Decode([]byte(edited))
	if err != nil {
		return nil, err
	}
	return objects[0].Spec.(*CephClusterSpec), nil
}

// Proves: CEPH-81
func TestCephXKeyType(t *testing.T) {
	spec, err := decodeCephExample(t, func(s string) string {
		return strings.Replace(s, "  security:\n    fips: true\n", "  security:\n    fips: true\n\n    cephx:\n      keyType: aes256k\n", 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	if x := spec.Security.CephX; x == nil || x.KeyType != "aes256k" {
		t.Fatal("lost the declared key type")
	}
	for _, block := range []string{"      keyType: aes\n", "      keyType: \"\"\n", "      other: x\n"} {
		if _, err := decodeCephExample(t, func(s string) string {
			return strings.Replace(s, "  security:\n    fips: true\n", "  security:\n    fips: true\n\n    cephx:\n"+block, 1)
		}); err == nil {
			t.Errorf("accepted a CephX block %q", block)
		}
	}
}

// Proves: CEPH-83
func TestCephAuxiliaryImages(t *testing.T) {
	registry := func(docs []Object) *RegistrySpec {
		r, _ := lookup[RegistrySpec](objectIndex(docs), Registry, "ceph-vendor")
		return r
	}
	mirrored := func(docs []Object, c *CephClusterSpec) {
		c.Sources.Images.Mirrors = []RegistryLocation{{RegistryRef: "ceph-vendor", RepositoryPrefix: "mirror"}}
	}
	for _, tc := range []struct {
		name   string
		mutate func([]Object, *CephClusterSpec)
		accept bool
	}{
		{"every needed image declared", func([]Object, *CephClusterSpec) {}, true},
		{"declared image that nothing needs", func(_ []Object, c *CephClusterSpec) { c.AuxiliaryImages["loki"] = "loki:v1" }, false},
		{"direct vendor pull keeps the default", func(_ []Object, c *CephClusterSpec) { delete(c.AuxiliaryImages, "grafana") }, true},
		{"mirror needs every image", func(d []Object, c *CephClusterSpec) { mirrored(d, c); delete(c.AuxiliaryImages, "grafana") }, false},
		{"mirror with every image", mirrored, true},
		{"never contact the source", func(_ []Object, c *CephClusterSpec) {
			c.Sources.Images.SourcePolicy = "NeverContactSource"
			c.Sources.Images.Mirrors = []RegistryLocation{{RegistryRef: "ceph-vendor", RepositoryPrefix: "mirror"}}
			delete(c.AuxiliaryImages, "prometheus")
		}, false},
		{"another canonical registry host", func(d []Object, c *CephClusterSpec) {
			registry(d).External.URL = "https://registry.example.test"
			delete(c.AuxiliaryImages, "haproxy")
		}, false},
		{"managed canonical registry", func(d []Object, c *CephClusterSpec) {
			r := registry(d)
			r.External, r.Managed = nil, &ManagedRegistry{}
			delete(c.AuxiliaryImages, "nginx")
		}, false},
		{"sign-on image on another host", func(d []Object, c *CephClusterSpec) {
			registry(d).External.URL = "https://registry.example.test"
			delete(c.AuxiliaryImages, "oauth2_proxy")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, c := cephExample(t)
			tc.mutate(docs, c)
			err := ValidateCeph(docs)
			if (err == nil) != tc.accept {
				t.Fatalf("accept=%v want %v: %v", err == nil, tc.accept, err)
			}
		})
	}
	t.Run("an unknown image name", func(t *testing.T) {
		if _, err := decodeCephExample(t, func(s string) string {
			return strings.Replace(s, "    alertmanager:", "    bogus: bogus:v1\n    alertmanager:", 1)
		}); err == nil {
			t.Fatal("accepted an unknown auxiliary image name")
		}
	})
	t.Run("an SMB resource needs the samba images even from the vendor", func(t *testing.T) {
		docs, c := cephExample(t)
		docs = append(docs, cephObject(CephSMBResource, "share", &CephSMBResourceSpec{ClusterRef: "ceph-stretch", Native: map[string]any{"resource_type": "ceph.smb.cluster", "cluster_id": "data"}}))
		services, err := c.serviceIndex()
		if err != nil {
			t.Fatal(err)
		}
		g := &cephValidation{index: objectIndex(docs)}
		inventory := &cephInventory{spec: c, services: services}
		if err := g.auxiliaryImages("ceph-stretch", inventory); err == nil {
			t.Fatal("accepted an SMB resource without the samba images")
		}
		c.AuxiliaryImages["samba"], c.AuxiliaryImages["samba_metrics"] = "samba:v1", "samba-metrics:v1"
		if err := g.auxiliaryImages("ceph-stretch", inventory); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a keepalive-only ingress runs no haproxy", func(t *testing.T) {
		keepalived := cephService{kind: "ingress", config: map[string]any{"keepalive_only": true}}
		if got := auxiliaryOf(keepalived); !slices.Equal(got, []string{"keepalived"}) {
			t.Fatalf("got %v", got)
		}
		if got := auxiliaryOf(cephService{kind: "ingress"}); !slices.Equal(got, []string{"haproxy", "keepalived"}) {
			t.Fatalf("got %v", got)
		}
	})
}

// Proves: CEPH-84
func TestCephHostName(t *testing.T) {
	arbiter := func(c *CephClusterSpec) *CephHost { return &c.Topology.Hosts[len(c.Topology.Hosts)-1] }
	mon := func(c *CephClusterSpec, tiebreaker string) {
		for _, s := range c.Orchestration.Services {
			if s["service_type"] == "mon" {
				s["placement"] = map[string]any{"hosts": []any{"ceph-dc1-01", "ceph-dc1-02", "ceph-dc2-01.machines.example.test", "ceph-dc2-02", tiebreaker}}
			}
		}
	}
	for _, tc := range []struct {
		name   string
		mutate func(*CephClusterSpec)
		accept bool
	}{
		{"a provided host with its own name", func(c *CephClusterSpec) { arbiter(c).Hostname = "arbiter.dc3.example.test" }, true},
		{"placed by that name", func(c *CephClusterSpec) {
			arbiter(c).Hostname = "arbiter.dc3.example.test"
			mon(c, "arbiter.dc3.example.test")
		}, true},
		{"placed by its Machine name", func(c *CephClusterSpec) {
			arbiter(c).Hostname = "arbiter.dc3.example.test"
			mon(c, "ceph-dc3-arbiter")
		}, true},
		{"placed by its former derived name", func(c *CephClusterSpec) {
			arbiter(c).Hostname = "arbiter.dc3.example.test"
			mon(c, "ceph-dc3-arbiter.machines.example.test")
		}, false},
		{"a short name", func(c *CephClusterSpec) { arbiter(c).Hostname = "arbiter" }, false},
		{"an invalid name", func(c *CephClusterSpec) { arbiter(c).Hostname = "Arbiter_1.example.test" }, false},
		{"an installed host", func(c *CephClusterSpec) { c.Topology.Hosts[0].Hostname = "other.example.test" }, false},
		{"two hosts with one name", func(c *CephClusterSpec) {
			arbiter(c).Hostname = "ceph-dc1-01.machines.example.test"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, c := cephExample(t)
			tc.mutate(c)
			if err := ValidateCeph(docs); (err == nil) != tc.accept {
				t.Fatalf("accept=%v want %v: %v", err == nil, tc.accept, err)
			}
		})
	}
	if got := (CephHost{MachineRef: "a"}).Name("example.test"); got != "a.example.test" {
		t.Fatal(got)
	}
}

// Proves: CEPH-85
func TestCephConfig(t *testing.T) {
	withConfig := func(block string) func(string) string {
		return func(s string) string {
			return strings.Replace(s, "  topology:\n", "  config:\n"+block+"\n  topology:\n", 1)
		}
	}
	const pools = "    global:\n      osd_pool_default_size: \"2\"\n      osd_pool_default_min_size: \"2\"\n"
	const memory = "    osd:\n      osd_memory_target_autotune: \"false\"\n      osd_memory_target: \"4294967296\"\n"
	spec, err := decodeCephExample(t, withConfig(pools+memory))
	if err != nil {
		t.Fatal(err)
	}
	if c := spec.Config; c == nil || c.Global == nil || c.Global.Size != "2" || c.OSD == nil || c.OSD.Target != "4294967296" {
		t.Fatalf("lost the declared config: %+v", spec.Config)
	}
	if _, err := decodeCephExample(t, withConfig(memory)); err != nil {
		t.Fatalf("refused the memory pair alone: %v", err)
	}
	for name, block := range map[string]string{
		"another section":      "    mon:\n      mon_max_pg_per_osd: \"250\"\n",
		"another option":       "    global:\n      osd_pool_default_size: \"2\"\n      osd_pool_default_min_size: \"2\"\n      osd_pool_default_pg_num: \"8\"\n",
		"half of the pair":     "    global:\n      osd_pool_default_size: \"2\"\n",
		"three replicas":       "    global:\n      osd_pool_default_size: \"3\"\n      osd_pool_default_min_size: \"2\"\n",
		"an unquoted size":     "    global:\n      osd_pool_default_size: 2\n      osd_pool_default_min_size: \"2\"\n",
		"autotuning left on":   "    osd:\n      osd_memory_target_autotune: \"true\"\n      osd_memory_target: \"4294967296\"\n",
		"below the floor":      "    osd:\n      osd_memory_target_autotune: \"false\"\n      osd_memory_target: \"2147483647\"\n",
		"a suffix":             "    osd:\n      osd_memory_target_autotune: \"false\"\n      osd_memory_target: 4G\n",
		"a leading zero":       "    osd:\n      osd_memory_target_autotune: \"false\"\n      osd_memory_target: \"04294967296\"\n",
		"beyond 64 bits":       "    osd:\n      osd_memory_target_autotune: \"false\"\n      osd_memory_target: \"18446744073709551616\"\n",
		"memory without pairs": "    osd:\n      osd_memory_target: \"4294967296\"\n",
	} {
		if _, err := decodeCephExample(t, withConfig(block)); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

// Proves: CEPH-87, CEPH-88, CEPH-89, CEPH-90
func TestCephStretchAdmission(t *testing.T) {
	service := func(c *CephClusterSpec, key string) map[string]any {
		for _, s := range c.Orchestration.Services {
			id, _ := s["service_id"].(string)
			if kind := s["service_type"].(string); kind == key || kind+"."+id == key {
				return s
			}
		}
		t.Fatal("missing service", key)
		return nil
	}
	hosts := func(names ...any) map[string]any { return map[string]any{"hosts": names} }
	for _, tc := range []struct {
		name   string
		mutate func(*CephClusterSpec)
		accept bool
	}{
		{"the example", func(*CephClusterSpec) {}, true},
		{"nfs service", func(c *CephClusterSpec) {
			c.Orchestration.Services = append(c.Orchestration.Services, map[string]any{"service_type": "nfs", "service_id": "data", "placement": map[string]any{"label": "mgr"}})
		}, false},
		{"nvmeof service", func(c *CephClusterSpec) {
			c.Orchestration.Services = append(c.Orchestration.Services, map[string]any{"service_type": "nvmeof", "service_id": "data", "placement": map[string]any{"label": "mgr"}, "spec": map[string]any{"pool": "rbd"}})
		}, false},
		{"mgr at one site", func(c *CephClusterSpec) {
			service(c, "mgr")["placement"] = hosts("ceph-dc1-01", "ceph-dc1-02")
		}, false},
		{"mds at one site", func(c *CephClusterSpec) {
			service(c, "mds.cephfs")["placement"] = hosts("ceph-dc2-01", "ceph-dc2-02", "ceph-dc2-03")
		}, false},
		{"mgr with a count that one site can hold", func(c *CephClusterSpec) {
			service(c, "mgr")["placement"] = map[string]any{"label": "mgr", "count": 2}
		}, false},
		{"mgr with a count above each site", func(c *CephClusterSpec) {
			service(c, "mgr")["placement"] = map[string]any{"label": "mgr", "count": 3}
		}, true},
		{"mgr on one host per site with a count of two", func(c *CephClusterSpec) {
			service(c, "mgr")["placement"] = map[string]any{"hosts": []any{"ceph-dc1-01", "ceph-dc2-01"}, "count": 2}
		}, true},
		{"rgw at one site", func(c *CephClusterSpec) {
			service(c, "rgw.default")["placement"] = hosts("ceph-dc1-01", "ceph-dc1-02")
		}, false},
		{"one ingress at one site", func(c *CephClusterSpec) {
			service(c, "ingress.rgw.default")["placement"] = hosts("ceph-dc1-01", "ceph-dc1-02")
		}, false},
		{"one ingress with a count that is not its host count", func(c *CephClusterSpec) {
			service(c, "ingress.rgw.default")["placement"] = map[string]any{"label": "osd", "count": 2}
		}, false},
		{"two ingress services", func(c *CephClusterSpec) {
			second := maps.Clone(service(c, "ingress.rgw.default"))
			second["service_id"] = "rgw.other"
			second["spec"] = maps.Clone(second["spec"].(map[string]any))
			c.Orchestration.Services = append(c.Orchestration.Services, second)
		}, false},
		{"unequal OSD capacity", func(c *CephClusterSpec) {
			service(c, "osd.data-ceph-dc2-03")["spec"] = map[string]any{"data_devices": map[string]any{"paths": []any{"/dev/disk/by-id/wwn-0x5000c500000000db"}}, "encrypted": true, "tpm2": true}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, c := cephExample(t)
			tc.mutate(c)
			err := ValidateCeph(docs)
			if (err == nil) != tc.accept {
				t.Fatalf("accept=%v want %v: %v", err == nil, tc.accept, err)
			}
		})
	}
}
