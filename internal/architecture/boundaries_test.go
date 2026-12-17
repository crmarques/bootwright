package architecture

import (
	"go/build"
	"path/filepath"
	"strings"
	"testing"
)

// Proves: ARCHITECTURE-11
// Follow production imports through shared packages too.
// Tests may use fixtures from outside the component under test.
func TestDomainDependencies(t *testing.T) {
	const module = "github.com/crmarques/bootwright/"
	for _, root := range []string{"api/v1alpha1", "internal/plan", "internal/engine"} {
		t.Run(root, func(t *testing.T) {
			seen := map[string]bool{}
			var visit func(string, string)
			visit = func(pkg, chain string) {
				if seen[pkg] {
					return
				}
				seen[pkg] = true
				info, err := build.ImportDir(filepath.Join("../..", pkg), 0)
				if err != nil {
					t.Fatal(err)
				}
				for _, imp := range info.Imports {
					dep, local := strings.CutPrefix(imp, module)
					path := chain + " -> " + dep
					if imp == "os/exec" || imp == "net/http" {
						t.Error(path)
						continue
					}
					if !local {
						continue
					}
					if runtimePackage(dep) {
						t.Error(path)
						continue
					}
					visit(dep, path)
				}
			}
			visit(root, root)
		})
	}
}

// The catalog is safe to read. Its driver packages belong to execution.
func runtimePackage(pkg string) bool {
	if strings.HasPrefix(pkg, "addons/") {
		return true
	}
	layer, _, _ := strings.Cut(strings.TrimPrefix(pkg, "internal/"), "/")
	switch layer {
	case "cli", "controller", "runner", "renderer", "workspace", "providers", "services", "nativeexec", "nativefs":
		return true
	}
	return false
}
