package build

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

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
	login, folder, remove, err := b.room(password)
	if err != nil {
		return err
	}
	defer remove()
	from.Read, from.Folder = handover.Login{User: user, File: login}, folder
	kept, err := b.Context.CopyRepository(ctx)
	if err != nil {
		return err
	}
	return from.Fetch(ctx, kept, known, func(commit string, repo *git.Repo) error {
		return b.Context.KeepCopy(ctx, from.Name, known, commit, repo)
	})
}

// room makes the two folders of a fetch: in memory for the login, and on the disk for what comes from the server, because
// nobody watches how much that is. They look like those of a call (call.Place.CleanUp). While this process has the lock,
// a command that begins leaves them alone. After a kill, the next command removes the login, and the next fetch the rest.
func (b *Builder) room(password []byte) (login, folder string, remove func(), err error) {
	if err := os.MkdirAll(b.Calls.Private, 0o700); err != nil {
		return "", "", nil, err
	}
	for {
		random := make([]byte, 8)
		rand.Read(random)
		id := hex.EncodeToString(random)
		private := filepath.Join(b.Calls.Private, id)
		if err := os.Mkdir(private, 0o700); err != nil {
			return "", "", nil, err
		}
		lock, err := git.LockFolder(private, unix.LOCK_EX)
		if errors.Is(err, fs.ErrNotExist) {
			continue // another command has just cleaned up
		}
		if err != nil {
			return "", "", nil, errors.Join(err, os.Remove(private))
		}
		held, err := lock.Stat()
		if now, gone := os.Stat(private); err != nil || gone != nil || !os.SameFile(held, now) {
			lock.Close()
			continue
		}
		login, folder = filepath.Join(private, "read"), filepath.Join(b.Calls.Large, id)
		remove = func() { os.RemoveAll(folder); os.RemoveAll(private); lock.Close() }
		// One after the other: the folder of a context that was deleted must not come back.
		for _, path := range []string{filepath.Dir(b.Calls.Large), b.Calls.Large, folder} {
			if err = os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
				remove()
				return "", "", nil, err
			}
		}
		if err := os.WriteFile(login, password, 0o600); err != nil {
			remove()
			return "", "", nil, err
		}
		return login, folder, remove, nil
	}
}
