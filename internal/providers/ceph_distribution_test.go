package providers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func jsonText(t *testing.T, v any) string {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(data) + "\n"
}

// Rewrite: ./scripts/go test ./internal/providers -run CephDistributionGolden -update
//
// Proves: CEPH-43
func TestCephDistributionGolden(t *testing.T) {
	var text strings.Builder
	section := func(name string, v any) {
		text.WriteString("## " + name + "\n" + jsonText(t, v))
	}
	build := func(edit func(*api.CephClusterSpec)) (cephLayout, error) {
		rt := platformRuntime(t)
		d := storage{runtime: rt, cluster: "ceph-stretch"}
		edit(rt.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec))
		return d.layout("op-" + strings.Repeat("a", 32))
	}

	layout, err := build(func(*api.CephClusterSpec) {})
	if err != nil {
		t.Fatal(err)
	}
	section("core-default-repository", layout.core)
	section("sources", layout.sources)
	signer := []object{{"name": "unit", "keyData": "-----BEGIN PGP PUBLIC KEY BLOCK-----\nfixture"}}
	section("packages", cephPackages(layout.sources, object{"ceph": signer, "platform": signer}))

	layout, err = build(func(s *api.CephClusterSpec) {
		s.Sources.PackageRepository = &api.PackageRepository{URL: "https://repo.example.test/packages"}
	})
	if err != nil {
		t.Fatal(err)
	}
	section("repository", layout.core["packageRepository"])

	for _, variant := range []struct {
		name string
		edit func(*api.CephClusterSpec)
	}{
		{"licence-absent", func(s *api.CephClusterSpec) { s.Vendor.License = nil }},
		{"licence-declined", func(s *api.CephClusterSpec) { s.Vendor.License.Accept = new(bool) }},
		{"call-home-default", func(s *api.CephClusterSpec) { s.Vendor.CallHome = "" }},
	} {
		name := variant.name
		layout, err = build(variant.edit)
		verdict := object{"error": nil, "core": layout.core != nil, "callHome": nil}
		if err != nil {
			verdict["error"] = err.Error()
		}
		if layout.core != nil {
			verdict["callHome"] = layout.core["callHome"]
		}
		section(name, verdict)
	}

	rt := platformRuntime(t)
	for _, callHome := range []string{"enabled", "disabled"} {
		core := object{"callHome": callHome, "packageRepository": "https://repo.example.test/packages"}
		packs := object{}
		if err := rt.cephRoutes(core, packs, "platform", map[string][]byte{}); err != nil {
			t.Fatal(err)
		}
		section("routes-"+callHome, object{"core": core, "packages": packs})
	}

	path := filepath.Join("testdata", "ceph-distribution.golden")
	if *update {
		if err := os.WriteFile(path, []byte(text.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != text.String() {
		t.Errorf("Ceph distribution facts changed; rerun with -update only if intended\n--- golden\n%s\n--- got\n%s", want, text.String())
	}
}

// Proves: CEPH-91, CEPH-92
func TestCephCoreRequestCarriesFIPS(t *testing.T) {
	for _, fips := range []bool{true, false} {
		rt := platformRuntime(t)
		d := storage{runtime: rt, cluster: "ceph-stretch"}
		spec := rt.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
		spec.Security.FIPS = &fips
		layout, err := d.layout("op-" + strings.Repeat("a", 32))
		if err != nil {
			t.Fatal(err)
		}
		if got := layout.core["security"]; jsonText(t, got) != jsonText(t, object{"fips": fips, "cephxKeyType": ""}) {
			t.Fatalf("fips %v: core request security %v", fips, got)
		}
		if layout.core["clusterKeyRef"] != spec.Access.SSH.KeyPairRef || layout.core["clusterSSHTransport"] != "verifiedTunnel" {
			t.Fatalf("core request lost the tunnel key or transport: %v", layout.core)
		}
	}
}

func TestSatelliteContentURL(t *testing.T) {
	if got := satelliteContentURL(&api.Satellite{Hostname: "sat.example.test"}); got != "https://sat.example.test/pulp/content" {
		t.Fatal(got)
	}
	if got := satelliteContentURL(&api.Satellite{Hostname: "sat.example.test", ContentBaseURL: "https://cdn.example.test/c"}); got != "https://cdn.example.test/c" {
		t.Fatal(got)
	}
}
