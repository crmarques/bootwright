package nativeexec

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/crmarques/bootwright/internal/nativefs"
)

var errUnqualified = errors.New("unqualified system executable")

func Qualify(path string) (string, error) {
	return qualify(path, os.Readlink, os.Lstat)
}

func qualify(path string, readlink func(string) (string, error), stat func(string) (fs.FileInfo, error)) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errUnqualified
	}
	rule := nativefs.Ownership{Owners: nativefs.RootOwner, Sticky: nativefs.StickyRefused, Lstat: stat, Readlink: readlink}
	resolved, info, err := rule.ResolveOwned(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", errUnqualified
	}
	return resolved, nil
}
