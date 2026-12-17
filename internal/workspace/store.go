package workspace

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/parallel"
)

type Store struct {
	Root, Account string
	Command       string
	clientScratch string
}
type Context struct {
	Name                     string `json:"name"`
	ID                       string `json:"id"`
	dir, repository, account string
	command                  string
	stage                    *LayerStage
}

var (
	validName = regexp.MustCompile("^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$")
	ownerID   = regexp.MustCompile("^ctx-[a-f0-9]{32}$")
	commitID  = regexp.MustCompile("^[a-f0-9]{40}$")
)

func (s Store) selection() string {
	return filepath.Join(s.Root, fmt.Sprintf("selected-%x", sha256.Sum256([]byte(s.Account))))
}
func (s Store) context(name, id, dir string) Context {
	return Context{Name: name, ID: id, dir: dir, repository: filepath.Join(dir, "blueprint.git"), account: s.Account, command: s.Command}
}

func (s Store) Open(name string) (Context, error) {
	return s.open(name, false)
}

// OptionalContext permits an absent current selection. A broken selection or
// an explicit unknown name is never equivalent to running without a context.
func (s Store) OptionalContext(name string) (Context, error) {
	return s.open(name, true)
}

func (s Store) open(name string, optional bool) (Context, error) {
	selected := ""
	if name == "" {
		data, err := os.ReadFile(s.selection())
		if optional && errors.Is(err, os.ErrNotExist) {
			if _, e := os.Lstat(s.selection()); errors.Is(e, os.ErrNotExist) {
				return Context{}, nil
			}
		}
		if err != nil {
			return Context{}, errors.New("cli.no-context: select a context with context use or --context")
		}
		name, selected, _ = strings.Cut(string(data), "\n")
		if !ownerID.MatchString(selected) {
			return Context{}, errors.New("cli.no-context: select a context")
		}
	}
	if !validName.MatchString(name) {
		return Context{}, errors.New("invalid context name")
	}
	dir := filepath.Join(s.Root, "contexts", name)
	id, err := nativefs.ReadPrivate(filepath.Join(dir, "id"))
	if errors.Is(err, os.ErrNotExist) {
		return Context{}, errors.New("cli.no-context: unknown context")
	}
	if err != nil {
		return Context{}, err
	}
	if selected != "" && string(id) != selected {
		return Context{}, errors.New("cli.no-context: selected context was removed")
	}
	if !ownerID.Match(id) {
		return Context{}, errors.New("invalid context identity")
	}
	return s.context(name, string(id), dir), nil
}

func (s Store) Use(name string) error {
	c, err := s.Open(name)
	if err != nil {
		return err
	}
	return s.Select(c)
}

// Select records the exact identity, even if the name is subsequently reused.
func (s Store) Select(c Context) error {
	if c.account != s.Account || c.dir != filepath.Join(s.Root, "contexts", c.Name) || !validName.MatchString(c.Name) || !ownerID.MatchString(c.ID) {
		return errors.New("cli.unknown-context")
	}
	return writeFile(s.selection(), []byte(c.Name+"\n"+c.ID))
}

type Entry struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	Current bool   `json:"current"`
	Keyring bool   `json:"keyringReadable"`
	Head    string `json:"head,omitempty"`
}

func (s Store) List(ctx context.Context) ([]Entry, error) {
	dirs, err := os.ReadDir(filepath.Join(s.Root, "contexts"))
	if errors.Is(err, os.ErrNotExist) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	current, _ := s.Open("")
	entries := []Entry{}
	for _, d := range dirs {
		if !d.IsDir() || !validName.MatchString(d.Name()) {
			continue
		}
		entries = append(entries, Entry{Name: d.Name(), Current: d.Name() == current.Name})
	}
	err = parallel.Each(ctx, len(entries), func(ctx context.Context, i int) error {
		e := &entries[i]
		if c, err := s.Open(e.Name); err == nil {
			e.ID = c.ID
			e.Head, _ = c.oid(ctx, nil, "rev-parse", "--verify", branch)
			_, err := c.Keyring()
			e.Keyring = err == nil
		}
		return nil
	})
	return entries, err
}

func (s Store) CheckNew(name string) error {
	if !validName.MatchString(name) {
		return errors.New("invalid context name")
	}
	_, err := os.Lstat(filepath.Join(s.Root, "contexts", name))
	if err == nil {
		return errors.New("state.context-exists")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s Store) Init(ctx context.Context, name string, files []desiredstate.SourceFile) (Context, error) {
	return s.InitFolder(ctx, name, "", files)
}

func (s Store) InitFolder(ctx context.Context, name, folder string, files []desiredstate.SourceFile) (Context, error) {
	var id [16]byte
	rand.Read(id[:])
	return s.createContext(ctx, name, fmt.Sprintf("ctx-%x", id), func(c Context) error {
		if err := os.Mkdir(c.repository, 0700); err != nil {
			return err
		}
		if _, err := c.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch=main"); err != nil {
			return err
		}
		commit, err := c.Update(ctx, "", files, "Initialize blueprint")
		if err != nil {
			return err
		}
		if folder == "" {
			return nil
		}
		return c.SaveFolderBase(folder, commit)
	})
}

func (s Store) createContext(ctx context.Context, name, owner string, populate func(Context) error) (Context, error) {
	if err := s.CheckNew(name); err != nil {
		return Context{}, err
	}
	parent := filepath.Join(s.Root, "contexts")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return Context{}, err
	}
	tmp, err := os.MkdirTemp(parent, ".new-")
	if err != nil {
		return Context{}, err
	}
	defer os.RemoveAll(tmp)
	c := s.context(name, owner, tmp)
	if err = writeFile(filepath.Join(tmp, "id"), []byte(c.ID)); err != nil {
		return Context{}, err
	}
	for _, lock := range []string{"keyring", "operations", "records", "snapshot"} {
		if err = writeFile(filepath.Join(tmp, lock+".lock"), nil); err != nil {
			return Context{}, err
		}
	}
	if err = c.initKeyring(); err != nil {
		return Context{}, err
	}
	if err = populate(c); err != nil {
		return Context{}, err
	}
	if err = ctx.Err(); err != nil {
		return Context{}, err
	}
	if err = syncDir(tmp); err != nil {
		return Context{}, err
	}
	dir := filepath.Join(parent, name)
	if err = os.Rename(tmp, dir); err != nil {
		return Context{}, err
	}
	return s.context(name, c.ID, dir), syncDir(parent)
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}
