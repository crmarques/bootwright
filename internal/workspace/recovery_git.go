package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Only Git objects and validated branch names cross the archive boundary.
// Never restore Git configuration, alternates, hooks or filesystem links.
type repositoryCopy struct {
	Branch string
	Refs   map[string]string
	Pack   []byte
}

func (c Context) repositories() (map[string]Context, error) {
	copies := map[string]Context{api.Blueprint: c}
	root := filepath.Join(c.dir, "layers")
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return copies, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".git")
		if strings.HasPrefix(entry.Name(), ".new-") {
			continue
		}
		if !entry.IsDir() || !ok || !validName.MatchString(name) || name == api.Blueprint {
			return nil, invalidBackup
		}
		layer := c
		layer.repository = filepath.Join(root, entry.Name())
		copies[name] = layer
	}
	return copies, nil
}

func (c Context) branches(ctx context.Context) (repositoryCopy, error) {
	var out repositoryCopy
	head, err := c.oid(ctx, nil, "symbolic-ref", "HEAD")
	if err != nil {
		return out, err
	}
	refs, err := c.git(ctx, nil, "for-each-ref", "--format=%(refname) %(objectname)")
	if err != nil {
		return out, err
	}
	out.Branch = head
	out.Refs = map[string]string{}
	for line := range strings.Lines(string(refs)) {
		ref, hash, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if (!strings.HasPrefix(ref, "refs/heads/") && ref != proposalRef(hash) && ref != historyRef(hash) && ref != appliedRef && ref != compatibleRef) || !commitID.MatchString(hash) {
			return out, invalidBackup
		}
		out.Refs[ref] = hash
	}
	if out.Refs[head] == "" {
		return out, invalidBackup
	}
	return out, nil
}

func (c Context) snapshotGit(ctx context.Context) (map[string]repositoryCopy, error) {
	copies, err := c.repositories()
	if err != nil {
		return nil, err
	}
	result := map[string]repositoryCopy{}
	for name, repo := range copies {
		snapshot, err := repo.branches(ctx)
		if err != nil {
			return nil, err
		}
		snapshot.Pack, err = repo.git(ctx, nil, "pack-objects", "--stdout", "--all")
		if err != nil {
			return nil, err
		}
		result[name] = snapshot
	}
	return result, nil
}

func (c Context) restoreGit(ctx context.Context, copies map[string]repositoryCopy) error {
	if _, ok := copies[api.Blueprint]; !ok {
		return invalidBackup
	}
	for name, r := range copies {
		if !validName.MatchString(name) || r.Refs[r.Branch] == "" || !strings.HasPrefix(r.Branch, "refs/heads/") {
			return invalidBackup
		}
		repo := c
		if name != api.Blueprint {
			repo.repository = filepath.Join(c.dir, "layers", name+".git")
		}
		if err := os.MkdirAll(repo.repository, 0700); err != nil {
			return err
		}
		if _, err := repo.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch=main"); err != nil {
			return err
		}
		if _, err := repo.git(ctx, r.Pack, "index-pack", "--stdin", "--strict"); err != nil {
			return invalidBackup
		}
		for ref, hash := range r.Refs {
			if (!strings.HasPrefix(ref, "refs/heads/") && ref != proposalRef(hash) && ref != historyRef(hash) && ref != appliedRef && ref != compatibleRef) || !commitID.MatchString(hash) {
				return invalidBackup
			}
			if _, err := repo.git(ctx, nil, "check-ref-format", ref); err != nil {
				return invalidBackup
			}
			if _, err := repo.git(ctx, nil, "update-ref", ref, hash); err != nil {
				return invalidBackup
			}
			if _, err := repo.Files(ctx, hash); err != nil {
				return invalidBackup
			}
		}
		if _, err := repo.git(ctx, nil, "symbolic-ref", "HEAD", r.Branch); err != nil {
			return invalidBackup
		}
		if _, err := repo.git(ctx, nil, "fsck", "--strict", "--full"); err != nil {
			return invalidBackup
		}
	}
	return nil
}

// RecoveryView exposes exactly the selected commits to provider reads.
// Preserve the active heads, even if an operator has made new local edits.
// The private view contains Git objects only. Keys and records stay in c.
func (c Context) RecoveryView(ctx context.Context, point *Point) (Context, func(), error) {
	if point.Owner != c.ID || point.Name != c.Name || !commitID.MatchString(point.Selected[api.Blueprint]) {
		return c, nil, invalidBackup
	}
	copies, err := c.repositories()
	if err != nil {
		return c, nil, err
	}
	view := c
	stage := &LayerStage{layers: map[string]*layerSeed{}}
	view.stage = stage
	ok := false
	defer func() {
		if !ok {
			stage.Close()
		}
	}()
	for name, hash := range point.Selected {
		repo, exists := copies[name]
		if !exists || !commitID.MatchString(hash) {
			return c, nil, invalidBackup
		}
		head, err := repo.Head(ctx)
		if err != nil {
			return c, nil, err
		}
		if head == hash {
			continue
		}
		ref, err := repo.oid(ctx, nil, "symbolic-ref", "--short", "HEAD")
		if err != nil {
			return c, nil, err
		}
		dir, err := os.MkdirTemp("", "bootwright-recovery-")
		if err != nil {
			return c, nil, err
		}
		stage.layers[name] = &layerSeed{dir: dir}
		if name == api.Blueprint {
			view.repository = dir
		}
		scratch := repo
		scratch.repository = dir
		if _, err = scratch.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch="+ref); err != nil {
			return c, nil, err
		}
		if _, err = scratch.git(ctx, nil, "fetch", "--no-tags", "--no-write-fetch-head", "--", repo.repository, hash); err != nil {
			return c, nil, invalidBackup
		}
		if _, err = scratch.git(ctx, nil, "update-ref", "HEAD", hash); err != nil {
			return c, nil, err
		}
	}
	ok = true
	return view, stage.Close, nil
}
