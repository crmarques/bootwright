package runbook

import (
	_ "embed"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/crmarques/bootwright/internal/fail"
)

// Book holds the files of a runbook, by their path below its folder.
type Book map[string][]byte

//go:embed functions.sh
var functions []byte

// Write makes the folder. It refuses one that holds something (RUNBOOK-24). The start page comes last: a folder without it
// is not whole.
func (b Book) Write(folder string) error {
	refuse := func(format string, args ...any) error {
		e := fail.New("runbook.folder", format, args...)
		e.Next = "Name an empty folder, or one that does not exist yet."
		return e
	}
	if there, err := os.ReadDir(folder); len(there) > 0 {
		return refuse("The folder %s is not empty.", folder)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return refuse("%v.", err)
	}
	const start = "README.md"
	names := slices.DeleteFunc(slices.Sorted(maps.Keys(b)), func(name string) bool { return name == start })
	for _, name := range append(names, start) {
		to := filepath.Join(folder, name)
		err := os.MkdirAll(filepath.Dir(to), 0o755)
		if err == nil {
			err = os.WriteFile(to, b[name], 0o644)
		}
		if err != nil {
			return refuse("%v.", err)
		}
	}
	return nil
}
