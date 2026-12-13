package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/crmarques/bootwright/addons"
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
