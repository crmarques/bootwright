package v1alpha1

import (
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
