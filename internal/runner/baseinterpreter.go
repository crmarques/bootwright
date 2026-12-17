package runner

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/crmarques/bootwright/internal/nativefs"
)

var versionedPython = regexp.MustCompile(`^python(3\.[0-9]+)$`)

func unsafeInterpreter(reason string) error {
	return errors.New("controller.interpreter-unsafe: " + reason)
}

// CheckBase applies CONTROLLER-42 to an interpreter path, which may be the
// prepared runtime's link to the host interpreter.
func CheckBase(interpreter string) error {
	_, err := baseInterpreter(nativefs.Ownership{Owners: nativefs.RootOwner}, interpreter)
	return err
}

// baseInterpreter walks the resolved executable, its standard library and
// lib-dynload before any of them runs, and returns those two directories.
func baseInterpreter(guard nativefs.Ownership, interpreter string) ([]string, error) {
	if _, err := guard.Walk(filepath.Dir(interpreter)); err != nil {
		return nil, unsafeInterpreter(err.Error())
	}
	resolved, err := filepath.EvalSymlinks(interpreter)
	if err != nil {
		return nil, unsafeInterpreter(interpreter + " cannot be resolved")
	}
	name := versionedPython.FindStringSubmatch(filepath.Base(resolved))
	if name == nil {
		return nil, unsafeInterpreter(resolved + " is not a versioned CPython executable")
	}
	info, err := guard.Walk(resolved)
	if err != nil {
		return nil, unsafeInterpreter(err.Error())
	}
	if !info.Mode().IsRegular() {
		return nil, unsafeInterpreter(resolved + " is not a regular file")
	}
	lib := filepath.Join(filepath.Dir(filepath.Dir(resolved)), "lib64")
	stdlib := filepath.Join(lib, "python"+name[1])
	dirs := []string{stdlib, filepath.Join(stdlib, "lib-dynload")}
	for _, dir := range dirs {
		info, err := guard.Walk(dir)
		if err != nil {
			return nil, unsafeInterpreter(err.Error())
		}
		if !info.IsDir() {
			return nil, unsafeInterpreter(dir + " is not a directory")
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, unsafeInterpreter(dir + " cannot be listed")
		}
		for _, entry := range entries {
			if startupHook(entry.Name()) {
				return nil, unsafeInterpreter(filepath.Join(dir, entry.Name()) + " is a startup hook outside the pinned runtime")
			}
		}
	}
	archive := filepath.Join(lib, "python"+strings.ReplaceAll(name[1], ".", "")+".zip")
	if _, err := os.Lstat(archive); !errors.Is(err, os.ErrNotExist) {
		if _, err := guard.Walk(archive); err != nil {
			return nil, unsafeInterpreter(err.Error())
		}
	}
	return dirs, nil
}

// Python imports either module from any directory on its path, as a source,
// a sourceless bytecode file, an extension or a package.
func startupHook(name string) bool {
	module, _, _ := strings.Cut(name, ".")
	return module == "sitecustomize" || module == "usercustomize" || strings.HasSuffix(name, ".pth")
}
