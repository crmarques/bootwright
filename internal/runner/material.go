package runner

import (
	"errors"
	"os"
	"path/filepath"
)

// Lend gives the embedded playbook private filenames on a memory-backed filesystem.
func Lend(values map[string][]byte) (map[string]string, func(), error) {
	result := map[string]string{}
	if len(values) == 0 {
		return result, func() {}, nil
	}
	dir, err := os.MkdirTemp("/dev/shm", "bootwright-")
	if err != nil {
		return nil, nil, err
	}
	unregister := register(values)
	cleanup := func() {
		_ = os.RemoveAll(dir)
		unregister()
	}
	for name, data := range values {
		if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
			cleanup()
			return nil, nil, errors.New("invalid material name")
		}
		path := filepath.Join(dir, name)
		if err = os.WriteFile(path, data, 0600); err != nil {
			cleanup()
			return nil, nil, err
		}
		result[name] = path
	}
	return result, cleanup, nil
}
