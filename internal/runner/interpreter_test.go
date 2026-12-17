package runner

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/runtimelock"
)

type fakeLock []string

func (l fakeLock) PythonABIs() []string { return slices.Clone(l) }

func (l fakeLock) Files(abi string) ([]runtimelock.File, bool) {
	return nil, slices.Contains(l, abi)
}

// Proves: CONTROLLER-33.
func TestStageInterpreterByLockedABI(t *testing.T) {
	missing := &os.PathError{Op: "fork/exec", Path: "absent", Err: os.ErrNotExist}
	tests := map[string]struct {
		lock  fakeLock
		hosts map[string]string
		want  string
		err   error
	}{
		"platform python carried":   {fakeLock{"3.14", "3.12"}, map[string]string{"/usr/bin/python3": "3.14", "/usr/bin/python3.12": "3.12"}, "/usr/bin/python3", nil},
		"platform python too old":   {fakeLock{"3.14", "3.12"}, map[string]string{"/usr/bin/python3": "3.9", "/usr/bin/python3.12": "3.12"}, "/usr/bin/python3.12", nil},
		"newest locked ABI first":   {fakeLock{"3.14", "3.12"}, map[string]string{"/usr/bin/python3": "3.13", "/usr/bin/python3.14": "3.14", "/usr/bin/python3.12": "3.12"}, "/usr/bin/python3.14", nil},
		"another lock, another ABI": {fakeLock{"3.13"}, map[string]string{"/usr/bin/python3": "3.9", "/usr/bin/python3.12": "3.12", "/usr/bin/python3.13": "3.13"}, "/usr/bin/python3.13", nil},
		"nothing carried":           {fakeLock{"3.14"}, map[string]string{"/usr/bin/python3": "3.9"}, "", errNoLockedABI},
		"no platform python":        {fakeLock{"3.14"}, map[string]string{}, "", missing},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var probed []string
			probe := func(_ context.Context, path string) (string, error) {
				probed = append(probed, path)
				if abi, ok := test.hosts[path]; ok {
					return abi, nil
				}
				return "", missing
			}
			got, err := stageInterpreter(t.Context(), test.lock, probe)
			if got != test.want || !errors.Is(err, test.err) || test.err == nil && err != nil {
				t.Fatalf("got %q, %v; want %q, %v (probed %v)", got, err, test.want, test.err, probed)
			}
			if slices.ContainsFunc(probed, func(path string) bool {
				return !slices.Contains(append([]string{"/usr/bin/python3"}, prefixed(test.lock)...), path)
			}) {
				t.Fatalf("probed a path outside the fixed candidates: %v", probed)
			}
		})
	}
}

func prefixed(abis []string) []string {
	var paths []string
	for _, abi := range abis {
		paths = append(paths, "/usr/bin/python"+abi)
	}
	return paths
}
