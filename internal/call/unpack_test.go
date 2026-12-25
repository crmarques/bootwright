package call

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
)

func TestUnpack(t *testing.T) {
	files := fstest.MapFS{}
	for _, name := range []string{"runtime/launcher.py", "runtime/tests/test_a.py", "runtime/bootwright/testing.py", "extensions/a/lib/b.py", "extensions/a/tests/c.py", "addons/d/addon.yaml", "specs/e.md"} {
		files[name] = &fstest.MapFile{Data: []byte(name)}
	}
	base := filepath.Join(t.TempDir(), "a/runtime")
	// A command that was killed left this.
	if err := os.MkdirAll(base+"/unfinished/runtime", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base+"/unfinished/runtime/old.py", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	folders := make([]string, 20)
	var all sync.WaitGroup
	for i := range folders {
		all.Go(func() {
			var err error
			if folders[i], err = Unpack(files, base); err != nil {
				t.Error(err)
			}
			if data, _ := os.ReadFile(folders[i] + "/runtime/launcher.py"); string(data) != "runtime/launcher.py" {
				t.Errorf("%q is not complete", folders[i])
			}
		})
	}
	all.Wait()
	var names []string
	_ = filepath.WalkDir(base, func(path string, entry fs.DirEntry, _ error) error {
		if !entry.IsDir() {
			name, _ := filepath.Rel(folders[0], path)
			names = append(names, name)
		}
		return nil
	})
	if want := []string{"addons/d/addon.yaml", "extensions/a/lib/b.py", "runtime/launcher.py"}; len(names) != 3 || names[0] != want[0] || names[1] != want[1] || names[2] != want[2] {
		t.Errorf("got %v, want %v", names, want)
	}
	// What others changed in the folder never runs.
	for what, change := range map[string]func(folder string) error{
		"another content": func(folder string) error {
			return os.WriteFile(folder+"/runtime/launcher.py", []byte("foreign"), 0o644)
		},
		"one file more": func(folder string) error { return os.WriteFile(folder+"/runtime/json.py", nil, 0o644) },
		"one file less": func(folder string) error { return os.Remove(folder + "/addons/d/addon.yaml") },
		"a link": func(folder string) error {
			elsewhere := filepath.Join(filepath.Dir(base), "elsewhere")
			return errors.Join(os.Rename(folder, elsewhere), os.Symlink(elsewhere, folder))
		},
	} {
		if err := change(folders[0]); err != nil {
			t.Fatal(err)
		}
		folder, err := Unpack(files, base)
		if info, statErr := os.Lstat(folders[0]); err != nil || folder != folders[0] || statErr != nil || !info.IsDir() {
			t.Fatal(what, folder, err, statErr)
		}
		_, more := os.Lstat(folder + "/runtime/json.py")
		_, less := os.Lstat(folder + "/addons/d/addon.yaml")
		if data, _ := os.ReadFile(folder + "/runtime/launcher.py"); string(data) != "runtime/launcher.py" || more == nil || less != nil {
			t.Error(what, "stays")
		}
	}
	files["runtime/launcher.py"].Data = []byte("new")
	if folder, err := Unpack(files, base); err != nil || folder == folders[0] {
		t.Errorf("another build got the same folder: %v", err)
	}
	files["runtime/tests/test_a.py"].Data = []byte("new")
	if _, err := Unpack(files, base); err != nil {
		t.Error(err)
	}
	if builds, _ := os.ReadDir(base); len(builds) != 2 {
		t.Errorf("got %v", builds)
	}
}
