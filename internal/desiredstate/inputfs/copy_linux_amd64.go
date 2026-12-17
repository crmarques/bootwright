//go:build linux && amd64

package inputfs

import (
	"context"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

// CopySource includes non-YAML files and empty directories. Unlike a Git
// snapshot it cannot skip a subtree, even one normally ignored by admission.
// "." names the source itself, whether a directory or a single file.
func (r Reader) CopySource(ctx context.Context, source string) ([]string, []desiredstate.SourceFile, error) {
	root, err := filepath.Abs(source)
	if err != nil || source == "" {
		return nil, nil, failure("input.read", "source required", source)
	}
	session, err := r.begin(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	defer session.Close()
	scan, err := discoverThrough(ctx, session)
	if err != nil {
		return nil, nil, err
	}
	defer scan.root.Close()
	scan.all, scan.copyTree = true, true
	f, stat, err := scan.openPath(root, pathHandle)
	if err != nil {
		return nil, nil, err
	}
	f.Close()
	if stat.Mode&syscall.S_IFMT == syscall.S_IFDIR {
		err = scan.source(root)
	} else {
		err = scan.candidate(root, stat)
	}
	if err != nil {
		return nil, nil, err
	}
	files, err := scan.readFiles(scan.files, desiredstate.MaxAllFileBytes, desiredstate.MaxAllFileBytes, "file bytes", "aggregate file bytes")
	if err != nil {
		return nil, nil, err
	}
	if err = scan.verifyDirectories(); err != nil {
		return nil, nil, err
	}
	var dirs []string
	for path := range scan.directories {
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, nil, failure("input.read", "invalid entry", path)
		}
		dirs = append(dirs, rel)
	}
	slices.Sort(dirs)
	for i, file := range files {
		rel, err := filepath.Rel(root, file.Path())
		if err != nil || !filepath.IsLocal(rel) {
			return nil, nil, failure("input.read", "invalid entry", file.Path())
		}
		files[i] = desiredstate.NewSourceFile(rel, file.Bytes()).WithMode(file.Mode())
	}
	return dirs, files, nil
}
