package addons

import (
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: TRUST-46
func TestTrustedGrantsOnlyShippedDigests(t *testing.T) {
	catalog, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}
	roles, engines := map[api.PackageRole]bool{}, 0
	for _, p := range catalog {
		role := api.RoleOf(p.Ref.Name)
		engine := p.Descriptor.Spec.(*api.AddonSpec).Provides("gitOpsEngine")
		for _, grant := range []string{string(role), "gitOpsEngine"} {
			want := grant == string(role) && role != "" || grant == "gitOpsEngine" && engine
			if p.Trusted(grant) != want {
				t.Fatalf("%s: Trusted(%q) = %v", p.Ref.Name, grant, !want)
			}
			fork := p
			fork.Digest = strings.Repeat("0", 64)
			if fork.Trusted(grant) {
				t.Fatalf("%s: changed digest trusted for %q", p.Ref.Name, grant)
			}
		}
		if role != "" {
			roles[role] = true
		}
		if engine {
			engines++
		}
	}
	if len(roles) != len(api.PackageRoles()) || engines == 0 {
		t.Fatalf("catalog lacks a shipped role or engine: %v %d", roles, engines)
	}
	if grants(catalog, errors.New("unreadable"))["gitOpsEngine"][catalog[0].Digest] || (Package{}).Trusted("gitOpsEngine") {
		t.Fatal("trust granted without a readable catalog or a digest")
	}
}
