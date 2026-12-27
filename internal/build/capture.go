package build

import (
	"context"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store/git"
)

// This file is what the package `capture` needs. With a Builder without a Writer, nothing here changes anything
// but the copies.

// Real is what `read` found of a unit.
type Real struct {
	Answer string
	Reason *fail.Error
	Values []RealValue
}

// RealValue is the real value of one field that the implementation lists in `reads`.
type RealValue struct {
	Object *input.Object // the one of the unit, or one that only describes something for it
	Path   string
	Value  any
}

// Read reads one unit of an input. A machine whose system is silent gives no answer at all, because only a part of its
// values is known then.
func (b *Builder) Read(ctx context.Context, commit string, files fs.FS, model *input.Model, unit *plan.Unit) (*Real, error) {
	t := b.try(&source{commit, files, model}, unit)
	found, err := t.read(ctx)
	if err != nil {
		return nil, caused(ctx, err)
	}
	real := &Real{found.Answer, found.Reason, t.real(found)}
	if found.Outputs[systemAnswer] == "unknown" {
		real.Answer = "unknown"
	}
	return real, nil
}

// real gives each value that `read` found, with the object that declares it (CALLS-4).
func (t *try) real(found *call.Result) []RealValue {
	declared := asMap(found.Outputs["declared"])
	var all []RealValue
	for _, at := range slices.Sorted(maps.Keys(declared)) {
		kind, path, _ := strings.Cut(at, ".")
		if o := t.declares(kind); o != nil {
			all = append(all, RealValue{o, path, declared[at]})
		}
	}
	return all
}

// declares gives the object of a kind whose fields a `read` of this unit tells: its own one, or the one that describes
// something for it. An interface serves no kind of which a unit can have two, such as the networks of a machine.
func (t *try) declares(kind string) *input.Object {
	for _, o := range reach(t.model, t.Object) {
		if o.Kind.Name == kind && (o == t.Object || describes(o)) {
			return o
		}
	}
	return nil
}

// Resolved gives a run with its values and its folders in some files. The facts that only its running cluster gives are
// there after Read.
func (b *Builder) Resolved(files fs.FS, model *input.Model, unit *plan.Unit) *addon.Run {
	return b.try(&source{files: files, model: model}, unit).resolved(unit.Run)
}

// Branch gives the branch of a GitRepository as it is on the server now, and moves the copy there (COPIES-1). The commit
// is empty when there is none.
func (b *Builder) Branch(ctx context.Context, model *input.Model, repository *plan.Unit) (commit string, files fs.FS, err error) {
	t := b.try(&source{model: model}, repository)
	if r, _ := b.record(t.ID); b.Check || len(Pushed(r)) == 0 { // the operator can still name another project
		return t.branch(ctx, t.Object)
	}
	remote, done, err := t.remote(t.Object)
	if err != nil {
		return "", nil, err
	}
	defer done()
	copied, copies, _ := t.copyOf(ctx, t.Object.Name) // when it cannot be read, keepCopy says why
	return remote.Look(ctx, copies, func(commit string, from *git.Repo) { t.keepCopy(ctx, copied, commit, from) })
}

// Former gives the input of a commit that has a state. It reads each one once.
func (b *Builder) Former(ctx context.Context, commit string) (*input.Model, error) {
	s, err := b.former(ctx, commit)
	if err != nil {
		return nil, err
	}
	return s.model, nil
}
