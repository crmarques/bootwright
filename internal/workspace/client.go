package workspace

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/engine"
)

// Only builders publishing the same catalog entry share a cache lock.
var clientBuild sync.Map

// TemporaryClients returns an inspection view. Verify the same archives and
// existing cache entries as execution but keep cold extractions private to
// this call, including any renderer used to read a GitOps release target.
func (s Store) TemporaryClients() (Store, func(), error) {
	dir, err := os.MkdirTemp("", "bootwright-tools-")
	if err != nil {
		return Store{}, nil, err
	}
	s.clientScratch = dir
	return s, func() { os.RemoveAll(dir) }, nil
}

// Client selects an admitted release artifact. Only exact regular members
// are extracted. A cache hit must still match the verified catalog bytes.
func (s Store) Client(tool string, pin engine.ToolPin) (string, error) {
	release := pin.Version
	if !artifactName.MatchString(release) {
		return "", badArtifact
	}
	artifact := tool
	switch tool {
	case "oc", "kubectl":
		artifact = "openshift-clients"
	case "openshift-install", "openshift-install-fips", "virtctl", "helm", "kustomize":
	default:
		return "", badArtifact
	}
	if s.clientScratch == "" {
		lock, _ := clientBuild.LoadOrStore(filepath.Join(s.Root, artifact, release), new(sync.Mutex))
		mu := lock.(*sync.Mutex)
		mu.Lock()
		defer mu.Unlock()
	}
	a, err := s.artifact(artifact+"-"+release, true)
	if err != nil {
		return "", badArtifact
	}
	resolved, err := a.toolPin(artifact, release)
	resolved.ServerVersion = pin.ServerVersion
	if err != nil || resolved != pin {
		return "", badArtifact
	}
	parent := filepath.Join(s.Root, "clients", artifact, release)
	final := filepath.Join(parent, a.Digest)
	info, err := os.Lstat(final)
	if os.IsNotExist(err) {
		if s.clientScratch != "" {
			parent = s.clientScratch
		} else if err = os.MkdirAll(parent, 0700); err != nil {
			return "", err
		}
		temp, err := os.MkdirTemp(parent, ".build-")
		if err != nil {
			return "", err
		}
		if s.clientScratch == "" {
			defer os.RemoveAll(temp)
		}
		if err = s.extract(a, temp); err != nil {
			return "", err
		}
		if s.clientScratch != "" {
			return filepath.Join(temp, tool), nil
		}
		if err = syncDir(temp); err != nil {
			return "", err
		}
		if err = os.Rename(temp, final); err != nil {
			return "", err
		}
		if err = syncDir(parent); err != nil {
			return "", err
		}
	} else if err != nil || !info.IsDir() {
		return "", badArtifact
	} else if err = s.extract(a, ""); err != nil {
		// Recheck the approved member selection without writing another cached copy.
		return "", err
	}
	for name, payload := range a.Members {
		file, err := os.OpenFile(filepath.Join(final, name), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			return "", badArtifact
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0500 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			file.Close()
			return "", badArtifact
		}
		h := sha256.New()
		_, err = io.Copy(h, file)
		file.Close()
		if err != nil || fmt.Sprintf("%x", h.Sum(nil)) != payload.Digest {
			return "", badArtifact
		}
	}
	return filepath.Join(final, tool), nil
}
