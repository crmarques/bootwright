package workspace

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// LayerRemoval identifies all local refs, including unpublished proposals
// and history retained after an import. No server write is involved.
type LayerRemoval struct {
	Name    string   `json:"name"`
	Head    string   `json:"head"`
	Branch  string   `json:"branch"`
	Commits []string `json:"commits"`
	refs    map[string]string
}

func (c Context) InspectRemoval(ctx context.Context, name string) (LayerRemoval, error) {
	var result LayerRemoval
	if name == api.Blueprint || !validName.MatchString(name) {
		return result, errors.New("destroy.in-use")
	}
	copies, err := c.repositories()
	if err != nil {
		return result, err
	}
	copy, exists := copies[name]
	if !exists {
		return result, errors.New("local repository unavailable")
	}
	branches, err := copy.branches(ctx)
	if err != nil {
		return result, err
	}
	raw, err := copy.oid(ctx, nil, "rev-list", "--all")
	if err != nil {
		return result, err
	}
	ids := strings.Fields(raw)
	slices.Sort(ids)
	result = LayerRemoval{name, branches.Refs[branches.Branch], branches.Branch, ids, branches.Refs}
	return result, nil
}

// RemoveLayer runs with the exclusive snapshot lock. Detaching the
// directory in one rename prevents a partial tree becoming an active copy.
func (c Context) RemoveLayer(ctx context.Context, review LayerRemoval) error {
	current, err := c.InspectRemoval(ctx, review.Name)
	if err != nil {
		return err
	}
	if current.Branch != review.Branch || current.Head != review.Head || !maps.Equal(current.refs, review.refs) || !slices.Equal(current.Commits, review.Commits) {
		return Diverged
	}
	root := filepath.Join(c.dir, "layers")
	temp, err := os.MkdirTemp(root, ".new-removal-")
	if err != nil {
		return err
	}
	if err = os.Rename(filepath.Join(root, review.Name+".git"), filepath.Join(temp, "repository")); err != nil {
		return err
	}
	if err = syncDir(root); err != nil {
		return err
	}
	if err = os.RemoveAll(temp); err != nil {
		return err
	}
	return syncDir(root)
}
