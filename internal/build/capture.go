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
	"github.com/crmarques/bootwright/internal/store"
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
	t.spares = true // GROUPS-7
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

// Stopped names each group that stops now and that one of these units names, and says why (GROUPS-11).
func (b *Builder) Stopped(ctx context.Context, commit string, files fs.FS, model *input.Model, units []*plan.Unit) (stopped fail.List, err error) {
	if _, err := b.groups(ctx, &Work{Plan: &plan.Plan{Units: units}, source: &source{commit, files, model}}); err != nil {
		return nil, err
	}
	for _, group := range slices.Sorted(maps.Keys(b.roots)) {
		if why := b.roots[group].stops; why != nil {
			stopped = append(stopped, reason(group, why))
		}
	}
	return stopped, nil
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

// Branch is the content of a GitRepository that `capture` can take.
type Branch struct {
	Commit string // empty when there is nothing to take
	Files  fs.FS
	Copied *store.Copy // when this is the content of the copy on this controller
	Silent error       // why the server did not answer
	Gone   bool        // the branch, although something was pushed to it
	New    bool        // nothing was pushed yet, and the first push looks at the copy itself: no record gets this commit
	News   bool        // nobody has noted yet that the input has this commit of the copy (COPIES-9)
}

// Branch gives the branch of a GitRepository as it is on the server now, and moves the copy there (COPIES-1). The copy
// stands for a server that does not answer or has no branch. For a repository to which nothing was pushed yet it always
// counts, after one more fetch when that is possible (COPIES-7).
func (b *Builder) Branch(ctx context.Context, model *input.Model, repository *plan.Unit) (found Branch, err error) {
	t := b.try(&source{model: model}, repository)
	r, _ := b.record(t.ID)
	pushed := r.Outputs["commit"] != nil
	copied, copies, broken := t.copyOf(ctx, t.Object.Name)
	if found.New = !pushed; found.New && broken != nil {
		return found, broken
	}
	if found.New && copied.Commit == "" {
		found.New = false
		if r.Error != nil && r.Error.Code == "handover.not-empty" { // the operator can still name another project, so no copy
			found.Commit, found.Files, err = t.branch(ctx, t.Object)
		}
		return found, err
	}
	if pushed || t.asks(t.Object) {
		commit, files, goesOn, err := t.newest(ctx, t.Object, copied, copies)
		if ctx.Err() != nil || fail.Code(err) == "input.invalid" || fail.Code(err) == "git.behind" {
			return found, err
		}
		if err == nil && commit != "" && (goesOn || pushed) {
			found.Commit, found.Files = commit, files
			copied, _, _ = t.copyOf(ctx, t.Object.Name) // it has moved, but not with Check
			if found.News = commit != copied.Input && (found.New || commit == copied.Commit); found.New {
				if commit != copied.Commit {
					copied.Commit, copied.Fetched = commit, now()
				}
				found.Copied = &copied
			}
			return found, nil
		}
		found.Silent, found.Gone = err, pushed && err == nil
	}
	if copied.Commit == "" {
		return found, nil
	}
	for _, had := range []string{copied.Input, text(r.Outputs["commit"])} { // a copy that could not move is older than the input
		if had != "" {
			if follows, err := copies.Follows(ctx, copied.Commit, had); err != nil || !follows {
				return found, err
			}
		}
	}
	found.Commit, found.Copied, found.News = copied.Commit, &copied, copied.Commit != copied.Input
	found.Files, err = b.Context.CopyFiles(ctx, copied.Commit)
	return found, err
}

// Former gives the input of a commit that has a state. It reads each one once.
func (b *Builder) Former(ctx context.Context, commit string) (*input.Model, error) {
	s, err := b.former(ctx, commit)
	if err != nil {
		return nil, err
	}
	return s.model, nil
}
