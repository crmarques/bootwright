package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

func TestCustomPackage(t *testing.T) {
	files := map[string]addons.File{}
	for _, file := range []string{"addon.yaml", "README.md", "ansible/set-profile.yaml", "ansible/observe-profile.yaml"} {
		data, err := os.ReadFile("../../addons/tuned-profile/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if file == "addon.yaml" {
			data = bytes.Replace(data, []byte("name: tuned-profile"), []byte("name: custom-profile"), 1)
		}
		files[file] = addons.File{Data: data, Mode: 0644}
	}
	pack := func() []byte {
		data, err := addons.Pack("custom-profile", files)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	data := pack()
	if !bytes.Equal(data, pack()) {
		t.Fatal("non-deterministic archive")
	}
	store := Store{Root: t.TempDir()}
	if _, err := store.AddPackage(data, "wrong", false); err == nil {
		t.Fatal("accepted a wrong hash")
	}
	p, err := store.AddPackage(data, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AddPackage(data, p.Digest, false); err != nil {
		t.Fatal(err)
	}
	// Proves: CONTROLLER-28.
	if issues := diagnostics.Of(store.CanUninstall()); len(issues) != 1 || issues[0].Remediation != "bootwright catalog addon delete --name custom-profile --version "+p.Ref.Version+" --dry-run" {
		t.Fatal(issues)
	}
	files["README.md"] = addons.File{Data: []byte("changed"), Mode: 0644}
	if _, err = store.AddPackage(pack(), "", false); err == nil {
		t.Fatal("replaced admitted package")
	}
	if err = os.WriteFile(filepath.Join(store.addonDir(), packageKey(p), "package.tar.gz"), pack(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Packages(); err == nil {
		t.Fatal("ignored catalog drift")
	}
	files["ansible/observe-profile.yaml"] = addons.File{Data: []byte("- delegate_to: elsewhere\n"), Mode: 0644}
	if _, err = addons.Read(pack()); err == nil {
		t.Fatal("accepted delegated action")
	}
	delete(files, "ansible/observe-profile.yaml")
	if _, err = addons.Read(pack()); err == nil {
		t.Fatal("accepted missing observer")
	}
}

// Proves: PACKAGES-2.
func TestAddPackageRefusesBytecodeCache(t *testing.T) {
	for _, cache := range []string{"ansible/__pycache__/helper.cpython-312.pyc", "ansible/__pycache__/notes.txt", "ansible/helper.pyc"} {
		files := map[string]addons.File{}
		for _, file := range []string{"addon.yaml", "README.md", "ansible/set-profile.yaml", "ansible/observe-profile.yaml"} {
			data, err := os.ReadFile("../../addons/tuned-profile/" + file)
			if err != nil {
				t.Fatal(err)
			}
			if file == "addon.yaml" {
				data = bytes.Replace(data, []byte("name: tuned-profile"), []byte("name: custom-profile"), 1)
			}
			files[file] = addons.File{Data: data, Mode: 0644}
		}
		files[cache] = addons.File{Data: []byte("bytecode"), Mode: 0644}
		data, err := addons.Pack("custom-profile", files)
		if err != nil {
			t.Fatal(err)
		}
		store := Store{Root: t.TempDir()}
		for _, dry := range []bool{true, false} {
			if _, err = store.AddPackage(data, "", dry); err == nil || !strings.Contains(err.Error(), "packages.invalid: "+cache) {
				t.Fatal(cache, dry, err)
			}
		}
		if entries, _ := os.ReadDir(store.addonDir()); len(entries) != 0 {
			t.Fatal("stored a refused package", entries)
		}
	}
}

// Proves: CONTROLLER-27, CONTROLLER-28, CONTROLLER-29.
func TestUninstallUnverifiedState(t *testing.T) {
	for path, area := range map[string]string{
		"contexts/.private":          "contexts",
		"policies/.private":          "session policies",
		"sync/.private":              "sync registrations",
		"claims.json":                "hardware claims",
		"catalog/artifacts/.private": "catalog artifacts",
	} {
		s := Store{Root: t.TempDir()}
		file := filepath.Join(s.Root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
		issues := diagnostics.Of(s.CanUninstall())
		if len(issues) != 1 || !strings.Contains(issues[0].Message, area) || strings.Contains(issues[0].Message, "private") {
			t.Fatal(path, issues)
		}
	}
}
