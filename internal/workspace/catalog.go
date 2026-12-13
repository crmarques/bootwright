package workspace

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/crmarques/bootwright/addons"
)

func (s Store) addonDir() string { return filepath.Join(s.Root, "catalog", "addons") }

// Store the archive and digest together in a directory named by the hash
// of the package key. No operator-supplied component becomes a pathname.
func packageKey(p addons.Package) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(p.Ref.Name+"\x00"+p.Ref.Version)))
}
func (s Store) Packages() ([]addons.Package, error) {
	all, err := addons.Catalog()
	if err != nil {
		return nil, err
	}
	shipped := all
	// After controller installation the on-disk catalog is authoritative.
	// An explicitly deleted shipped package must stay absent until install.
	if _, e := os.Stat(filepath.Join(s.Root, "catalog", "installed")); e == nil {
		all = nil
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	entries, err := os.ReadDir(s.addonDir())
	if errors.Is(err, os.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".new-") {
			continue
		}
		dir := filepath.Join(s.addonDir(), entry.Name())
		if !entry.IsDir() {
			return nil, errors.New("invalid catalog entry")
		}
		archive, err := os.ReadFile(filepath.Join(dir, "package.tar.gz"))
		if err != nil {
			return nil, err
		}
		p, err := addons.Read(archive)
		if err != nil {
			return nil, err
		}
		pin, err := os.ReadFile(filepath.Join(dir, "identity"))
		if err != nil || string(pin) != identity(p) || packageKey(p) != entry.Name() {
			return nil, errors.New("package identity mismatch")
		}
		for _, prior := range shipped {
			if prior.Ref == p.Ref && prior.Digest != p.Digest {
				return nil, errors.New("package conflicts with shipped version")
			}
		}
		found := false
		for _, prior := range all {
			if prior.Ref == p.Ref {
				if prior.Digest != p.Digest {
					return nil, errors.New("different content for an admitted package version")
				}
				found = true
				break
			}
		}
		if !found {
			all = append(all, p)
		}
	}
	return all, nil
}

func identity(p addons.Package) string { return fmt.Sprintf("%s %d\n", p.Digest, p.Size) }

func (s Store) AddPackage(archive []byte, expected string, dry bool) (addons.Package, error) {
	p, err := addons.Read(archive)
	if err != nil {
		return p, err
	}
	if expected != "" && expected != p.Digest {
		return p, errors.New("package SHA-256 mismatch")
	}
	all, err := s.Packages()
	if err != nil {
		return p, err
	}
	for _, held := range all {
		if held.Ref == p.Ref {
			if held.Digest != p.Digest {
				return p, errors.New("different content for an admitted package version")
			}
			return held, nil
		}
	}
	shipped, err := addons.Catalog()
	if err != nil {
		return p, err
	}
	for _, prior := range shipped {
		if prior.Ref == p.Ref && prior.Digest != p.Digest {
			return p, errors.New("package conflicts with shipped version")
		}
	}
	if dry {
		return p, nil
	}
	return s.storePackage(p, archive, false)
}

func (s Store) storePackage(p addons.Package, archive []byte, shipped bool) (addons.Package, error) {
	root := s.addonDir()
	var err error
	if err = os.MkdirAll(root, 0700); err != nil {
		return p, err
	}
	dir, err := os.MkdirTemp(root, ".new-")
	if err != nil {
		return p, err
	}
	defer os.RemoveAll(dir)
	if err = writeFile(filepath.Join(dir, "package.tar.gz"), archive); err != nil {
		return p, err
	}
	if err = writeFile(filepath.Join(dir, "identity"), []byte(identity(p))); err != nil {
		return p, err
	}
	if shipped {
		if err = writeFile(filepath.Join(dir, "default"), []byte(identity(p))); err != nil {
			return p, err
		}
	}
	if err = os.Rename(dir, filepath.Join(root, packageKey(p))); err != nil {
		return p, err
	}
	return p, syncDir(root)
}

// DefaultPackages also admits earlier versions already present in the
// catalog. Never replace an operator entry or relabel it as a default.
func (s Store) DefaultPackages(install bool) ([]string, error) {
	if _, err := s.Packages(); err != nil {
		return nil, err
	}
	shipped, err := addons.Catalog()
	if err != nil {
		return nil, err
	}
	missing := []string{}
	for _, p := range shipped {
		if _, err = os.Lstat(filepath.Join(s.addonDir(), packageKey(p))); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		missing = append(missing, p.Ref.Name+"@"+p.Ref.Version)
		if install {
			if _, err = s.storePackage(p, p.Archive(), true); err != nil {
				return nil, err
			}
		}
	}
	if install {
		if err = writeFile(filepath.Join(s.Root, "catalog", "installed"), []byte("catalog-v1")); err != nil {
			return nil, err
		}
	}
	return missing, nil
}

func (s Store) CanUninstall() error {
	busy := errors.New("destroy.in-use")
	for _, name := range []string{"contexts", "catalog/artifacts", "sync", "policies"} {
		entries, err := os.ReadDir(filepath.Join(s.Root, name))
		if !os.IsNotExist(err) && (err != nil || len(entries) != 0) {
			return busy
		}
	}
	if data, err := os.ReadFile(filepath.Join(s.Root, "claims.json")); !os.IsNotExist(err) && (err != nil || strings.TrimSpace(string(data)) != "[]") {
		return busy
	}
	if _, err := s.Packages(); err != nil {
		return busy
	}
	entries, err := os.ReadDir(s.addonDir())
	if !os.IsNotExist(err) && err != nil {
		return busy
	}
	for _, entry := range entries {
		path := filepath.Join(s.addonDir(), entry.Name())
		mark, err := os.ReadFile(filepath.Join(path, "default"))
		if err != nil {
			return busy
		}
		data, err := os.ReadFile(filepath.Join(path, "identity"))
		if err != nil || string(mark) != string(data) {
			return busy
		}
	}
	return nil
}
