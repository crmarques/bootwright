package cli

import (
	"io/fs"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/capture"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

func (s *session) store() store.Store {
	return store.Store{Base: s.Host.Base(), User: s.User, Build: Commit}
}

// definitions gives those of the build, and the add-ons of an input repository when there is one.
func (s *session) definitions(repository fs.FS) (*definition.Set, error) {
	return definition.Load(s.Files, repository)
}

// load reads and checks the input in a repository. The checks of the products are the first of the later stages.
func (s *session) load(repository fs.FS, products ...input.Stage) (*input.Model, error) {
	set, err := s.definitions(repository)
	if err != nil {
		return nil, err
	}
	return input.Load(repository, set, append(products, plan.Order)...)
}

// today gives the input of the commit that is checked out, after every check of `validate`, and where the programs run.
func (s *session) today() (*call.Place, capture.Input, error) {
	commit, files, err := s.context.Input(s.ctx)
	if err != nil {
		return nil, capture.Input{}, err
	}
	place, err := s.place()
	if err != nil {
		return nil, capture.Input{}, err
	}
	load := func(files fs.FS) (*input.Model, error) { return s.load(files, build.Validate(s.ctx, place)) }
	model, err := load(files)
	if err == nil {
		err = noWorkload(model)
	}
	return place, capture.Input{Commit: commit, Files: files, Model: model, Load: load}, err
}

// noWorkload refuses what no part of this program builds yet: an add-on on a ClusterGroup. It goes away with the first one
// that does.
func noWorkload(model *input.Model) error {
	for _, r := range model.Runs {
		if r.Target.Kind.Name == "ClusterGroup" {
			return fail.New("internal", "this version of Bootwright cannot build `%s` yet: only `validate` knows an add-on on a `ClusterGroup`", r.ID())
		}
	}
	return nil
}

// former gives the input of a commit that was used. It reads each one once.
func (s *session) former() plan.Old {
	known := map[string]*input.Model{}
	return func(commit string) (*input.Model, error) {
		if known[commit] == nil {
			files, err := s.context.Files(s.ctx, commit)
			if err != nil {
				return nil, err
			}
			if known[commit], err = s.load(files); err != nil {
				return nil, err
			}
		}
		return known[commit], nil
	}
}
