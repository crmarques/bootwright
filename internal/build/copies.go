package build

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/handover"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// Egress gives the proxy of the controller as an input names it, and the authority of one that opens TLS.
type Egress func(*input.Model, keyring.Ring) (call.Proxy, []byte, error)

// FetchCopies brings the copy of each platform repository up to date that something was pushed to (COPIES-1). It needs no
// Writer, waits for no other command and changes only the copies (COPIES-3). A repository that gives nothing new to keep
// is a note, and the context remembers the reason.
func (b *Builder) FetchCopies(ctx context.Context, egress Egress) (notes []*fail.Error, err error) {
	copies, err := b.Context.Copies(ctx)
	if err != nil {
		return nil, err
	}
	var hide call.Redactor
	for _, value := range b.ring {
		for _, part := range private(value) {
			hide.Add(part)
		}
	}
	var names []string
	for _, unit := range slices.Sorted(maps.Keys(b.records)) {
		if name, is := strings.CutPrefix(unit, "GitRepository/"); is && len(Pushed(b.records[unit])) > 0 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	sources, problems := make([]*origin, len(names)), make([]error, len(names))
	blocked := b.wayOut(ctx, egress)
	for i, name := range names {
		if problems[i] = blocked; blocked == nil {
			sources[i], problems[i] = b.origin(ctx, name)
		}
	}
	found := make([]*fail.Error, len(names))
	err = parallel.Each(ctx, len(names), func(ctx context.Context, i int) error {
		name, known := names[i], ""
		if at := slices.IndexFunc(copies, func(one store.Copy) bool { return one.Name == name }); at >= 0 {
			known = copies[at].Commit
		}
		err := problems[i]
		if err == nil {
			err = b.fetch(ctx, sources[i], known)
		}
		if err == nil || ctx.Err() != nil {
			return ctx.Err()
		}
		e := reason("GitRepository/"+name, err)
		e.Message, e.Next = hide.Text(e.Message), hide.Text(e.Next)
		e.Detail = e.Detail[max(0, len(e.Detail)-20):] // a server can send any amount of text
		for i, line := range e.Detail {
			e.Detail[i] = fmt.Sprintf("%.300s", hide.Text(line))
		}
		found[i] = e
		return b.Context.KeepFailure(ctx, name, store.Failure{Code: e.Code, Message: e.Message, Detail: e.Detail})
	})
	return slices.DeleteFunc(found, func(e *fail.Error) bool { return e == nil }), caused(ctx, err)
}

// copyOf gives the copy of a repository, and the repository of all copies, which is nil before the first one.
func (b *Builder) copyOf(ctx context.Context, name string) (store.Copy, *git.Repo, error) {
	copied := store.Copy{Name: name}
	list, err := b.Context.Copies(ctx)
	if err != nil {
		return copied, nil, err
	}
	if at := slices.IndexFunc(list, func(one store.Copy) bool { return one.Name == name }); at >= 0 {
		copied = list[at]
	}
	copies, err := b.Context.CopyRepository(ctx)
	return copied, copies, err
}

// keepCopy moves a copy to the commit that was just read from the server (COPIES-1). Nothing needs the copy as long as the
// server is there, so a failure is only a note.
func (t *try) keepCopy(ctx context.Context, copied store.Copy, commit string, from *git.Repo) {
	r, _ := t.record("GitRepository/" + copied.Name)
	err := t.Context.KeepCopy(ctx, copied.Name, copied.Commit, commit, from, Pushed(r))
	if err == nil || ctx.Err() != nil {
		return
	}
	e := reason("GitRepository/"+copied.Name, err)
	if e.Code == "internal" {
		e.Message = "Its copy on this controller stays as it is: " + e.Message
		e.Next = "Remove the cause, then run `bootwright context fetch --context " + t.Context.Name + "`."
	}
	t.note(e)
}

// stale looks at each repository that the units with work to do use. When one is new and `gitops-repos/` is older than its
// copy, nothing at all is built (COPIES-8). A branch that somebody else moved only stops the runs of it (GIT-89).
func (b *Builder) stale(ctx context.Context, w *Work) (problems, notes fail.List) {
	all := w.source.model.Objects("GitRepository")
	found, isNew := make([]fail.List, len(all)), make([]bool, len(all))
	_ = parallel.Each(ctx, len(all), func(ctx context.Context, i int) error {
		var users []string
		for _, u := range w.Units {
			if u.Action != plan.Skip && u.Run != nil && plan.Repository(w.source.model, u.Run) == all[i] {
				users = append(users, u.ID)
			}
		}
		t := b.try(w.source, plan.Find(w.source.model, all[i].ID()))
		r, _ := b.record(t.ID)
		if isNew[i] = r.Outputs["commit"] == nil; isNew[i] {
			if users != nil || slices.ContainsFunc(w.Units, func(u *plan.Unit) bool { return u.ID == t.ID && u.Action != plan.Skip }) {
				found[i] = about(t.ID, t.older(ctx, t.Object))
			}
		} else if users != nil {
			err := t.behind(ctx, t.Object)
			for _, user := range users {
				found[i] = append(found[i], about(user, err)...)
			}
		}
		return nil
	})
	for i := range all {
		if isNew[i] {
			problems = append(problems, found[i]...)
		} else {
			notes = append(notes, found[i]...)
		}
	}
	return problems, notes
}

// behind refuses to use a repository while the branch is one that somebody else moved: `gitops-repos/` no longer says what
// the platform has (GIT-89). The copy takes the place of a branch that nobody can read.
func (t *try) behind(ctx context.Context, o *input.Object) error {
	r, _ := t.record(o.ID())
	if r.Outputs["commit"] == nil { // nothing was pushed yet
		return t.older(ctx, o)
	}
	copied, copies, broken := t.copyOf(ctx, o.Name) // first, so that a fetch in between does not make the server look old
	commit, _, err := t.branch(ctx, o)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil || commit == "" {
		if t.instead(o, copied, err); broken != nil || copied.Commit == "" {
			return broken
		}
		commit = copied.Commit
	} else if err := t.restored(ctx, o, copied, copies, commit); err != nil {
		return err
	}
	if slices.Contains(Pushed(r), commit) {
		return nil
	}
	return captureFirst(o, "Somebody else moved the branch of %s since Bootwright pushed to it.", o.ID())
}

// older refuses to make a repository again from a folder that is not the content of its copy: the build would take back
// what people changed in Git (COPIES-8). A copy that has a commit of this record is no copy of an earlier life.
func (t *try) older(ctx context.Context, o *input.Object) error {
	r, _ := t.record(o.ID())
	if r.Outputs["commit"] != nil {
		return nil
	}
	copied, _, err := t.copyOf(ctx, o.Name)
	if err != nil || copied.Commit == "" || slices.Contains(Pushed(r), copied.Commit) {
		return err
	}
	files, err := t.Context.CopyFiles(ctx, copied.Commit)
	if err != nil {
		return err
	}
	changes, err := handover.Changes(t.repositoryFolder(o), files)
	if err != nil || len(changes) == 0 {
		return err
	}
	return captureFirst(o, "`gitops-repos/%s/` is not the content of the copy that was fetched on %s: %d files differ, such as `%s`. A build would take back what people changed in Git.",
		o.Name, copied.Fetched.Format(time.RFC3339), len(changes), changes[0].Path)
}

// instead notes that the copy takes the place of a branch. Without a reason, the server answers and has no branch.
func (t *try) instead(o *input.Object, copied store.Copy, why error) {
	e := fail.New("copies.refused", "The branch does not exist on the server any more.")
	e.Object, e.Next = o.ID(), "Look at the repository on the server. When its content was lost there, the next push brings the copy back."
	if why != nil {
		e = reason(o.ID(), why)
	}
	if copied.Commit != "" {
		e.Message += " So the copy of " + copied.Fetched.Format(time.RFC3339) + " takes the place of the branch."
	}
	t.note(e)
}

// restored refuses a branch that is older than the copy (GIT-89, GIT-91). Nobody but a person knows which one is right.
func (t *try) restored(ctx context.Context, o *input.Object, copied store.Copy, copies *git.Repo, commit string) error {
	if copied.Commit == "" || commit == "" || commit == copied.Commit {
		return nil
	}
	if older, err := copies.Follows(ctx, copied.Commit, commit); !older {
		return err
	}
	r, _, _ := t.address(o)
	e := fail.New("git.behind", "The branch of %s is at the commit %.12s. The copy of %s has newer ones, up to %.12s. So the server was restored from a backup, or somebody took them away.",
		o.ID(), commit, copied.Fetched.Format(time.RFC3339), copied.Commit)
	e.Next = fmt.Sprintf("When the copy is right, push it with your own login: `%s`. When the server is right, delete the copy: `%s`. Then run the command again.",
		t.Context.OnCopies("push "+r.URL+" refs/tags/"+o.Name+":refs/heads/"+r.Branch), t.Context.OnCopies("tag -d "+o.Name))
	return e
}

// lastFetch moves the copy of a repository that goes (GIT-97). It gives why the server can have something that the copy lacks.
func (t *try) lastFetch(ctx context.Context, o *input.Object) error {
	copied, copies, err := t.copyOf(ctx, o.Name)
	if err != nil {
		return err
	}
	r, _ := t.record(o.ID())
	var stays error
	_, _, err = t.fetched(ctx, o, copies, func(commit string, from *git.Repo) {
		if fail.Code(t.restored(ctx, o, copied, copies, commit)) != "git.behind" { // else the copy has more
			stays = t.Context.KeepCopy(ctx, o.Name, copied.Commit, commit, from, Pushed(r))
		}
	})
	return cmp.Or(err, stays)
}

func captureFirst(o *input.Object, format string, args ...any) error {
	e := fail.New("git.behind", format, args...)
	e.Next = "Run `bootwright capture --name " + o.ID() + "`, then `apply` again."
	return e
}

// origin is a repository on its server, with the login that only reads.
type origin struct {
	*handover.Repository
	login keyring.Value
}

// wayOut takes the proxy from the input of the last `apply` or `capture` (NETWORKS-42): it can be newer than a repository.
func (b *Builder) wayOut(ctx context.Context, egress Egress) error {
	states, err := b.Context.States(ctx)
	if err != nil {
		return err
	}
	if len(states) == 0 {
		return errors.New("the context has a record, but no state")
	}
	s, err := b.former(ctx, states[0].Commit)
	if err != nil {
		return unusable(states[0].Commit, "of the last `apply` or `capture`", err)
	}
	b.Calls.Proxy, b.Authority, err = egress(s.model, b.ring)
	return err
}

// origin takes the address from the input of the record, because that of the operator can be broken now.
func (b *Builder) origin(ctx context.Context, name string) (*origin, error) {
	commit := b.records["GitRepository/"+name].Known.Commit
	s, err := b.former(ctx, commit)
	var object *input.Object
	if err == nil {
		if object = s.model.Object("GitRepository", name); object == nil {
			err = errors.New("it does not name this repository")
		}
	}
	if err != nil {
		return nil, unusable(commit, "with which this repository was built", err)
	}
	r, read, _ := (&try{Builder: b, source: s}).address(object)
	return &origin{r, read}, nil
}

func unusable(commit, what string, err error) error {
	e := fail.New("build.failed", "The input of the commit %.12s, %s, cannot be used: %v.", commit, what, err)
	e.Next = "Use the build of Bootwright that worked with this input."
	return e
}

func (b *Builder) fetch(ctx context.Context, from *origin, known string) error {
	user, password := userOf(from.login)
	if len(password) == 0 {
		return fail.New("secrets.value-missing", "The keyring has no login that reads this repository.")
	}
	private, large, remove, err := b.Calls.Room()
	if err != nil {
		return err
	}
	defer remove()
	from.Read, from.Folder = handover.Login{User: user, File: filepath.Join(private, "read")}, large
	if err := os.WriteFile(from.Read.File, password, 0o600); err != nil {
		return err
	}
	kept, err := b.Context.CopyRepository(ctx)
	if err != nil {
		return err
	}
	return from.Fetch(ctx, kept, known, func(commit string, repo *git.Repo) error {
		return b.Context.KeepCopy(ctx, from.Name, known, commit, repo, Pushed(b.records["GitRepository/"+from.Name]))
	})
}
