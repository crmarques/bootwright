package build

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/handover"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/parallel"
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
	// One after the other, because the proxy belongs to the input of each record.
	sources, problems := make([]*origin, len(names)), make([]error, len(names))
	for i, name := range names {
		sources[i], problems[i] = b.origin(ctx, name, egress)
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
	err := t.Context.KeepCopy(ctx, copied.Name, copied.Commit, commit, from)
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

// origin is a repository on its server, with the login that only reads.
type origin struct {
	*handover.Repository
	login keyring.Value
}

// origin takes the address from the input of the record, because that of the operator can be broken now.
func (b *Builder) origin(ctx context.Context, name string, egress Egress) (*origin, error) {
	commit := b.records["GitRepository/"+name].Known.Commit
	s, err := b.former(ctx, commit)
	var object *input.Object
	if err == nil {
		if object = s.model.Object("GitRepository", name); object == nil {
			err = errors.New("it does not name this repository")
		}
	}
	if err != nil {
		e := fail.New("build.failed", "The input of the commit %.12s, with which this repository was built, cannot be used: %v.", commit, err)
		e.Next = "Use the build of Bootwright that worked with this input."
		return nil, e
	}
	if b.Calls.Proxy, b.Authority, err = egress(s.model, b.ring); err != nil {
		return nil, err
	}
	r, read, _ := (&try{Builder: b, source: s}).address(object)
	return &origin{r, read}, nil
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
		return b.Context.KeepCopy(ctx, from.Name, known, commit, repo)
	})
}
