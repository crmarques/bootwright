package plan

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
)

// RepositoryScope computes the selected consumers, their downstream effects,
// then the prerequisites of that set. A shared prerequisite alone does not
// make all of its other consumers part of this change.
func (p *Plan) RepositoryScope(b *blueprint.Admission, names []string) map[string]bool {
	if len(names) == 0 || slices.Contains(names, api.Blueprint) {
		return nil
	}
	keep := map[string]bool{}
	for _, s := range p.Steps {
		repo, isRepo := strings.CutPrefix(s.Object, "GitRepository/")
		selected := isRepo && slices.Contains(names, repo)
		bound := s.Binding != nil && s.Binding.RepositoryRef != "" && slices.Contains(names, s.Binding.RepositoryRef)
		if selected || bound || slices.ContainsFunc(s.Needs, func(id string) bool { return keep[id] }) {
			keep[s.ID] = true
		}
	}
	for i := len(p.Steps) - 1; i >= 0; i-- {
		s := p.Steps[i]
		if keep[s.ID] {
			for _, id := range s.Needs {
				keep[id] = true
			}
		}
	}
	p.Steps = slices.DeleteFunc(p.Steps, func(s Step) bool { return !keep[s.ID] })
	p.Goals = slices.DeleteFunc(p.Goals, func(id string) bool { return !keep[id] })
	repos := map[string]bool{api.Blueprint: true}
	for _, s := range p.Steps {
		if s.Binding != nil && s.Binding.RepositoryRef != "" {
			repos[s.Binding.RepositoryRef] = true
		}
		if repo, ok := strings.CutPrefix(s.Object, "GitRepository/"); ok {
			repos[repo] = true
		}
	}
	p.ReleaseRepositories = nil
	for _, binding := range b.Bindings {
		r := b.Runs[binding.ID()]
		if api.RoleOf(r.Binding.Addon.Name) == api.RoleClusterRelease && keep[r.Target.Identity()] && binding.RepositoryRef != "" {
			repos[binding.RepositoryRef] = true
			p.ReleaseRepositories = append(p.ReleaseRepositories, binding.RepositoryRef)
		}
	}
	slices.Sort(p.ReleaseRepositories)
	p.ReleaseRepositories = slices.Compact(p.ReleaseRepositories)
	return repos
}
