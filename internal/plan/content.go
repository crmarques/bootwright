package plan

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
)

// PinContent reads the exact local layer commits captured for this plan.
// A missing layer may need a first seed. A missing previously used folder
// requires repair in Git. No checkout, rendering or publication happens here.
func (p *Plan) PinContent(b *blueprint.Admission, commits map[string]string, read func(string, string) ([]desiredstate.SourceFile, error), recorded func(string) bool) error {
	entries, err := delivery.Applications(b)
	if err != nil {
		return err
	}
	trees := map[string]delivery.Layer{}
	for _, repo := range slices.Sorted(maps.Keys(commits)) {
		commit := commits[repo]
		if repo == api.Blueprint || commit == "" {
			continue
		}
		files, err := read(repo, commit)
		if err != nil {
			return err
		}
		tree := make(map[string][]byte, len(files))
		for _, f := range files {
			if _, exists := tree[f.Path()]; exists {
				return errors.New("git.invalid: duplicate layer path")
			}
			tree[f.Path()] = f.Bytes()
		}
		trees[repo] = delivery.IndexLayer(tree)
		if err = entries.CheckPaths(repo, trees[repo]); err != nil {
			return err
		}
	}
	routes := map[string]string{}
	for _, o := range b.Objects {
		if spec, ok := o.Spec.(*api.GitOpsBindingSpec); ok {
			routes[o.Identity()] = spec.RepositoryRef
		}
	}
	// Commit the new requests only after every repository and child checks out.
	// Content pointers are replaced whole, never modified through the copy.
	steps := slices.Clone(p.Steps)
	for i := range steps {
		s := &steps[i]
		if s.Action == "activate" || s.Action == "authorize" {
			repo := routes[s.Object]
			if repo == "" || b.GitOpsBindingID(s.Target, repo) != s.Object {
				return errors.New("engine.invalid: missing admitted route")
			}
			commit, ok := commits[repo]
			if !ok {
				return fmt.Errorf("git.invalid: missing repository pin for %s", repo)
			}
			s.Request = fmt.Sprintf("%x", sha256.Sum256([]byte(s.Request+"\x00"+commit)))
		}
		if s.Action == "publish" || s.Action == "stage" {
			commit, ok := commits[strings.TrimPrefix(s.Object, "GitRepository/")]
			if !ok {
				return errors.New("git.invalid: missing publication pin")
			}
			s.Request = fmt.Sprintf("%x", sha256.Sum256([]byte(s.Request+"\x00"+commit)))
		}
		if s.Candidate == nil || s.Binding == nil || s.Binding.RepositoryRef == "" || s.Action == "k8s" {
			continue
		}
		repo := s.Binding.RepositoryRef
		commit, ok := commits[repo]
		if !ok {
			return fmt.Errorf("git.invalid: missing repository pin for %s", repo)
		}
		tree := trees[repo]
		if s.Action == "reconcile" || s.Action == "adopt" {
			entry, ok := entries[s.Binding.ID()+"/"+s.FlowStep]
			if !ok {
				return errors.New("engine.invalid: missing child route")
			}
			s.Application, err = pinApplication(entry, tree, recorded(s.ID))
			if err != nil {
				return fmt.Errorf("%s: %w", s.ID, err)
			}
			s.Request = fmt.Sprintf("%x", sha256.Sum256([]byte(s.Request+"\x00"+s.Application.Digest)))
		}
		if commit == "" {
			if recorded(s.ID) {
				return fmt.Errorf("git.invalid: recorded step %s has no layer", s.ID)
			}
			continue
		}
		flow := b.Runs[s.Binding.ID()].Package.Flow
		idx := slices.IndexFunc(flow, func(f api.Step) bool { return f.Name == s.FlowStep })
		if idx < 0 {
			return errors.New("missing package step")
		}
		first, err := delivery.Prepare(b, *s.Binding, flow[idx])
		if err != nil && !errors.Is(err, delivery.PendingInput) {
			return err
		}
		selected, err := first.Resolve(tree, recorded(s.ID))
		if err != nil {
			return fmt.Errorf("%s: %w", s.ID, err)
		}
		if !selected.Existing && s.Candidate.Pending {
			continue
		}
		digest, err := selected.Digest()
		if err != nil {
			return err
		}
		s.Candidate = &Content{Path: selected.Path, Renderer: selected.Renderer, Digest: digest, Existing: selected.Existing,
			Edited: selected.Existing && s.Candidate.Digest != "" && s.Candidate.Digest != digest}
		s.Request = fmt.Sprintf("%x", sha256.Sum256([]byte(s.Request+"\x00"+commit+"\x00"+digest)))
	}
	p.Steps = steps
	return nil
}

func pinApplication(entry delivery.Entry, tree delivery.Layer, recorded bool) (*Content, error) {
	c := &Content{Path: entry.Path, Renderer: "application"}
	first, err := entry.YAML()
	data, exists := tree.Lookup(entry.Path)
	if !exists && recorded {
		return nil, errors.New("engine.invalid: recorded application missing from Git")
	}
	if errors.Is(err, delivery.PendingInput) {
		c.Pending = true
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if exists {
		c.Existing = true
		c.Edited = !bytes.Equal(first, data)
	} else {
		data = first
	}
	c.Digest = fmt.Sprintf("%x", sha256.Sum256(data))
	return c, nil
}
