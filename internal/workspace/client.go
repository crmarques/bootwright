package workspace

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

var clientBuild sync.Mutex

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
func (s Store) Client(tool, release, expected string) (string, error) {
	if len(expected) != 64 || !artifactName.MatchString(release) {
		return "", badArtifact
	}
	artifact := tool
	members := []string{tool}
	switch tool {
	case "oc", "kubectl":
		artifact = "openshift-clients"
		members = []string{"oc", "kubectl"}
	case "openshift-install", "openshift-install-fips":
	case "virtctl", "helm", "kustomize":
	default:
		return "", badArtifact
	}
	clientBuild.Lock()
	defer clientBuild.Unlock()
	a, err := s.artifact(artifact+"-"+release, true)
	if err != nil {
		return "", badArtifact
	}
	if a.Digest != expected {
		return "", badArtifact
	}
	source, err := os.OpenFile(filepath.Join(s.artifactDir(), a.Name, "content"), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", badArtifact
	}
	defer source.Close()
	parent := filepath.Join(s.Root, "clients", artifact, release)
	final := filepath.Join(parent, a.Digest)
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
	sums := map[string]string{}
	extract := func(name string, in io.Reader) error {
		if _, ok := sums[name]; ok {
			return badArtifact
		}
		out, err := os.OpenFile(filepath.Join(temp, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0500)
		if err != nil {
			return err
		}
		defer out.Close()
		h := sha256.New()
		n, err := io.Copy(io.MultiWriter(h, out), io.LimitReader(in, (1<<30)+1))
		if err != nil || n == 0 || n > 1<<30 {
			return badArtifact
		}
		sums[name] = fmt.Sprintf("%x", h.Sum(nil))
		return out.Sync()
	}
	archiveHash := sha256.New()
	stream := io.TeeReader(source, archiveHash)
	if tool == "virtctl" {
		if err = extract(tool, stream); err != nil {
			return "", err
		}
	} else {
		gz, err := gzip.NewReader(stream)
		if err != nil {
			return "", badArtifact
		}
		defer gz.Close()
		tr := tar.NewReader(io.LimitReader(gz, 3<<30))
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", badArtifact
			}
			name := path.Clean(hdr.Name)
			if tool == "helm" {
				if name != "linux-amd64/helm" {
					continue
				}
				name = tool
			}
			if !slices.Contains(members, name) {
				continue
			}
			if hdr.Typeflag != tar.TypeReg || hdr.Mode&0111 == 0 || extract(name, tr) != nil {
				return "", badArtifact
			}
		}
	}
	if _, err = io.Copy(io.Discard, stream); err != nil || len(sums) != len(members) || fmt.Sprintf("%x", archiveHash.Sum(nil)) != a.Digest {
		return "", badArtifact
	}
	if _, err = os.Lstat(final); os.IsNotExist(err) {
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
	}
	for name, sum := range sums {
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
		if err != nil || fmt.Sprintf("%x", h.Sum(nil)) != sum {
			return "", badArtifact
		}
	}
	return filepath.Join(final, tool), nil
}
