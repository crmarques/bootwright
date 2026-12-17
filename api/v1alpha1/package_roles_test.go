package v1alpha1

import (
	"os"
	"path/filepath"
	"testing"
)

// Proves: PACKAGES-1
func TestPackageRolesNameShippedPackages(t *testing.T) {
	roles := PackageRoles()
	if len(roles) != 3 {
		t.Fatalf("expected three roles, got %v", roles)
	}
	for name, role := range roles {
		info, err := os.Stat(filepath.Join("..", "..", "addons", name, "addon.yaml"))
		if err != nil || info.IsDir() {
			t.Errorf("role %s names %q, which is not a shipped add-on: %v", role, name, err)
		}
		if RoleOf(name) != role {
			t.Errorf("RoleOf(%q) = %q, want %q", name, RoleOf(name), role)
		}
	}
	for _, name := range []string{"", "openshift-gitops", "gitlab", "metallb"} {
		if RoleOf(name) != "" {
			t.Errorf("RoleOf(%q) = %q, want no role", name, RoleOf(name))
		}
	}
}
