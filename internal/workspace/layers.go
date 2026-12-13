package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/plan"
)

func (c Context) Head(ctx context.Context) (string, error) {
	return c.oid(ctx, nil, "rev-parse", "--verify", branch)
}

// Layer opens only the declared branch. A changed declaration cannot
// silently redirect an existing copy.
func (c Context) Layer(ctx context.Context, name, ref string) (Context, bool, error) {
	if !validName.MatchString(name) || name == "blueprint" || strings.HasPrefix(ref, "-") {
		return Context{}, false, errors.New("invalid layer or branch")
	}
	if _, err := c.git(ctx, nil, "check-ref-format", "refs/heads/"+ref); err != nil {
		return Context{}, false, errors.New("invalid branch")
	}
	c.repository = filepath.Join(c.dir, "layers", name+".git")
	if c.stage != nil {
		if seed := c.stage.layers[name]; seed != nil {
			c.repository = seed.dir
		}
	}
	_, err := os.Stat(c.repository)
	if errors.Is(err, os.ErrNotExist) {
		return c, false, nil
	}
	if err != nil {
		return Context{}, false, err
	}
	held, err := c.oid(ctx, nil, "symbolic-ref", "HEAD")
	if err != nil || held != "refs/heads/"+ref {
		return Context{}, false, errors.New("layer branch differs from active branch")
	}
	return c, true, nil
}

func (c Context) InitLayer(ctx context.Context, ref string, files []desiredstate.SourceFile, message string) (string, error) {
	final := c.repository
	parent := filepath.Dir(final)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parent, ".new-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	c.repository = dir
	if _, err = c.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch="+ref); err != nil {
		return "", err
	}
	commit, err := c.Update(ctx, "", files, message)
	if err != nil {
		return "", err
	}
	if err = syncDir(dir); err != nil {
		return "", err
	}
	if err = os.Rename(dir, final); err != nil {
		return "", err
	}
	return commit, syncDir(parent)
}

func (c Context) Log(ctx context.Context, path string, limit int) ([]string, error) {
	if limit < 1 || path != "" && !validPath(path) {
		return nil, errors.New("invalid path or limit")
	}
	args := []string{"--literal-pathspecs", "log", "--format=%H %s", "-n", strconv.Itoa(limit), "HEAD", "--"}
	if path != "" {
		args = append(args, path)
	}
	data, err := c.git(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return []string{}, nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), nil
}

// Pins captures just the copies required by this selection. An empty
// commit denotes an uncreated repository, never an unknown remote head.
func (c Context) Pins(ctx context.Context, objects []api.Object, p *plan.Plan, head string) (map[string]string, error) {
	pins := map[string]string{api.Blueprint: head}
	selected := map[string]bool{}
	for _, repo := range p.ReleaseRepositories {
		selected["GitRepository/"+repo] = true
	}
	for _, s := range p.Steps {
		selected[s.Object] = true
		// A scoped bootstrap reads the local layer before any publication
		// or adoption step is selected.
		if s.Action == "bootstrap" && s.Binding != nil {
			selected["GitRepository/"+s.Binding.RepositoryRef] = true
		}
	}
	for _, o := range objects {
		spec, ok := o.Spec.(*api.GitRepositorySpec)
		name := o.Metadata.Name
		if !ok || !selected[o.Identity()] || name == api.Blueprint {
			continue
		}
		layer, exists, err := c.Layer(ctx, name, spec.Branch)
		if err != nil {
			return nil, err
		}
		pins[name] = ""
		if exists {
			pins[name], err = layer.Head(ctx)
			if err != nil {
				return nil, err
			}
		}
	}
	return pins, nil
}

// Bundle reads only the active branch and its reachable history. Neither
// the context's repository path nor its configuration leaves the store.
func (c Context) Bundle(ctx context.Context, name string) ([]byte, error) {
	copies, err := c.repositories()
	if err != nil {
		return nil, err
	}
	copy, ok := copies[name]
	if !ok {
		return nil, errors.New("local repository unavailable")
	}
	ref, err := copy.oid(ctx, nil, "symbolic-ref", "HEAD")
	if err != nil || !strings.HasPrefix(ref, "refs/heads/") {
		return nil, errors.New("invalid local branch")
	}
	return copy.git(ctx, nil, "bundle", "create", "-", ref, "HEAD")
}
