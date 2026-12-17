package cli

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

// A candidate blueprint determines which branches exist. Resolve every
// object ID in its own copy before checking the combined graph.
func (c *command) checkRepositories(ctx context.Context) error {
	candidates := c.candidateCommits
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if err = active.RequireActive(); err != nil {
		return err
	}
	c.context = active.Name
	var result copyCheck
	err = checkCopies(ctx, c.Store, active, candidates, c.name, c.selector, &result)
	if err == nil || strings.HasPrefix(err.Error(), "compatibility.") {
		c.result = result
		c.finished = err != nil
	}
	return err
}

type copyCheck struct {
	plan    *plan.Plan
	initial bool
	Commits map[string]string    `json:"commits"`
	Sources map[string]string    `json:"sources"`
	Checks  providers.CopyReport `json:"checks"`
}

func checkCopies(ctx context.Context, store workspace.Store, active workspace.Context, candidates map[string]string, selected, selector string, result *copyCheck) error {
	var err error
	commits, sources := map[string]string{}, map[string]string{}
	trees := map[string][]desiredstate.SourceFile{}
	var mu sync.Mutex
	read := func(ctx context.Context, name string, copy workspace.Context, exists bool) error {
		var err error
		id := candidates[name]
		source := "candidate"
		if id == "" {
			if !exists {
				mu.Lock()
				defer mu.Unlock()
				sources[name] = "absent"
				commits[name] = ""
				return nil
			}
			id, err = copy.Head(ctx)
			if err != nil {
				return err
			}
			source = "local"
		} else if !exists {
			return invalid("candidate copy unavailable")
		}
		files, e := copy.Files(ctx, id)
		if e != nil {
			if source == "candidate" && ctx.Err() == nil {
				return invalid("expected a full, available commit for " + name)
			}
			return e
		}
		mu.Lock()
		defer mu.Unlock()
		commits[name], sources[name], trees[name] = id, source, files
		return nil
	}
	if err = read(ctx, api.Blueprint, active, true); err != nil {
		return err
	}
	result.Commits, result.Sources = commits, sources
	fail := func(reason string) error {

		return errors.New("compatibility.not-compatible: " + reason)
	}
	packages, err := store.PackagesContext(ctx)
	if err != nil {
		return err
	}
	b, err := blueprint.Resolve(ctx, trees[api.Blueprint], packages)
	if err != nil {
		return fail("blueprint or package admission failed")
	}
	if selector != "" {
		names, err := labelNames(b.Objects, api.GitRepository, selector, true)
		if err != nil {
			return err
		}
		if len(names) == 0 {
			*result = copyCheck{Commits: map[string]string{}, Sources: map[string]string{}}
			return nil
		}
		selected = strings.Join(names, ",")
	}
	p, err := plan.Build(b, nil, false)
	if err != nil {
		return fail("cannot resolve rebuild dependencies")
	}
	var scope map[string]bool
	if selected != "" && candidates[api.Blueprint] == "" {
		names := append(strings.Split(selected, ","), slices.Sorted(maps.Keys(candidates))...)
		scope = p.RepositoryScope(b, names)
	}
	var layers []api.Object
	for _, o := range b.Objects {
		_, ok := o.Spec.(*api.GitRepositorySpec)
		name := o.Metadata.Name
		if !ok || name == api.Blueprint || scope != nil && !scope[name] {
			continue
		}
		layers = append(layers, o)
	}
	err = parallel.Each(ctx, len(layers), func(ctx context.Context, i int) error {
		name := layers[i].Metadata.Name
		layer, exists, e := active.Layer(ctx, name, layers[i].Spec.(*api.GitRepositorySpec).Branch)
		if e != nil {
			return fail("cannot resolve local branch for " + name)
		}
		return read(ctx, name, layer, exists)
	})
	if err != nil {
		return err
	}
	requested := slices.Sorted(maps.Keys(candidates))
	if selected != "" {
		requested = append(requested, strings.Split(selected, ",")...)
	}
	for _, name := range requested {
		if _, ok := commits[name]; !ok {
			return invalid("unknown repository")
		}
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	err = p.PinContent(b, commits, func(repo, commit string) ([]desiredstate.SourceFile, error) {
		if commits[repo] != commit {
			return nil, errors.New("commit mismatch")
		}
		return trees[repo], nil
	}, func(id string) bool { return state.Records[id].Outcome != "" || len(state.Retired[id]) != 0 })
	if err != nil {
		return fail(err.Error())
	}
	result.plan = p
	report, err := providers.CheckCopies(ctx, store, active, b, p, commits, len(candidates) == 0)
	if err != nil {
		return err
	}
	result.Checks = report
	result.initial = len(candidates) == 0 && state.Last == nil && len(state.Records) == 0
	if len(report.Failures) > 0 {
		return fail("rebuild prerequisites could not be verified")
	}
	return nil
}
