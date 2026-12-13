package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// LayerStage keeps the proposed commits outside every active copy. The
// branch is advanced only under the operation lock after approval.
type LayerStage struct {
	date    string
	Base    map[string]string
	Files   map[string][]string
	Pending []string
	layers  map[string]*layerSeed
}
type layerSeed struct {
	published         bool
	dir, branch, head string
	files             []desiredstate.SourceFile
}

func (s *LayerStage) Close() {
	for _, layer := range s.layers {
		os.RemoveAll(layer.dir)
	}
	s.layers = nil
}
func (c Context) StageLayers(ctx context.Context, b *blueprint.Admission, p *plan.Plan, pins map[string]string, state *engine.State) (Context, *LayerStage, error) {
	stage := &LayerStage{Base: maps.Clone(pins), Files: map[string][]string{}, layers: map[string]*layerSeed{}}
	if len(pins) < 2 {
		return c, stage, nil
	}
	entries, err := delivery.Applications(b)
	if err != nil {
		return c, nil, err
	}
	date, err := c.oid(ctx, nil, "show", "-s", "--format=%ct", pins[api.Blueprint])
	if err != nil {
		return c, nil, err
	}
	stage.date = "@" + date + " +0000"
	view := c
	view.stage = stage
	ok := false
	defer func() {
		if !ok {
			stage.Close()
		}
	}()
	// A scoped bootstrap seeds its folder without activating a child.
	// In a full plan the adoption step stages both in one pass.
	adopting := map[string]bool{}
	for _, step := range p.Steps {
		if step.Action == "adopt" {
			adopting[strings.TrimSuffix(step.ID, "/adopt")] = true
		}
	}
	recorded := func(id string) bool {
		return state.Records[id].Outcome != "" || len(state.Retired[id]) != 0
	}
	for _, o := range b.Objects {
		repo, isRepo := o.Spec.(*api.GitRepositorySpec)
		name := o.Metadata.Name
		base, selected := pins[name]
		if !isRepo || name == api.Blueprint || !selected {
			continue
		}
		layer, exists, err := c.Layer(ctx, name, repo.Branch)
		if err != nil || exists != (base != "") {
			return c, nil, Diverged
		}
		tree := map[string][]byte{}
		var files []desiredstate.SourceFile
		if exists {
			files, err = layer.Files(ctx, base)
			if err != nil {
				return c, nil, err
			}
			for _, f := range files {
				tree[f.Path()] = f.Bytes()
			}
		}
		indexed := delivery.IndexLayer(tree)
		if err = entries.CheckPaths(name, indexed); err != nil {
			return c, nil, err
		}
		additions := map[string][]byte{}
		for _, s := range p.Steps {
			if s.Binding == nil || s.Binding.RepositoryRef != name {
				continue
			}
			bootstrap := s.Action == "bootstrap" && !adopting[s.ID]
			if !bootstrap && s.Action != "adopt" && s.Action != "reconcile" {
				continue
			}
			old := recorded(s.ID)
			key := s.Binding.ID() + "/" + s.FlowStep
			entry, found := entries[key]
			if !found || entry.Repository != name {
				return c, nil, errors.New("missing child route")
			}
			_, present := tree[entry.Path]
			if !bootstrap && old && !present {
				return c, nil, errors.New("engine.invalid: recorded application missing from Git")
			}
			if s.Action == "adopt" {
				old = old || recorded(strings.TrimSuffix(s.ID, "/adopt"))
			}
			flow := b.Runs[s.Binding.ID()].Package.Flow
			n := slices.IndexFunc(flow, func(f api.Step) bool { return f.Name == s.FlowStep })
			if n < 0 {
				return c, nil, errors.New("missing package step")
			}
			candidate, prepErr := delivery.Prepare(b, *s.Binding, flow[n])
			if prepErr != nil && !errors.Is(prepErr, delivery.PendingInput) {
				return c, nil, prepErr
			}
			resolved, err := candidate.Resolve(indexed, old)
			if err != nil {
				return c, nil, err
			}
			if !resolved.Existing && prepErr != nil {
				stage.Pending = append(stage.Pending, s.ID)
				continue
			}
			if !bootstrap && !present {
				data, err := entry.YAML()
				if errors.Is(err, delivery.PendingInput) {
					stage.Pending = append(stage.Pending, s.ID)
					continue
				}
				if err != nil {
					return c, nil, err
				}
				additions[entry.Path] = data
			}
			for path, data := range resolved.Files {
				if _, exists := tree[path]; exists {
					continue
				}
				if prior, ok := additions[path]; ok && !bytes.Equal(prior, data) {
					return c, nil, errors.New("conflicting layer seeds")
				}
				additions[path] = data
			}
		}
		if len(additions) == 0 {
			continue
		}
		paths := slices.Sorted(maps.Keys(additions))
		for _, path := range paths {
			files = append(files, desiredstate.NewSourceFile(path, additions[path]))
		}
		temp, err := os.MkdirTemp("", "bootwright-layer-")
		if err != nil {
			return c, nil, err
		}
		publication := state.Records["GitRepository/"+name]
		seed := &layerSeed{dir: temp, branch: repo.Branch, files: files, published: len(publication.Receipts) > 0}
		if seed.published && !exists {
			os.RemoveAll(temp)
			return c, nil, Diverged
		}
		stage.layers[name] = seed
		stage.Files[name] = paths
		shadow := view
		shadow.repository = temp
		if _, err = shadow.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch="+repo.Branch); err != nil {
			return c, nil, err
		}
		if base != "" {
			if _, err = shadow.git(ctx, nil, "fetch", "--no-tags", "--no-write-fetch-head", "--", layer.repository, base); err != nil {
				return c, nil, err
			}
			if _, err = shadow.git(ctx, nil, "update-ref", "HEAD", base, strings.Repeat("0", 40)); err != nil {
				return c, nil, err
			}
		}
		seed.head, err = shadow.Update(ctx, base, files, seedMessage)
		if err != nil {
			return c, nil, err
		}
		pins[name] = seed.head
	}
	ok = true
	return view, stage, nil
}

const seedMessage = "Seed new GitOps steps"

func (s *LayerStage) Install(ctx context.Context, active Context) error {
	if len(s.Pending) > 0 {
		return fmt.Errorf("git.invalid: missing delivery input for %s", s.Pending[0])
	}
	for _, name := range slices.Sorted(maps.Keys(s.layers)) {
		seed := s.layers[name]
		layer, exists, err := active.Layer(ctx, name, seed.branch)
		if err != nil || exists != (s.Base[name] != "") {
			return Diverged
		}
		if seed.published {
			if err = layer.reserveCommit(ctx, s.Base[name], seed.head, seed.dir); err != nil {
				return err
			}
			continue
		}
		layer.stage = s
		var commit string
		if exists {
			commit, err = layer.Update(ctx, s.Base[name], seed.files, seedMessage)
		} else {
			commit, err = layer.InitLayer(ctx, seed.branch, seed.files, seedMessage)
		}
		if err != nil {
			return err
		}
		if commit != seed.head {
			return Diverged
		}
	}
	s.Close()
	return nil
}

// A proposal keeps an unpublished commit reachable across a lost reply.
// Only confirmed server acceptance permits changing a published branch.
func proposalRef(target string) string { return "refs/bootwright/proposals/" + target }

func (c Context) reserveCommit(ctx context.Context, base, target, dir string) error {
	if !commitID.MatchString(base) || !commitID.MatchString(target) {
		return Diverged
	}
	if _, err := c.git(ctx, nil, "fetch", "--no-tags", "--no-write-fetch-head", "--", dir, target); err != nil {
		return err
	}
	if parent, err := c.oid(ctx, nil, "rev-parse", target+"^"); err != nil || parent != base {
		return Diverged
	}
	tx := fmt.Sprintf("verify HEAD %s\nupdate %s %s\n", base, proposalRef(target), target)
	if _, err := c.git(ctx, []byte(tx), "update-ref", "--stdin"); err != nil {
		return Diverged
	}
	return nil
}

func (c Context) PublicationBase(ctx context.Context, target string) (string, error) {
	if !commitID.MatchString(target) {
		return "", Diverged
	}
	head, err := c.Head(ctx)
	if err != nil || head == target {
		return head, err
	}
	pinned, err := c.oid(ctx, nil, "rev-parse", "--verify", proposalRef(target))
	if err != nil || pinned != target {
		return "", Diverged
	}
	parent, err := c.oid(ctx, nil, "rev-parse", target+"^")
	if err != nil || head != parent {
		return "", Diverged
	}
	return head, nil
}

func (c Context) finishPublication(ctx context.Context, target string) error {
	head, err := c.PublicationBase(ctx, target)
	if err != nil || head == target {
		return err
	}
	tx := fmt.Sprintf("update HEAD %s %s\ndelete %s %s\n", target, head, proposalRef(target), target)
	if _, err := c.git(ctx, []byte(tx), "update-ref", "--stdin"); err != nil {
		return Diverged
	}
	return nil
}
