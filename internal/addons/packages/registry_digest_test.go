package packages

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/addons"
)

// registryDigestText renders every built-in package's declared fields and
// the bytes of every render golden in testdata, sorted by name. A package's
// funcs enter only through the goldens their renders produce.
func registryDigestText(t *testing.T, registry addons.Registry, goldens map[string][]byte) string {
	t.Helper()
	var text strings.Builder
	packages := registry.Packages()
	slices.SortFunc(packages, func(x, y addons.Package) int { return strings.Compare(x.Name, y.Name) })
	for _, pkg := range packages {
		value := reflect.ValueOf(pkg)
		text.WriteString("package " + pkg.Name + "\n")
		for index := range value.NumField() {
			field := value.Type().Field(index)
			if field.Type.Kind() == reflect.Func {
				continue
			}
			data, err := json.Marshal(value.Field(index).Interface())
			if err != nil {
				t.Fatalf("package %s field %s: %v", pkg.Name, field.Name, err)
			}
			text.WriteString("  " + field.Name + " " + string(data) + "\n")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(goldens)) {
		sum := sha256.Sum256(goldens[name])
		text.WriteString("golden " + name + " " + hex.EncodeToString(sum[:]) + "\n")
	}
	return text.String()
}

func renderGoldens(t *testing.T) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", "*.golden"))
	if err != nil {
		t.Fatal(err)
	}
	goldens := map[string][]byte{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		goldens[filepath.Base(path)] = data
	}
	return goldens
}

func registryDigestOf(t *testing.T, registry addons.Registry, goldens map[string][]byte) string {
	t.Helper()
	sum := sha256.Sum256([]byte(registryDigestText(t, registry, goldens)))
	return hex.EncodeToString(sum[:])
}

// The embedded registry digest is the digest of every built-in package and
// its render goldens; -update rewrites it after the goldens.
func TestTheRegistryDigestMatchesEveryPackageAndItsRenders(t *testing.T) {
	digest := registryDigestOf(t, Builtin(), renderGoldens(t))
	if *update {
		if err := os.WriteFile("registry.digest", []byte(digest+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if RegistryDigest() != digest {
		t.Errorf("registry.digest is %s, but the built-in packages and their render goldens digest to %s; rerun with -update", RegistryDigest(), digest)
	}
}

// The registry digest covers a package's renders only through its goldens,
// so every built-in package has at least one.
func TestEveryBuiltinPackageHasARenderGolden(t *testing.T) {
	t.Parallel()
	goldens := renderGoldens(t)
	for _, pkg := range Builtin().Packages() {
		if _, plain := goldens[pkg.Name+".golden"]; !plain && !slices.ContainsFunc(slices.Collect(maps.Keys(goldens)), func(name string) bool { return strings.HasPrefix(name, pkg.Name+"-") }) {
			t.Errorf("built-in package %s has no render golden, so the registry digest covers none of its renders", pkg.Name)
		}
	}
}

// A changed declared field or golden byte moves the registry digest.
func TestAPlantedPackageChangeMovesTheAddonDigest(t *testing.T) {
	t.Parallel()
	goldens := renderGoldens(t)
	baseline := registryDigestOf(t, Builtin(), goldens)
	changed := Builtin().Packages()
	index := slices.IndexFunc(changed, func(pkg addons.Package) bool { return pkg.Name == "gitops" })
	changed[index].PlacementNamespaces = append(slices.Clone(changed[index].PlacementNamespaces), "planted")
	registry, err := addons.NewRegistry(changed)
	if err != nil {
		t.Fatal(err)
	}
	if registryDigestOf(t, registry, goldens) == baseline {
		t.Error("a planted placement namespace kept the registry digest")
	}
	planted := maps.Clone(goldens)
	planted["gitops.golden"] = append(slices.Clone(planted["gitops.golden"]), ' ')
	if registryDigestOf(t, Builtin(), planted) == baseline {
		t.Error("a planted render golden byte kept the registry digest")
	}
}
