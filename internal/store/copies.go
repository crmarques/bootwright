package store

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/cut"
	"github.com/crmarques/bootwright/internal/store/git"
)

// The copies have a folder and a lock of their own, which no other command waits for (COPIES-3). A Git server names its
// objects by SHA-1, whatever the input repository does, so they also have a repository of their own.
const (
	copiesFolder = "copies"
	copiesGit    = copiesFolder + "/repository.git" // one tag per GitRepository: the newest commit of its branch
	copiesState  = copiesFolder + "/state.json"
	copiesLock   = "lock"
	copiesWork   = copiesFolder + "/work" // what the fetches get from the servers, until it is a copy
)

// patience is how long a fetch waits for another one that stores its result. Variable only for the tests.
var patience = time.Minute

// Copy is what the controller has of the branch of a platform repository (COPIES-1).
type Copy struct {
	Name    string    // of the GitRepository, which can be gone
	Commit  string    // the newest one. Empty: no fetch was good yet, so there is no copy
	Fetched time.Time // the last good fetch
	Failed  *Failure  // why a later fetch was not good
	Input   string    // the last commit that the input has (COPIES-9). Empty: nobody knows. The copy can lack it
}

// fetched is what the repository of the copies does not say.
type fetched struct {
	Time   time.Time `json:"time,omitzero"`
	Failed *Failure  `json:"failed,omitempty"`
	Input  string    `json:"input,omitempty"`
}

type copiesFile struct {
	Format int                `json:"format"`
	Copies map[string]fetched `json:"copies"`
}

// Copies lists the copies by name, with those that no fetch could make yet.
func (c *Context) Copies(ctx context.Context) ([]Copy, error) {
	state, err := c.fetches()
	if err != nil {
		return nil, err
	}
	commits, err := c.copied(ctx)
	if err != nil {
		return nil, err
	}
	var list []Copy
	for name, commit := range commits {
		list = append(list, Copy{name, commit, state[name].Time, state[name].Failed, state[name].Input})
	}
	for name, one := range state {
		if commits[name] == "" && one.Failed != nil {
			list = append(list, Copy{Name: name, Failed: one.Failed})
		}
	}
	slices.SortFunc(list, func(a, b Copy) int { return cmp.Compare(a.Name, b.Name) })
	return list, nil
}

// CopyFiles gives the files of a commit of a copy.
func (c *Context) CopyFiles(ctx context.Context, commit string) (fs.FS, error) {
	repo, err := c.CopyRepository(ctx)
	if err == nil && repo == nil {
		err = errors.New("the context has no copies")
	}
	if err != nil {
		return nil, err
	}
	return repo.Read(ctx, commit)
}

// CopyRepository gives the repository with all copies and their history, or nil before the first one. Only KeepCopy
// changes it.
func (c *Context) CopyRepository(ctx context.Context) (*git.Repo, error) {
	if _, err := os.Lstat(c.path(copiesGit)); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	repo, err := git.OpenKept(ctx, c.path(copiesGit))
	if err != nil {
		return nil, c.damagedCopies(ctx, copiesGit, err)
	}
	return repo, nil
}

func (c *Context) copied(ctx context.Context) (map[string]string, error) {
	repo, err := c.CopyRepository(ctx)
	if repo == nil {
		return nil, err
	}
	commits, err := repo.Tagged(ctx)
	if err != nil {
		return nil, c.damagedCopies(ctx, copiesGit, err)
	}
	return commits, nil
}

func (c *Context) fetches() (map[string]fetched, error) {
	data, err := readFile(c.path(copiesState))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]fetched{}, nil
	}
	var file copiesFile
	if err == nil {
		err = decode(data, &file)
	}
	if err == nil && file.Copies == nil {
		err = errors.New("a part of it is missing")
	}
	if err != nil {
		return nil, c.damagedCopies(context.Background(), copiesState, err)
	}
	return file.Copies, nil
}

func (c *Context) damagedCopies(ctx context.Context, name string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	e := damaged(c.path(name), err)
	e.Next = cmp.Or(e.Next, fmt.Sprintf("Move %s to a safe place, then run `bootwright context fetch --context %s`: it makes the copies again from the Git servers. "+
		"Keep what you moved until that is done: when a server is lost, nothing else can have its content.", c.path(copiesFolder), c.Name))
	return e
}

// KeepCopy moves a copy to a commit of another repository, when that follows the present one (COPIES-2). was is the
// commit of the copy before the server was asked: when another fetch was faster, the newer answer stays. For the same
// commit it needs no repository, and an empty one means that the server has no branch. ours are the commits that
// Bootwright pushed or `capture` took: the input has this one when nobody else made one since the last that it has.
func (c *Context) KeepCopy(ctx context.Context, name, was, commit string, from *git.Repo, ours []string) error {
	return c.changeCopies(ctx, func(commits map[string]string, state map[string]fetched) error {
		now := commits[name]
		if commit == "" {
			return c.refuseCopy(name, now, "", state[name])
		}
		if commit != now && commit != was {
			if err := c.moveCopy(ctx, name, now, commit, from, now != was, state[name]); err != nil {
				return err
			}
		}
		one := fetched{Time: time.Now().UTC().Truncate(time.Second), Input: state[name].Input}
		after, err := c.copied(ctx)
		if err == nil && after[name] == commit { // else the copy is newer
			one.Input, err = c.newInput(ctx, one.Input, now, commit, ours)
		}
		state[name] = one
		return err
	})
}

// newInput gives the last commit that the input has, now that the copy moved from was to this commit.
func (c *Context) newInput(ctx context.Context, input, was, commit string, ours []string) (string, error) {
	repo, err := c.CopyRepository(ctx)
	if err != nil {
		return "", err
	}
	if input != "" {
		follows, err := repo.Follows(ctx, commit, input)
		if err != nil {
			return "", err
		}
		if !follows { // the copy was older than the input, so the input has all of that
			input = was
		}
	}
	since, err := repo.History(ctx, commit, input)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(since, func(one string) bool { return !slices.Contains(ours, one) }) {
		return input, nil
	}
	return commit, nil
}

// InputHas remembers that the input has the content of a commit (COPIES-9), also when the copy could not move there.
func (c *Context) InputHas(ctx context.Context, name, commit string) error {
	return c.changeCopies(ctx, func(_ map[string]string, state map[string]fetched) error {
		one := state[name]
		one.Input = commit
		state[name] = one
		return nil
	})
}

func (c *Context) moveCopy(ctx context.Context, name, now, commit string, from *git.Repo, late bool, state fetched) error {
	repo, err := c.copyRepository(ctx)
	if err != nil {
		return err
	}
	var known []string
	if now != "" {
		follows, err := from.Follows(ctx, commit, now)
		if err != nil {
			return err
		}
		if !follows && late {
			if older, err := repo.Follows(ctx, now, commit); older || err != nil {
				return err
			}
		}
		if !follows {
			return c.refuseCopy(name, now, commit, state)
		}
		known = []string{now}
	}
	if err := git.Copy(ctx, from, repo, []string{commit}, known); err != nil {
		return err
	}
	if err := repo.SetTags(ctx, map[string]string{name: commit}); err != nil {
		return err
	}
	_ = repo.Pack(ctx) // the next one does it, when this one cannot
	return nil
}

// copyRepository is CopyRepository, and makes it first.
func (c *Context) copyRepository(ctx context.Context) (*git.Repo, error) {
	if repo, err := c.CopyRepository(ctx); repo != nil || err != nil {
		return repo, err
	}
	half := c.path(copiesFolder + "/" + unfinished + "repository.git")
	if _, err := git.InitKept(ctx, half, "sha1"); err != nil {
		return nil, err
	}
	if err := syncTree(half); err != nil {
		return nil, err
	}
	if err := changeFolder(c.path(copiesFolder), func() error { return os.Rename(half, c.path(copiesGit)) }); err != nil {
		return nil, err
	}
	return c.CopyRepository(ctx)
}

// refuseCopy says why a copy stays. Only for another history it names the command that deletes the copy: when the branch
// is gone, the copy can be the last one that has the content.
func (c *Context) refuseCopy(name, now, commit string, state fetched) error {
	e := fail.New("copies.refused", "The branch does not exist on the server, or has no commit. So there is nothing to copy.")
	switch stays := fmt.Sprintf("The copy stays at the commit %.12s, which was fetched on %s.", now, state.Time.Format(time.RFC3339)); {
	case now != "" && commit != "":
		e.Message = fmt.Sprintf("The commit %.12s on the server does not follow the copy. %s", commit, stays)
		e.Next = fmt.Sprintf("Look at the repository on the server. Only when somebody changed its history on purpose, delete the copy with "+
			"`%s`, then run `bootwright context fetch --context %s`.", c.OnCopies("tag -d "+name), c.Name)
	case now != "":
		e.Message = "The branch does not exist on the server any more. " + stays
		e.Next = "Look at the repository on the server. When its content was lost there, the copy still has it."
	default:
		e.Next = "Look at the repository on the server. The next fetch takes the branch as soon as it has a commit."
	}
	e.Object = "GitRepository/" + name
	return e
}

// OnCopies gives a command of Git on the copies, for the operator.
func (c *Context) OnCopies(command string) string {
	return "sudo git --git-dir=" + c.path(copiesGit) + " " + command
}

// CopiesWork is the folder on the disk for what the fetches get from the servers.
func (c *Context) CopiesWork() string { return c.path(copiesWork) }

// KeepFailure remembers why a fetch was not good, for `status`. The copy stays as it is.
func (c *Context) KeepFailure(ctx context.Context, name string, reason Failure) error {
	return c.changeCopies(ctx, func(_ map[string]string, state map[string]fetched) error {
		one := state[name]
		one.Failed = &reason
		state[name] = one
		return nil
	})
}

// changeCopies lets one fetch at a time store its result.
func (c *Context) changeCopies(ctx context.Context, change func(commits map[string]string, state map[string]fetched) error) error {
	if err := os.Mkdir(c.path(copiesFolder), 0o700); errors.Is(err, fs.ErrNotExist) {
		return noContext("the context %s was deleted", c.Name)
	} else if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	lock, err := holdCopies(ctx, c.dir, patience)
	if errors.Is(err, fs.ErrNotExist) {
		return noContext("the context %s was deleted", c.Name)
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	if now, err := c.store.read(c.Name); err != nil {
		return err
	} else if now.ID != c.ID {
		return noContext("the context %s was deleted, and another one has its name now", c.Name)
	}
	if err := removeUnfinished(c.path(copiesFolder)); err != nil {
		return err
	}
	if err := git.Recover(c.path(copiesGit)); err != nil && !git.Busy(err) && !errors.Is(err, fs.ErrNotExist) {
		return c.damagedCopies(ctx, copiesGit, err)
	}
	commits, err := c.copied(ctx)
	if err != nil {
		return err
	}
	state, err := c.fetches()
	if err != nil {
		return err
	}
	if err := change(commits, state); err != nil {
		return err
	}
	data, err := encode(copiesFile{format, state})
	if err != nil {
		return err
	}
	cut.At("copied")
	return writeFile(c.path(copiesState), data)
}

// holdCopies waits for the lock of the copies in the folder of a context. The end of the process gives it back.
func holdCopies(ctx context.Context, dir string, wait time.Duration) (*os.File, error) {
	path := filepath.Join(dir, copiesFolder, copiesLock)
	for end := time.Now().Add(wait); ; {
		f, err := openPrivate(path, unix.O_RDWR|unix.O_CREAT)
		if err != nil {
			return nil, err
		}
		if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err == nil {
			held, heldErr := f.Stat()
			if now, err := os.Lstat(path); err == nil && heldErr == nil && os.SameFile(held, now) {
				return f, nil
			}
		}
		f.Close()
		if time.Now().After(end) {
			return nil, fmt.Errorf("another fetch keeps %s for more than %s", path, wait)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// packCopies gives the copies for an export. A fetch can move them meanwhile: each one is a commit with its history then too.
func (c *Context) packCopies(ctx context.Context) (state map[string]fetched, history []byte, err error) {
	if state, err = c.fetches(); err != nil {
		return nil, nil, err
	}
	commits, err := c.copied(ctx)
	if len(commits) == 0 || err != nil {
		return state, nil, err
	}
	repo, err := c.CopyRepository(ctx)
	if err != nil {
		return nil, nil, err
	}
	var bundle bytes.Buffer
	if err := repo.Bundle(ctx, &bundle); err != nil {
		return nil, nil, c.damagedCopies(ctx, copiesGit, err)
	}
	return state, bundle.Bytes(), nil
}

// unpackCopies writes the copies of an export into a new context.
func (c *Context) unpackCopies(ctx context.Context, a *archive) error {
	if len(a.Copies) == 0 && len(a.History) == 0 {
		return nil
	}
	if err := os.Mkdir(c.path(copiesFolder), 0o700); err != nil {
		return err
	}
	if len(a.History) > 0 {
		repo, err := c.copyRepository(ctx)
		if err != nil {
			return err
		}
		if err := c.unbundle(ctx, repo, a.History); err != nil {
			return err
		}
	}
	state := a.Copies
	if state == nil {
		state = map[string]fetched{}
	}
	data, err := encode(copiesFile{format, state})
	if err != nil {
		return err
	}
	return writeFile(c.path(copiesState), data)
}
