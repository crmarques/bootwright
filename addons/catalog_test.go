package addons

import (
	"io/fs"
	"testing"
	"testing/fstest"
)

// Proves: PACKAGES-38.
func TestShippedDigestIgnoresBytecodeCaches(t *testing.T) {
	tree := fstest.MapFS{}
	err := fs.WalkDir(assets, "tuned-profile", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := assets.ReadFile(name)
		tree[name] = &fstest.MapFile{Data: data, Mode: 0644}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	clean, err := catalog(tree)
	if err != nil || len(clean) != 1 {
		t.Fatal(clean, err)
	}
	tree["tuned-profile/ansible/__pycache__/helper.cpython-312.pyc"] = &fstest.MapFile{Data: []byte("bytecode"), Mode: 0644}
	tree["tuned-profile/ansible/stray.pyc"] = &fstest.MapFile{Data: []byte("bytecode"), Mode: 0644}
	dirty, err := catalog(tree)
	if err != nil || len(dirty) != 1 {
		t.Fatal(dirty, err)
	}
	if dirty[0].Digest != clean[0].Digest {
		t.Fatal("a bytecode cache moved the shipped package digest")
	}
	if name, ok := dirty[0].Bytecode(); ok {
		t.Fatal("shipped package holds", name)
	}
}
