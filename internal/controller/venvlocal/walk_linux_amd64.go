//go:build linux && amd64

package venvlocal

import (
	"errors"
	"os"

	"github.com/crmarques/bootwright/internal/nativefs"
)

// ownedExecutable resolves path to an executable regular file a trusted
// account owns below directories it owns, none writable by a group or other
// account, sticky or not.
func (a *Adapter) ownedExecutable(path string) (string, error) {
	resolved, info, err := a.rule().ResolveOwned(path)
	if err != nil {
		return "", walkFailure(err, path+" is not installed")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", failure(resolved + " is not an executable regular file root owns without group or other write")
	}
	return resolved, nil
}

// ownedDirectory holds a directory and every parent to the same rule.
func (a *Adapter) ownedDirectory(path string) error {
	_, info, err := a.rule().ResolveOwned(path)
	if err != nil {
		return walkFailure(err, path+" is not an installed directory")
	}
	if !info.IsDir() {
		return failure(path + " is not an installed directory")
	}
	return nil
}

func walkFailure(err error, missing string) error {
	var fault *nativefs.OwnershipFault
	if errors.As(err, &fault) && (fault.Verdict == nativefs.ForeignOwner || fault.Verdict == nativefs.Writable) {
		return failure(fault.Path + " is writable by an account other than root, or not owned by root")
	}
	return failure(missing)
}

func (a *Adapter) rule() nativefs.Ownership {
	return nativefs.Ownership{Owners: a.trusted, Sticky: nativefs.StickyRefused, Top: a.top}
}

func (a *Adapter) owned(info os.FileInfo) bool {
	return a.rule().AdmitsInfo(info) == nativefs.Admitted
}
