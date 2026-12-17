package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/toolpolicy"
)

type Artifact struct {
	Format     string                 `json:"format"`
	Members    map[string]Payload     `json:"members"`
	Name       string                 `json:"name"`
	Digest     string                 `json:"sha256"`
	Size       int64                  `json:"size"`
	Origin     string                 `json:"origin"`
	Provenance *toolpolicy.Provenance `json:"provenance,omitempty"`
}

// Summary is the entry without recorded signature bytes, for display
// (TRUST-48).
func (a Artifact) Summary() Artifact {
	if a.Provenance != nil {
		summary := a.Provenance.Summary()
		a.Provenance = &summary
	}
	return a
}

// ContentPath is the file that holds the entry's original bytes.
func (s Store) ContentPath(name string) string {
	return filepath.Join(s.artifactDir(), name, "content")
}

var artifactName = regexp.MustCompile(`^[a-zA-Z0-9][-a-zA-Z0-9._+]{0,199}$`)
var badArtifact = diagnostics.ErrContentUnavailable.Detail("missing or invalid artifact")

func (s Store) artifactDir() string { return filepath.Join(s.Root, "catalog", "artifacts") }

// unrecorded refuses an entry without provenance (TRUST-48).
func unrecorded(names []string) error {
	return diagnostics.ErrContentUnavailable.Detailf("catalog artifact %s has %w; delete it with bootwright catalog artifact delete --name <name> and add it again, after any context that uses it releases it", strings.Join(names, ", "), errUnrecorded)
}

var errUnrecorded = errors.New("no recorded provenance")

func (s Store) artifact(name string, verify bool) (Artifact, error) {
	a, err := s.entry(name, verify)
	if errors.Is(err, errUnrecorded) {
		return Artifact{}, unrecorded([]string{name})
	}
	return a, err
}

// entry reads an entry. An entry without provenance reports errUnrecorded
// together with the entry, which only deletion may still use.
func (s Store) entry(name string, verify bool) (Artifact, error) {
	var a Artifact
	if !artifactName.MatchString(name) {
		return a, badArtifact
	}
	dir := filepath.Join(s.artifactDir(), name)
	metadata, err := os.ReadFile(filepath.Join(dir, "identity"))
	if err != nil {
		return a, err
	}
	if json.Unmarshal(metadata, &a) != nil || a.Name != name || a.Size < 0 || len(a.Digest) != 64 || !a.validRecipe() || a.Provenance != nil && !a.Provenance.Valid() {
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
	if m, ok := a.Members["media"]; ok && a.Format != "binary" && verify {
		if err = verifyMedia(filepath.Join(dir, "media"), m); err != nil {
			return Artifact{}, err
		}
	}
	if a.Provenance == nil {
		return a, errUnrecorded
	}
	return a, nil
}

func verifyMedia(file string, m Payload) error {
	f, err := os.OpenFile(file, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return badArtifact
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != m.Size || info.Mode().Perm() != 0600 {
		return badArtifact
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil || fmt.Sprintf("%x", h.Sum(nil)) != m.Digest {
		return badArtifact
	}
	return nil
}

func (s Store) VerifiedArtifact(name, expected string) (Artifact, error) {
	a, err := s.artifact(name, true)
	if errors.Is(err, errUnrecorded) {
		return Artifact{}, err
	}
	if err != nil || expected != "" && a.Digest != expected {
		return Artifact{}, badArtifact
	}
	if a.Format != "binary" {
		if err = s.extract(a, ""); err != nil {
			return Artifact{}, err
		}
	}
	return a, nil
}

func (s Store) extract(a Artifact, dest string) error {
	f, err := os.OpenFile(filepath.Join(s.artifactDir(), a.Name, "content"), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return badArtifact
	}
	defer f.Close()
	return a.replay(f, dest)
}

func (s Store) Artifacts(verify bool) ([]Artifact, error) {
	return s.ArtifactsContext(context.Background(), verify)
}

func (s Store) ArtifactsContext(ctx context.Context, verify bool) ([]Artifact, error) {
	entries, err := os.ReadDir(s.artifactDir())
	all := []Artifact{}
	if errors.Is(err, os.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	checked := make([]Artifact, len(entries))
	failures := make([]error, len(entries))
	err = parallel.Each(ctx, len(entries), func(_ context.Context, i int) error {
		d := entries[i]
		if strings.HasPrefix(d.Name(), ".new-") {
			return nil
		}
		var err error
		if verify {
			checked[i], err = s.VerifiedArtifact(d.Name(), "")
		} else {
			checked[i], err = s.artifact(d.Name(), false)
		}
		if err == nil && !d.IsDir() {
			err = badArtifact
		}
		failures[i] = err
		return nil
	})
	if err != nil {
		return nil, err
	}
	var failed, missing []string
	for i, d := range entries {
		switch {
		case errors.Is(failures[i], errUnrecorded):
			missing = append(missing, d.Name())
		case failures[i] != nil:
			failed = append(failed, d.Name())
		case !strings.HasPrefix(d.Name(), ".new-"):
			all = append(all, checked[i])
		}
	}
	var errs []error
	if len(missing) > 0 {
		errs = append(errs, unrecorded(missing))
	}
	if len(failed) > 0 {
		errs = append(errs, fmt.Errorf("%w: %s", badArtifact, strings.Join(failed, ", ")))
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return all, nil
}

// Stage in private scratch for review. No catalog path exists until the
// precise bytes are approved and checked a second time during publication.
func (s Store) AddArtifact(ctx context.Context, name, origin, expected string, source func(io.Writer) error, approve func(Artifact) (bool, error)) (Artifact, error) {
	return s.ImportArtifact(ctx, name, origin, expected, Packaging{}, source, approve)
}

// ImportArtifact records the operator's admission as the provenance.
func (s Store) ImportArtifact(ctx context.Context, name, origin, expected string, p Packaging, source func(io.Writer) error, approve func(Artifact) (bool, error)) (Artifact, error) {
	return s.AdmitArtifact(ctx, name, origin, expected, p, source, func(a Artifact) (*toolpolicy.Provenance, error) {
		ok, err := approve(a)
		if err != nil || !ok {
			return nil, err
		}
		return &toolpolicy.Provenance{Approval: toolpolicy.ApprovalAdmission}, nil
	})
}

// AdmitArtifact publishes the bytes only when approve returns the provenance
// to record with them (TRUST-48). A nil provenance without error admits
// nothing.
func (s Store) AdmitArtifact(ctx context.Context, name, origin, expected string, p Packaging, source func(io.Writer) error, approve func(Artifact) (*toolpolicy.Provenance, error)) (Artifact, error) {
	a := Artifact{Name: name, Origin: origin}
	if err := p.Validate(name); err != nil {
		return a, err
	}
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
	if err = source(&packageWriter{ctx: ctx, dst: io.MultiWriter(f, h), remaining: packageLimit(name)}); err != nil {
		return a, err
	}
	a.Digest = fmt.Sprintf("%x", h.Sum(nil))
	if expected != "" && expected != a.Digest {
		return a, errors.New("trust.sha256-mismatch: artifact SHA-256 mismatch")
	}
	a.Size, err = f.Seek(0, io.SeekCurrent)
	if err != nil {
		return a, err
	}
	if err = a.resolve(f, p, ""); err != nil {
		return a, err
	}
	if existing, err := s.artifact(name, true); err == nil {
		if existing.Digest != a.Digest || existing.Format != a.Format || !maps.Equal(existing.Members, a.Members) {
			return a, errors.New("trust.catalog-key-taken: different content or member selection for an admitted artifact")
		}
		return existing, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return a, err
	}
	preview := a
	preview.Members = maps.Clone(a.Members)
	provenance, err := approve(preview)
	if err != nil || provenance == nil {
		return a, err
	}
	if !provenance.Valid() {
		return a, badArtifact
	}
	a.Provenance = provenance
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
	if _, media := a.Members["media"]; media && a.Format != "binary" {
		if err = a.replay(f, tmp); err != nil {
			return a, err
		}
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

func (d ArtifactDriver) Observe(ctx context.Context, _ plan.Step, rec engine.Record) (engine.Observation, error) {
	m, _, err := d.Store.InstallMedia(d.Name, d.Expected)
	if err != nil {
		return engine.Observation{Note: "Check catalog artifact " + d.Name + " and the approved installation media digest."}, diagnostics.ErrContentUnavailable
	}
	if rec.ApprovedPin != "" && rec.ApprovedPin != m.Pin {
		return engine.Observation{}, diagnostics.ErrInitialFieldChanged
	}
	note := "Catalog artifact " + d.Name + " SHA-256 " + m.Source
	if m.Member != "" {
		note += " member " + m.Member + " SHA-256 " + m.Digest
	}
	return engine.Observation{State: "present", Verified: true, Identity: m.Digest, Pin: m.Pin, Note: note}, ctx.Err()
}

func (ArtifactDriver) Act(context.Context, plan.Step, engine.Record) error { return badArtifact }

type Media struct {
	Payload
	Name, Source, Pin string
}

func (s Store) InstallMedia(name, expected string) (Media, string, error) {
	a, err := s.artifact(name, true)
	payload, ok := a.Members["media"]
	if err != nil || !ok || expected != "" && payload.Digest != expected {
		return Media{}, "", badArtifact
	}
	m := a.media()
	file := "content"
	if payload.Member != "" {
		file = "media"
	}
	return m, filepath.Join(s.artifactDir(), name, file), nil
}

func (a Artifact) media() Media {
	payload := a.Members["media"]
	m := Media{Payload: payload, Name: a.Name, Source: a.Digest, Pin: payload.Digest}
	if payload.Member != "" {
		m.Pin = fmt.Sprintf("%x", sha256.Sum256([]byte(a.Digest+"/"+a.Format+"/"+payload.Member+"/"+payload.Digest)))
	}
	return m
}
