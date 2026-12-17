package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

var unverifiedPublication = diagnostics.ErrRecoveryIncomplete.Detail("no verified publication for this repository")

func publicationCommit(r engine.Record, selected string) (string, error) {
	if r.Action != "publish" || r.Outcome != "done" || r.Identity == "" || len(r.Receipts) != 1 {
		return "", unverifiedPublication
	}
	rc := r.Receipts[0]
	if rc.Kind != "GitBranch" || rc.Name == "" || rc.UID == "" || !commitID.MatchString(rc.Basis) || selected != "" && rc.Basis != selected {
		return "", unverifiedPublication
	}
	return rc.Basis, nil
}

// ExportPublished never follows HEAD. In particular, a locally edited
// blueprint or layer can be newer than the last protected publication.
func (c Context) ExportPublished(ctx context.Context, name string, synced bool, write func([]byte) error) (string, error) {
	if !validName.MatchString(name) {
		return "", unverifiedPublication
	}
	release, err := c.Maintenance()
	if err != nil {
		return "", err
	}
	defer release()
	state, err := c.Records()
	if err != nil {
		return "", err
	}
	point, err := c.Recovery()
	if err != nil {
		return "", err
	}
	selected := ""
	if point != nil {
		selected = point.Selected[name]
		if point.Owner != c.ID || selected == "" {
			return "", unverifiedPublication
		}
	}
	id := "GitRepository/" + name
	r := state.Records[id]
	if r.Object != id || state.OpenIntents().Any() {
		return "", unverifiedPublication
	}
	hash, err := publicationCommit(r, selected)
	if err != nil {
		return "", err
	}
	repos, err := c.repositories()
	if err != nil {
		return "", err
	}
	source, ok := repos[name]
	if !ok {
		return "", unverifiedPublication
	}
	if synced {
		status, e := source.SyncStatus()
		if e != nil || point != nil || status.LastSync.IsZero() || !commitID.MatchString(status.Confirmed) || source.FastForward(ctx, hash, status.Confirmed) != nil {
			return "", unverifiedPublication
		}
		hash = status.Confirmed
	}
	_, branch, ok := SplitPublicationReceiptName(r.Receipts[0].Name)
	if !ok || branch == "" {
		return "", unverifiedPublication
	}
	data, err := source.bundle(ctx, hash, branch)
	if err != nil {
		return "", err
	}
	if err = write(data); err != nil {
		return "", err
	}
	return hash, nil
}

func (source Context) bundle(ctx context.Context, hash, expected string) ([]byte, error) {
	if !commitID.MatchString(hash) {
		return nil, invalidBackup
	}
	branch, err := source.oid(ctx, nil, "symbolic-ref", "HEAD")
	if err != nil || branch != "refs/heads/"+expected {
		return nil, invalidBackup
	}
	dir, err := os.MkdirTemp("", "bootwright-bundle-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	scratch := source
	scratch.repository = filepath.Join(dir, "source.git")
	if err = os.Mkdir(scratch.repository, 0700); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "published.bundle")
	for _, args := range [][]string{
		{"init", "--bare", "--template=", "--initial-branch=" + strings.TrimPrefix(branch, "refs/heads/")},
		{"fetch", "--no-tags", "--no-write-fetch-head", "--", source.repository, hash},
		{"update-ref", "HEAD", hash},
		{"fsck", "--strict", "--full"},
		{"bundle", "create", file, branch},
		{"bundle", "verify", file},
	} {
		if _, err = scratch.git(ctx, nil, args...); err != nil {
			return nil, invalidBackup
		}
	}
	heads, err := scratch.git(ctx, nil, "bundle", "list-heads", file)
	if err != nil || strings.TrimSpace(string(heads)) != hash+" "+branch {
		return nil, invalidBackup
	}
	return os.ReadFile(file)
}
