package workspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"time"

	"golang.org/x/crypto/argon2"
	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/trust"
)

const archiveFormat = "Bootwright-v1alpha1\x00"
const saltSize = 16

var invalidBackup = errors.New("state.backup-unreadable")
var pointID = regexp.MustCompile("^point-[0-9a-f]{32}$")

// Point is safe to present. No key material or archive contents are
// returned by the CLI, including in failure diagnostics.
type Point struct {
	Media         []Artifact            `json:"media,omitempty"`
	Activation    string                `json:"activationId,omitempty"`
	GitOpsChecked time.Time             `json:"gitOpsCheckedAt,omitzero"`
	VerifiedAt    time.Time             `json:"verifiedAt,omitzero"`
	Previous      map[string]PriorPoint `json:"previous,omitempty"`
	Backups       []ExternalBackup      `json:"backups,omitempty"`
	ID            string                `json:"pointId"`
	Name          string                `json:"context"`
	Owner         string                `json:"ownerId"`
	Created       time.Time             `json:"capturedAt"`
	Selected      map[string]string     `json:"selected"`
	Heads         map[string]string     `json:"heads"`
	Packages      map[string]string     `json:"packages,omitempty"`
	Survivors     []string              `json:"verifyInPlace,omitempty"`
	Gaps          []string              `json:"gaps,omitempty"`
}

type snapshot struct {
	Point        Point
	Git          map[string]repositoryCopy
	State        *engine.State
	Key, Keyring []byte
	Hosts        trust.Store
	Packages     map[string][]byte
}

func archiveKey(password, header []byte) []byte {
	return argon2.IDKey(password, header[len(archiveFormat):], 3, 64*1024, 2, 32)
}

func (a *snapshot) encrypt(password []byte) ([]byte, error) {
	if len(password) == 0 {
		return nil, invalidBackup
	}
	header := make([]byte, len(archiveFormat)+saltSize)
	rand.Read(header[copy(header, archiveFormat):])
	key := archiveKey(password, header)
	defer clear(key)
	cipher, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	if len(data)+len(header)+cipher.Overhead() > desiredstate.MaxAllFileBytes {
		return nil, errors.New("input.limit: recovery archive too large")
	}
	return cipher.Seal(header, nil, data, header), nil
}

func decryptArchive(data, password []byte) (*snapshot, error) {
	n := len(archiveFormat) + saltSize
	if len(password) == 0 || len(data) <= n || len(data) > desiredstate.MaxAllFileBytes || !bytes.HasPrefix(data, []byte(archiveFormat)) {
		return nil, invalidBackup
	}
	key := archiveKey(password, data[:n])
	defer clear(key)
	cipher, err := newAEAD(key)
	if err != nil {
		return nil, invalidBackup
	}
	plain, err := cipher.Open(nil, nil, data[n:], data[:n])
	if err != nil {
		return nil, invalidBackup
	}
	defer clear(plain)
	var a snapshot
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.DisallowUnknownFields()
	if !json.Valid(plain) || dec.Decode(&a) != nil || !validName.MatchString(a.Point.Name) || !ownerID.MatchString(a.Point.Owner) || !pointID.MatchString(a.Point.ID) || a.Point.Activation != "" || a.Point.Created.IsZero() || a.State == nil {
		return nil, invalidBackup
	}
	if _, err = decryptRing(a.Point.Owner, a.Key, a.Keyring); err != nil {
		return nil, invalidBackup
	}
	return &a, nil
}

func (c Context) recoveryDigest(ctx context.Context) (string, error) {
	repos, err := c.repositories()
	if err != nil {
		return "", err
	}
	refs := map[string]repositoryCopy{}
	for name, repo := range repos {
		r, err := repo.branches(ctx)
		if err != nil {
			return "", err
		}
		refs[name] = r
	}
	state, err := c.Records()
	if err != nil {
		return "", err
	}
	key, sealed, err := c.sealed()
	defer clear(key)
	if err != nil {
		return "", err
	}
	hosts, err := c.Hosts()
	if err != nil {
		return "", err
	}
	data, err := json.Marshal([]any{c.ID, refs, state, hosts, sha256.Sum256(sealed)})
	return fmt.Sprintf("%x", sha256.Sum256(data)), err
}

type BackupStatus struct {
	Point       Point       `json:"point"`
	SHA256      string      `json:"sha256"`
	Inputs      string      `json:"inputs"`
	Due         bool        `json:"due"`
	LatestCopy  *PriorPoint `json:"latestIndependentCopy,omitempty"`
	Independent bool        `json:"independentlyVerified"`
}

func (c Context) BackupStatus(ctx context.Context) (BackupStatus, error) {
	status := BackupStatus{Due: true}
	data, err := os.ReadFile(filepath.Join(c.dir, "backup"))
	if errors.Is(err, os.ErrNotExist) {
		return status, nil
	}
	if err != nil || json.Unmarshal(data, &status) != nil || status.Point.Owner != c.ID {
		return status, invalidBackup
	}
	status.Independent = false
	status.LatestCopy = nil
	for id, prior := range status.Point.Previous {
		if prior.Copy == nil || prior.Copy.ID != id || prior.Captured.IsZero() || !validTime(prior.Copy.Verified) || prior.Copy.Copied.Before(prior.Captured) || prior.Copy.Verified.Before(prior.Copy.Copied) {
			continue
		}
		last := status.LatestCopy
		if last == nil || prior.Captured.After(last.Captured) || prior.Captured.Equal(last.Captured) && id > last.Copy.ID {
			status.LatestCopy = &prior
		}
	}
	now, err := c.recoveryDigest(ctx)
	status.Due = err != nil || status.Inputs != now || len(status.Point.Gaps) > 0
	return status, err
}

// BackupObserver checks published routes against the completed operation
// while the same local snapshot is held. Return safe diagnostics only.
type BackupObserver func(context.Context, Store, Context, *blueprint.Admission, *engine.Operation, *engine.State) []string

func (p *Point) observeGitOps(ctx context.Context, store Store, active Context, b *blueprint.Admission, state *engine.State, observe BackupObserver) {
	if !slices.ContainsFunc(b.Objects, func(o api.Object) bool { return o.Kind == api.GitRepository }) {
		return
	}
	op := selection(state)
	if len(p.Gaps) > 0 || op == nil || op.Plan == nil || observe == nil || active.RequireActive() != nil {
		p.Gaps = append(p.Gaps, "published revisions not observed")
		return
	}
	gaps := observe(ctx, store, active, b, op, state)
	if len(gaps) != 0 {
		p.Gaps = append(p.Gaps, gaps...)
		return
	}
	p.GitOpsChecked = time.Now().UTC()
}

// Publish only after a consistent snapshot. A failed output cannot move
// the last local point. An independent verification is a separate event.
func (s Store) WriteBackup(ctx context.Context, c Context, pass []byte, evidence Evidence, observe BackupObserver, write func([]byte) error) (Point, error) {
	var p Point
	release, err := c.lock("operations", true)
	if err != nil {
		return p, ContextBusy(err)
	}
	defer release()
	finish, err := c.lock("snapshot", false)
	if err != nil {
		return p, err
	}
	defer finish()
	unlock, err := c.lock("keyring", true)
	if err != nil {
		return p, err
	}
	defer unlock()
	before, err := c.recoveryDigest(ctx)
	if err != nil {
		return p, err
	}
	prior, err := c.history(ctx, pass, evidence)
	if err != nil {
		return p, err
	}
	a := snapshot{}
	a.Hosts, err = c.Hosts()
	if err != nil {
		return p, err
	}
	a.Key, a.Keyring, err = c.sealed()
	if err != nil {
		return p, err
	}
	defer clear(a.Key)
	if _, err = decryptRing(c.ID, a.Key, a.Keyring); err != nil {
		return p, err
	}
	a.State, err = c.Records()
	if err != nil {
		return p, err
	}
	if err = c.checkJournal(a.State); err != nil {
		return p, err
	}
	a.Git, err = c.snapshotGit(ctx)
	if err != nil {
		return p, err
	}
	p = Point{Previous: prior, Backups: evidence.Backups, ID: "point-" + randomID(), Name: c.Name, Owner: c.ID, Created: time.Now().UTC(), Heads: map[string]string{}, Packages: map[string]string{}}
	for name, r := range a.Git {
		p.Heads[name] = r.Refs[r.Branch]
	}
	packages, err := s.Packages()
	if err != nil {
		return p, err
	}
	p.Selected = maps.Clone(p.Heads)
	if op := selection(a.State); op != nil && op.Command == "apply" && op.Complete && op.Commits[api.Blueprint] == op.Commit && op.Commit != "" {
		p.Selected = maps.Clone(op.Commits)
		p.VerifiedAt = op.Ended
	}
	for name, hash := range p.Selected {
		if hash == "" || p.Heads[name] == "" {
			p.Gaps = append(p.Gaps, name+": selected revision unavailable")
		}
	}
	files, err := c.Files(ctx, p.Selected[api.Blueprint])
	if err != nil {
		return p, err
	}
	a.Packages = map[string][]byte{}
	b, err := blueprint.Resolve(ctx, files, packages)
	if err != nil {
		p.Gaps = append(p.Gaps, "local blueprint has unresolved inputs")
	} else {
		p.coverage(b.Objects, a.State)
		p.captureMedia(s, b.Objects, a.State)
		for _, run := range b.Runs {
			pkg := b.Packages[run.Binding.Addon]
			key := packageKey(pkg)
			a.Packages[key] = pkg.Archive()
			p.Packages[key] = pkg.Digest
		}
	}
	if op := a.State.Last; op != nil {
		for _, step := range op.Plan.Steps {
			if step.PackageDigest == "" {
				continue
			}
			i := slices.IndexFunc(packages, func(p addons.Package) bool { return p.Digest == step.PackageDigest })
			if i < 0 {
				p.Gaps = append(p.Gaps, step.ID+": missing pinned package")
				continue
			}
			pkg := packages[i]
			a.Packages[packageKey(pkg)] = pkg.Archive()
			p.Packages[packageKey(pkg)] = pkg.Digest
		}
	}
	if b != nil && err == nil {
		p.observeGitOps(ctx, s, c, b, a.State, observe)
	}
	a.Point = p
	data, err := a.encrypt(pass)
	if err != nil {
		return p, err
	}
	if after, err := c.recoveryDigest(ctx); err != nil || before != after {
		return p, diagnostics.ErrRecoveryIncomplete.Detail("snapshot changed")
	}
	if err = ctx.Err(); err != nil {
		return p, err
	}
	if err = write(data); err != nil {
		return p, err
	}
	receipt, err := json.Marshal(BackupStatus{Point: p, Inputs: before, SHA256: fmt.Sprintf("%x", sha256.Sum256(data))})
	if err != nil {
		return p, err
	}
	return p, writeFile(filepath.Join(c.dir, "backup"), receipt)
}

// Keep recipes for approved catalog images available after controller loss.
// Source downloads remain operator-owned and are never copied into backups.
func (p *Point) captureMedia(s Store, objects []api.Object, state *engine.State) {
	for _, o := range objects {
		image, ok := o.Spec.(*api.MachineImageSpec)
		if !ok || image.Artifact == "" {
			continue
		}
		rec := state.Records[o.Identity()]
		if rec.ApprovedPin == "" {
			continue
		}
		a, err := s.artifact(image.Artifact, false)
		if err != nil || a.media().Pin != rec.ApprovedPin {
			p.Gaps = append(p.Gaps, o.Identity()+": approved catalog image recipe unavailable")
			continue
		}
		p.Media = append(p.Media, a)
	}
}

type Restore struct {
	store       Store
	archive     *snapshot
	digest      string
	replacement *Replacement
}

func (r *Restore) Point() Point {
	p := r.archive.Point
	p.Media = slices.Clone(p.Media)
	for i, m := range p.Media {
		p.Media[i].Members = maps.Clone(m.Members)
	}
	p.Previous = maps.Clone(p.Previous)
	p.Backups = slices.Clone(p.Backups)
	p.Selected = maps.Clone(p.Selected)
	p.Heads = maps.Clone(p.Heads)
	p.Packages = maps.Clone(p.Packages)
	p.Gaps = slices.Clone(p.Gaps)
	p.Survivors = slices.Clone(p.Survivors)
	return p
}

func (s Store) InspectBackup(ctx context.Context, data, pass []byte) (*Restore, error) {
	return s.inspectBackup(ctx, data, pass, false)
}

func (s Store) InspectReplacement(ctx context.Context, data, pass []byte) (*Restore, error) {
	return s.inspectBackup(ctx, data, pass, true)
}

// ArchivePoint authenticates the manifest without admitting a restore target.
// Verification exercises the same local dependency checks as restore.
func (s Store) ArchivePoint(ctx context.Context, data, pass []byte, verify bool) (Point, error) {
	var a *snapshot
	var err error
	if verify {
		a, err = s.verifyArchive(ctx, data, pass)
	} else {
		a, err = decryptArchive(data, pass)
	}
	if err != nil {
		return Point{}, err
	}
	defer clear(a.Key)
	return a.Point, nil
}

func (s Store) verifyArchive(ctx context.Context, data, pass []byte) (*snapshot, error) {
	a, err := decryptArchive(data, pass)
	if err != nil {
		return nil, err
	}
	if len(a.Git) != len(a.Point.Heads) || len(a.Packages) != len(a.Point.Packages) {
		return nil, invalidBackup
	}
	for name, repo := range a.Git {
		if a.Point.Heads[name] != repo.Refs[repo.Branch] {
			return nil, invalidBackup
		}
	}
	for key, raw := range a.Packages {
		pkg, err := s.AddPackage(raw, a.Point.Packages[key], true)
		if err != nil || key != packageKey(pkg) || pkg.Digest != a.Point.Packages[key] {
			return nil, invalidBackup
		}
	}
	dir, err := os.MkdirTemp("", "bootwright-verify-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	c := s.context(a.Point.Name, a.Point.Owner, dir)
	if err = c.restoreGit(ctx, a.Git); err != nil {
		return nil, invalidBackup
	}
	if _, ok := a.Point.Selected[api.Blueprint]; !ok {
		return nil, invalidBackup
	}
	repos, err := c.repositories()
	if err != nil {
		return nil, invalidBackup
	}
	for name, hash := range a.Point.Selected {
		repo, ok := repos[name]
		if !ok || !commitID.MatchString(hash) {
			return nil, invalidBackup
		}
		if _, err = repo.Files(ctx, hash); err != nil {
			return nil, invalidBackup
		}
	}
	if op := a.State.Last; op != nil {
		if op.Plan == nil || !operationID.MatchString(op.ID) || a.State.Records == nil {
			return nil, invalidBackup
		}
		if _, err = c.Files(ctx, op.Commit); err != nil {
			return nil, invalidBackup
		}
	} else if len(a.State.Records) > 0 {
		return nil, invalidBackup
	}
	return a, nil
}

func (s Store) inspectBackup(ctx context.Context, data, pass []byte, replace bool) (*Restore, error) {
	a, err := s.verifyArchive(ctx, data, pass)
	if err != nil {
		return nil, err
	}
	result := &Restore{store: s, archive: a, digest: fmt.Sprintf("%x", sha256.Sum256(data))}
	if replace {
		active, e := s.Open(a.Point.Name)
		if e == nil {
			if active.ID != a.Point.Owner {
				return nil, errors.New("state.context-exists")
			}
			result.replacement, err = result.reviewReplacement(ctx, active)
			if err != nil {
				return nil, err
			}
			return result, nil
		}
	}
	if err = s.checkRestore(a.Point); err != nil {
		return nil, err
	}
	return result, nil
}

func (s Store) checkRestore(p Point) error {
	if err := s.CheckNew(p.Name); err != nil {
		return err
	}
	dirs, err := os.ReadDir(filepath.Join(s.Root, "contexts"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if !validName.MatchString(d.Name()) {
			continue
		}
		c, err := s.Open(d.Name())
		if err != nil {
			return err
		}
		if c.ID == p.Owner {
			return errors.New("state.context-exists")
		}
	}
	return nil
}

func (r *Restore) Activate(ctx context.Context) (Context, error) {
	if r.replacement != nil {
		return r.replace(ctx)
	}
	a, s := r.archive, r.store
	p := a.Point
	var empty Context
	parent := filepath.Join(s.Root, "contexts")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return empty, err
	}
	dir, err := os.MkdirTemp(parent, ".restore-")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(dir)
	c := s.context(p.Name, p.Owner, dir)
	if err = c.restoreGit(ctx, a.Git); err != nil {
		return empty, err
	}
	if err = s.checkRestore(p); err != nil {
		return empty, err
	}
	for key, raw := range a.Packages {
		if _, err = s.AddPackage(raw, p.Packages[key], false); err != nil {
			return empty, err
		}
	}
	manifest, err := activationManifest(p)
	if err != nil {
		return empty, err
	}
	for file, data := range map[string][]byte{"id": []byte(c.ID), "recovery": manifest, "operations.lock": nil, "records.lock": nil, "snapshot.lock": nil, "keyring.lock": nil, "keyring": a.Keyring} {
		if err = writeFile(filepath.Join(dir, file), data); err != nil {
			return empty, err
		}
	}
	if err = writeFile(c.keyPath(a.Keyring), a.Key); err != nil {
		return empty, err
	}
	if err = c.SaveHosts(a.Hosts); err != nil {
		return empty, err
	}
	if a.State.Last != nil {
		if err = c.restoreRecords(a.State); err != nil {
			return empty, err
		}
	}
	inputs, err := c.recoveryDigest(ctx)
	if err != nil {
		return empty, err
	}
	status, err := json.Marshal(BackupStatus{Point: p, SHA256: r.digest, Inputs: inputs})
	if err != nil {
		return empty, err
	}
	if err = writeFile(filepath.Join(dir, "backup"), status); err != nil {
		return empty, err
	}
	if err = ctx.Err(); err != nil {
		return empty, err
	}
	if err = syncRestoredTree(ctx, dir); err != nil {
		return empty, err
	}
	target := filepath.Join(parent, p.Name)
	if err = unix.Renameat2(unix.AT_FDCWD, dir, unix.AT_FDCWD, target, unix.RENAME_NOREPLACE); err != nil {
		return empty, err
	}
	return s.context(p.Name, p.Owner, target), syncDir(parent)
}

func activationManifest(p Point) ([]byte, error) {
	p.Activation = "activation-" + randomID()
	return json.Marshal(p)
}

var activationID = regexp.MustCompile("^activation-[0-9a-f]{32}$")

func (c Context) Recovery() (*Point, error) {
	data, err := os.ReadFile(filepath.Join(c.dir, "recovery"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var p Point
	if err != nil || json.Unmarshal(data, &p) != nil || p.Owner != c.ID || p.Name != c.Name || !pointID.MatchString(p.ID) || !activationID.MatchString(p.Activation) {
		return nil, invalidBackup
	}
	return &p, nil
}

func (c Context) FinishRecovery(p *Point) error {
	current, err := c.Recovery()
	if err != nil || p == nil || !reflect.DeepEqual(current, p) {
		return errors.New("state.recovery-required")
	}
	if err = os.Rename(filepath.Join(c.dir, "recovery"), filepath.Join(c.dir, "recovered")); err != nil {
		return err
	}
	return syncDir(c.dir)
}

func (c Context) RecordHistoryIntent(point *Point, effects []map[string]any) error {
	current, err := c.Recovery()
	if err != nil || current == nil || !reflect.DeepEqual(current, point) || len(effects) == 0 {
		return invalidBackup
	}
	data, err := json.Marshal(effects)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(c.dir, "history-"+point.ID+"-"+fmt.Sprintf("%x", sha256.Sum256(data))+".json"), data)
}
