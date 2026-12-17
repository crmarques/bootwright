package blueprint

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Proves: TRUST-46, TRUST-S14
func TestAdmissionRefusesUnshippedEngineAndRolePackages(t *testing.T) {
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	shipped, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(t.Context(), src.Files, shipped); err != nil {
		t.Fatalf("shipped packages refused: %v", err)
	}
	changed := func(name string) []addons.Package {
		catalog := slices.Clone(shipped)
		for i, p := range catalog {
			if p.Ref.Name == name {
				catalog[i].Digest = strings.Repeat("0", 64)
			}
		}
		return catalog
	}
	gated := []string{"openshift-gitops"}
	for name := range api.PackageRoles() {
		gated = append(gated, name)
	}
	for _, name := range gated {
		var f *diagnostics.Failure
		_, err := Resolve(t.Context(), src.Files, changed(name))
		if !errors.As(err, &f) || len(f.Diagnostics) != 1 || f.Diagnostics[0].Code != "trust.package-untrusted" || f.Diagnostics[0].Field != "spec.addon" || !strings.Contains(f.Diagnostics[0].Message, name) {
			t.Fatalf("%s: changed digest admitted: %v", name, err)
		}
	}
	if _, err := Resolve(t.Context(), src.Files, changed("metallb")); err != nil {
		t.Fatalf("non-role package lost its consent path: %v", err)
	}
	binding := api.Object{Kind: api.AddonBinding, Metadata: api.Metadata{Name: "release"}, Spec: &api.AddonBindingSpec{Addon: api.AddonRef{Name: "openshift-release", Version: "0.1.0"}}}
	if err := checkTrust([]api.Object{binding}, nil); err == nil {
		t.Fatal("binding without a package manifest admitted")
	}
}
