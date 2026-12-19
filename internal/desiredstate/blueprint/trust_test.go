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
	admitted, err := Resolve(t.Context(), src.Files, shipped)
	if err != nil {
		t.Fatalf("shipped packages refused: %v", err)
	}
	bound := map[string]api.AddonRef{}
	for _, o := range admitted.Objects {
		if s, ok := o.Spec.(*api.AddonBindingSpec); ok {
			bound[s.Addon.Name] = s.Addon
		}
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
		catalog := map[api.AddonRef]addons.Package{}
		for _, p := range changed(name) {
			catalog[p.Ref] = p
		}
		var ref api.AddonRef
		for r := range catalog {
			if r.Name == name {
				ref = r
			}
		}
		binding := api.Object{Kind: api.AddonBinding, Metadata: api.Metadata{Name: "role"}, Spec: &api.AddonBindingSpec{Addon: ref}}
		if ref.Name == "" || addons.CheckTrust([]api.Object{binding}, catalog) == nil {
			t.Fatalf("%s: a changed role package admitted", name)
		}
		if _, ok := bound[name]; ok {
			gated = append(gated, name)
		}
	}
	if len(gated) < 4 {
		t.Fatal("the example platform must bind the release, upgrade and export roles", gated)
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
	if err := addons.CheckTrust([]api.Object{binding}, nil); err == nil {
		t.Fatal("binding without a package manifest admitted")
	}
}
