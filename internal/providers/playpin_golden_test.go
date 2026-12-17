package providers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/runner"
)

// TestPlayPinGolden pins the bytes of the play pin per package role. The
// golden is rewritten with: ./scripts/go test ./internal/providers -run TestPlayPinGolden -update
// Proves: VERSIONS-19
func TestPlayPinGolden(t *testing.T) {
	job := func(name string) runner.PackageJob {
		return runner.PackageJob{
			Package: addons.Package{Ref: api.AddonRef{Name: name}},
			Target:  map[string]any{"kind": "CephCluster", "name": "synthetic"},
			Values:  map[string]any{"from": "19.2.1", "to": "19.2.3"},
		}
	}
	vendor := job("fdf-external-ceph")
	vendor.VendorScript = []byte("synthetic vendor script\n")
	cases := []struct {
		name string
		job  runner.PackageJob
	}{
		{"ceph-upgrade", job("ceph-upgrade")},
		{"ceph-upgrade-vendor-script", func() runner.PackageJob { j := job("ceph-upgrade"); j.VendorScript = []byte("x"); return j }()},
		{"fdf-external-ceph-vendor-script", vendor},
		{"openshift-release", job("openshift-release")},
		{"other-package", job("metallb")},
	}
	var b strings.Builder
	for _, c := range cases {
		fmt.Fprintf(&b, "%s: %q\n", c.name, playPin(c.job))
	}
	path := filepath.Join("testdata", "playpin.golden")
	if *update {
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != b.String() {
		t.Fatalf("play pin changed:\n%s\nwant:\n%s", b.String(), want)
	}
}
