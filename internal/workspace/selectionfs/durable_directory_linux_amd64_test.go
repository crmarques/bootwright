//go:build linux && amd64

package selectionfs

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// A selection write proceeds into ~/.bootwright only after syncing the home
// that names it, whether it created the directory or found one a killed
// creator may have left unsynced.
func TestASelectionWriteSyncsTheHomeOnEveryPathToItsDirectory(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"created", "found"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			store, home := fixture(t)
			if path == "found" {
				if err := os.Mkdir(filepath.Join(home, ".bootwright"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			var homeStat syscall.Stat_t
			if err := syscall.Stat(home, &homeStat); err != nil {
				t.Fatal(err)
			}
			synced := 0
			store.syncHome = func(fd int) error {
				var stat syscall.Stat_t
				if err := syscall.Fstat(fd, &stat); err != nil {
					return err
				}
				if stat.Dev == homeStat.Dev && stat.Ino == homeStat.Ino {
					synced++
				}
				return syscall.Fsync(fd)
			}
			if err := store.Write(context.Background(), contexts.Selection{Version: contexts.SelectionVersion, Name: "test"}); err != nil {
				t.Fatal(err)
			}
			if synced == 0 {
				t.Fatalf("the %s selection directory was used without a home sync", path)
			}
		})
	}
}

func TestASelectionReadNeverSyncsTheHome(t *testing.T) {
	t.Parallel()
	store, home := fixture(t)
	if err := os.Mkdir(filepath.Join(home, ".bootwright"), 0700); err != nil {
		t.Fatal(err)
	}
	store.syncHome = func(int) error {
		t.Error("a selection read synced the home")
		return nil
	}
	if _, err := store.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
}
