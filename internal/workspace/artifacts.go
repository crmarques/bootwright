package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type Artifact struct {
	Name   string `json:"name"`
	Digest string `json:"sha256"`
	Size   int64  `json:"size"`
	Origin string `json:"origin"`
}

var artifactName = regexp.MustCompile(`^[a-zA-Z0-9][-a-zA-Z0-9._+]{0,199}$`)
var badArtifact = errors.New("trust.content-unavailable: missing or invalid artifact")

func (s Store) artifactDir() string { return filepath.Join(s.Root, "catalog", "artifacts") }

func (s Store) artifact(name string, verify bool) (Artifact, error) {
	var a Artifact
	if !artifactName.MatchString(name) {
		return a, badArtifact
	}
	dir := filepath.Join(s.artifactDir(), name)
	metadata, err := os.ReadFile(filepath.Join(dir, "identity"))
	if err != nil {
		return a, err
	}
	if json.Unmarshal(metadata, &a) != nil || a.Name != name || a.Size < 0 || len(a.Digest) != 64 {
		return Artifact{}, badArtifact
	}
	f, err := os.OpenFile(filepath.Join(dir, "content"), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return a, badArtifact
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != a.Size {
		return a, badArtifact
	}
	if verify {
		hash := sha256.New()
		size, err := io.Copy(hash, f)
		if err != nil || size != a.Size || fmt.Sprintf("%x", hash.Sum(nil)) != a.Digest {
			return a, badArtifact
		}
	}
	return a, nil
}

func (s Store) Artifacts(verify bool) ([]Artifact, error) {
	entries, err := os.ReadDir(s.artifactDir())
	all := []Artifact{}
	if errors.Is(err, os.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	var failed []string
	for _, d := range entries {
		if strings.HasPrefix(d.Name(), ".new-") {
			continue
		}
		a, err := s.artifact(d.Name(), verify)
		if !d.IsDir() || err != nil {
			failed = append(failed, d.Name())
			continue
		}
		all = append(all, a)
	}
	if len(failed) > 0 {
		return nil, fmt.Errorf("%w: %s", badArtifact, strings.Join(failed, ", "))
	}
	return all, nil
}

// Stage in private scratch for review. No catalog path exists until the
// precise bytes are approved and checked a second time during publication.
func (s Store) AddArtifact(ctx context.Context, name, origin, expected string, source func(io.Writer) error, approve func(Artifact) (bool, error)) (Artifact, error) {
	a := Artifact{Name: name, Origin: origin}
	if !artifactName.MatchString(name) {
		return a, errors.New("invalid artifact name")
	}
	f, err := os.CreateTemp("", "bootwright-artifact-")
	if err != nil {
		return a, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	if err = source(io.MultiWriter(f, h)); err != nil {
		return a, err
	}
	a.Digest = fmt.Sprintf("%x", h.Sum(nil))
	if expected != "" && expected != a.Digest {
		return a, errors.New("artifact SHA-256 mismatch")
	}
	a.Size, err = f.Seek(0, io.SeekCurrent)
	if err != nil {
		return a, err
	}
	if existing, err := s.artifact(name, true); err == nil {
		if existing.Digest != a.Digest {
			return a, errors.New("different content for an admitted artifact")
		}
		return existing, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return a, err
	}
	ok, err := approve(a)
	if err != nil || !ok {
		return a, err
	}
	if err = ctx.Err(); err != nil {
		return a, err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return a, err
	}
	parent := s.artifactDir()
	if err = os.MkdirAll(parent, 0700); err != nil {
		return a, err
	}
	tmp, err := os.MkdirTemp(parent, ".new-")
	if err != nil {
		return a, err
	}
	defer os.RemoveAll(tmp)
	dst, err := os.OpenFile(filepath.Join(tmp, "content"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return a, err
	}
	h.Reset()
	n, err := io.Copy(io.MultiWriter(dst, h), f)
	if err == nil {
		err = dst.Sync()
	}
	closeErr := dst.Close()
	if err != nil {
		return a, err
	}
	if closeErr != nil {
		return a, closeErr
	}
	if n != a.Size || fmt.Sprintf("%x", h.Sum(nil)) != a.Digest {
		return a, badArtifact
	}
	data, err := json.Marshal(a)
	if err != nil {
		return a, err
	}
	if err = writeFile(filepath.Join(tmp, "identity"), data); err != nil {
		return a, err
	}
	if err = ctx.Err(); err != nil {
		return a, err
	}
	if err = unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, filepath.Join(parent, name), unix.RENAME_NOREPLACE); err != nil {
		return a, err
	}
	return a, syncDir(parent)
}

func ImageArtifact(hash string) string { return "machine-image-" + hash }

type ArtifactDriver struct {
	Store          Store
	Name, Expected string
}

func (d ArtifactDriver) Observe(ctx context.Context, _ plan.Step, _ engine.Record) (engine.Observation, error) {
	a, err := d.Store.artifact(d.Name, true)
	if err != nil || d.Expected != "" && d.Expected != a.Digest {
		return engine.Observation{}, badArtifact
	}
	return engine.Observation{State: "present", Verified: true, Identity: a.Digest, Pin: a.Digest, Note: "Catalog artifact " + d.Name + " SHA-256 " + a.Digest}, ctx.Err()
}

func (ArtifactDriver) Act(context.Context, plan.Step, engine.Record) error { return badArtifact }

func (s Store) InstallMedia(name, expected string) (Artifact, string, error) {
	a, err := s.artifact(name, true)
	if err != nil || expected != "" && a.Digest != expected {
		return Artifact{}, "", badArtifact
	}
	return a, filepath.Join(s.artifactDir(), name, "content"), nil
}
