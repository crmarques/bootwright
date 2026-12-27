package store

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
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/cut"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// Store is the folder that holds every context of this controller.
type Store struct {
	Base  string // absolute
	User  int    // the account behind sudo: `context use` counts for it alone, and Import makes its repository for it
	Build string // the build of Bootwright, for the message of a tag
}

// Context is one environment. Its methods only read. Lock gives the ones that write.
type Context struct {
	Name       string
	ID         string // the owner mark of everything that this context makes begins with it
	Repository string // the folder of the input repository
	Created    time.Time

	store Store
	dir   string
}

type identity struct {
	Format     int       `json:"format"`
	Name       string    `json:"name"`
	ID         string    `json:"id"`
	Repository string    `json:"repository"`
	Created    time.Time `json:"created"`
}

var (
	contextName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	contextID   = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

func (s Store) contexts() string          { return filepath.Join(s.Base, "contexts") }
func (s Store) folder(name string) string { return filepath.Join(s.contexts(), name) }
func (s Store) selection() string         { return filepath.Join(s.Base, fmt.Sprintf("current-%d", s.User)) }

// Init makes a context for an input repository (CONTEXT-1).
func (s Store) Init(ctx context.Context, name, repository string) (*Context, error) {
	repo, err := git.Open(ctx, repository)
	if err != nil {
		return nil, err
	}
	release, err := s.Exclusive(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := s.checkNew(name, ""); err != nil {
		return nil, err
	}
	return s.create(ctx, name, newID(), repo, func(c *Context) error {
		_, err := git.InitKept(ctx, c.path("commits.git"), repo.Format())
		return err
	})
}

func newID() string {
	id := make([]byte, 16)
	rand.Read(id)
	return hex.EncodeToString(id)
}

// checkNew refuses a name that cannot be used or is there, and an id that is there.
func (s Store) checkNew(name, id string) error {
	if !contextName.MatchString(name) {
		return fail.New("cli.usage", "%q cannot be the name of a context: use 1 to 40 small letters, digits and dashes", name)
	}
	exists := func(other string) error {
		e := fail.New("context.exists", "the context %s exists on this controller", other)
		e.Next = "Choose another name, or run `bootwright context use --name " + other + "`."
		return e
	}
	if _, err := os.Lstat(s.folder(name)); err == nil {
		return exists(name)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if id == "" {
		return nil
	}
	entries, err := s.List()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Err != nil {
			return entry.Err // it can be the same context
		}
		if entry.Context.ID == id {
			return exists(entry.Context.Name)
		}
	}
	return nil
}

// create builds the folder beside its place. Its last step gives it the name, so a context is there completely or not.
func (s Store) create(ctx context.Context, name, id string, repo *git.Repo, fill func(*Context) error) (*Context, error) {
	tmp, err := os.MkdirTemp(s.contexts(), unfinished)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	c := &Context{Name: name, ID: id, Repository: repo.Path(), Created: time.Now().UTC().Truncate(time.Second), store: s, dir: tmp}
	cut.At("folder")
	about, err := encode(identity{format, c.Name, c.ID, c.Repository, c.Created})
	if err != nil {
		return nil, err
	}
	key := keyring.NewKey()
	defer clear(key)
	ring, err := keyring.Ring{}.Seal(key, id)
	if err != nil {
		return nil, err
	}
	for name, data := range map[string][]byte{"context.json": about, "key": key, "keyring": ring, "lock": nil} {
		if err := writeFile(c.path(name), data); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{"records", "logs"} {
		if err := os.Mkdir(c.path(name), 0o700); err != nil {
			return nil, err
		}
	}
	if err := fill(c); err != nil {
		return nil, err
	}
	if err := errors.Join(syncTree(tmp), ctx.Err()); err != nil {
		return nil, err
	}
	cut.At("filled")
	c.dir = s.folder(name)
	if err := unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, c.dir, unix.RENAME_NOREPLACE); err != nil {
		return nil, err
	}
	cut.At("named")
	return c, syncFolder(s.contexts())
}

// Exclusive makes the base folder and lets one command at a time add or remove a context. It waits for its turn.
func (s Store) Exclusive(ctx context.Context) (release func(), err error) {
	return s.exclusive(ctx, true)
}

// ExclusiveIfThere does the same for a command that must not make the base folder. Without it, the error is fs.ErrNotExist.
func (s Store) ExclusiveIfThere(ctx context.Context) (release func(), err error) {
	return s.exclusive(ctx, false)
}

func (s Store) exclusive(ctx context.Context, makes bool) (release func(), err error) {
	if !filepath.IsAbs(s.Base) {
		return nil, fmt.Errorf("%q is no absolute path", s.Base)
	}
	path := filepath.Join(s.Base, "lock")
	for ctx.Err() == nil {
		if makes {
			if err := os.MkdirAll(s.contexts(), 0o700); err != nil {
				return nil, err
			}
		}
		f, err := openPrivate(path, unix.O_RDWR|unix.O_CREAT)
		if makes && errors.Is(err, fs.ErrNotExist) {
			continue // the folder has just gone
		}
		if err != nil {
			return nil, err
		}
		cut.At("lock opened")
		if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
			f.Close()
			select {
			case <-ctx.Done():
			case <-time.After(50 * time.Millisecond):
			}
			continue
		}
		held, err := f.Stat()
		if now, gone := os.Lstat(path); err != nil || gone != nil || !os.SameFile(held, now) {
			f.Close() // `controller uninstall` took the folder away meanwhile, so this lock keeps nobody out
			continue
		}
		if err := removeUnfinished(s.contexts()); err != nil {
			f.Close()
			return nil, err
		}
		return func() { f.Close() }, nil
	}
	return nil, ctx.Err()
}

// Entry is one context in a list. Err says why it cannot be used, and then Context has only the name.
type Entry struct {
	Context *Context
	Current bool
	Err     error
}

// List gives every context, by name.
func (s Store) List() ([]Entry, error) {
	folders, err := os.ReadDir(s.contexts())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	current, _ := s.selected()
	var list []Entry
	for _, folder := range folders {
		if strings.HasPrefix(folder.Name(), unfinished) {
			continue
		}
		c, err := s.read(folder.Name())
		if err != nil {
			if _, gone := os.Lstat(s.folder(folder.Name())); errors.Is(gone, fs.ErrNotExist) {
				continue // another command has just deleted it
			}
			c = &Context{Name: folder.Name()}
		}
		list = append(list, Entry{c, err == nil && current == c.Name+" "+c.ID, err})
	}
	return list, nil
}

// Others gives the other contexts of this controller. One that cannot be read is an error, because nobody can say what it
// has recorded.
func (c *Context) Others() ([]*Context, error) {
	list, err := c.store.List()
	if err != nil {
		return nil, err
	}
	var others []*Context
	for _, entry := range list {
		if entry.Err != nil {
			return nil, entry.Err
		}
		if entry.Context.ID != c.ID {
			others = append(others, entry.Context)
		}
	}
	return others, nil
}

// Use lets a context be the default of this account. The choice holds the id, so it ends with the context, also when a
// new one gets the same name.
func (s Store) Use(name string) error {
	c, err := s.Open(name)
	if err != nil {
		return err
	}
	return writeFile(s.selection(), []byte(c.Name+" "+c.ID))
}

func (s Store) selected() (string, error) {
	data, err := readFile(s.selection())
	return string(data), err
}

// Open gives the context with this name, or for an empty name the one of Use.
func (s Store) Open(name string) (*Context, error) {
	id := ""
	if name == "" {
		selected, err := s.selected()
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if name, id, _ = strings.Cut(selected, " "); id == "" {
			return nil, noContext("no context is chosen")
		}
	}
	if _, err := os.Lstat(s.folder(name)); !contextName.MatchString(name) || errors.Is(err, fs.ErrNotExist) {
		if id != "" {
			return nil, noContext("the chosen context %s was deleted", name)
		}
		return nil, s.unknown(name)
	}
	c, err := s.read(name)
	if err != nil {
		return nil, err
	}
	if id != "" && c.ID != id {
		return nil, noContext("the chosen context %s was deleted, and another one has its name now", name)
	}
	return c, nil
}

func noContext(format string, args ...any) error {
	e := fail.New("cli.no-context", format, args...)
	e.Next = "Run `bootwright context use --name <name>`. For a platform of another controller, run `bootwright import`. Only for a new platform, run `bootwright context init`."
	return e
}

func (s Store) unknown(name string) error {
	e := fail.New("cli.unknown", "there is no context %q", name)
	list, _ := s.List()
	for _, entry := range list {
		e.Detail = append(e.Detail, entry.Context.Name)
	}
	return e
}

func (s Store) read(name string) (*Context, error) {
	c := &Context{store: s, dir: s.folder(name)}
	info, err := os.Lstat(c.dir)
	if err == nil && (info.Mode() != fs.ModeDir|0o700 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid()) {
		err = notPrivate("it is no private folder of this account")
	}
	if err != nil {
		return nil, damaged(c.dir, err)
	}
	data, err := readFile(c.path("context.json"))
	if _, old := os.Lstat(c.path("id")); old == nil && errors.Is(err, fs.ErrNotExist) {
		return nil, damaged(c.dir, otherFormat(0)) // of the program before the first version
	}
	var about identity
	if err == nil {
		err = decode(data, &about)
	}
	if err == nil && (about.Name != name || !contextID.MatchString(about.ID) || !filepath.IsAbs(about.Repository)) {
		err = errors.New("it does not fit this folder")
	}
	if err != nil {
		return nil, damaged(c.path("context.json"), err)
	}
	c.Name, c.ID, c.Repository, c.Created = about.Name, about.ID, about.Repository, about.Created
	return c, nil
}

func (c *Context) path(name string) string { return filepath.Join(c.dir, name) }

// Delete removes a context. It refuses when its id, or the units with a record, are not those that the CLI has shown
// (SAFETY-88), and while a record exists, unless abandon is set (CONTEXT-6). With abandon it also removes a damaged
// context. Its id is empty then when nobody can read it.
func (s Store) Delete(ctx context.Context, name, id string, units []string, abandon bool) error {
	release, err := s.Exclusive(ctx)
	if err != nil {
		return err
	}
	defer release()
	dir := s.folder(name)
	if _, err := os.Lstat(dir); !contextName.MatchString(name) || errors.Is(err, fs.ErrNotExist) {
		return s.unknown(name)
	}
	lock, err := lockFolder(dir, "context delete")
	defer unlock(lock)
	if abandon && fail.Code(err) != "context.busy" { // a lock file that is damaged or was replaced says nothing
		err = worksOn(dir, lock)
	}
	if err != nil {
		return err
	}
	c, err := s.read(name)
	if err != nil {
		c = &Context{}
	}
	var records map[string]Record
	if err == nil {
		records, err = c.Records()
	}
	if err != nil && !abandon {
		return err
	}
	now := slices.Sorted(maps.Keys(records))
	if c.ID != id || !slices.Equal(now, units) {
		return fail.New("safety.no-consent", "another command changed the context %s while the question was open: run this one again", name)
	}
	if len(now) > 0 && !abandon {
		e := fail.New("context.in-use", "the context %s has the records of %d units", name, len(now))
		e.Detail = now
		return e
	}
	// A fetch that stores its result now gets the time to end. One that hangs holds up nothing (COPIES-3).
	if held, err := holdCopies(ctx, dir, 3*time.Second); err == nil {
		defer held.Close()
	}
	gone := filepath.Join(s.contexts(), unfinished+newID())
	if err := os.Rename(dir, gone); err != nil {
		return err
	}
	cut.At("renamed")
	if err := syncFolder(s.contexts()); err != nil {
		return err
	}
	if err := os.RemoveAll(gone); err != nil {
		return os.RemoveAll(gone) // a fetch that still ran made another file there
	}
	return nil
}

// worksOn refuses while a program has a file of the context open, other than mine. A command has its lock open until it
// ends, also when somebody has removed or replaced the file (CONTEXT-5). A fetch of the copies does not count (COPIES-3).
func worksOn(dir string, mine *os.File) error {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	open, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, fd := range open {
		file, _ := os.Readlink(fd)
		if strings.HasPrefix(file, dir+"/") && !strings.HasPrefix(file, filepath.Join(dir, copiesFolder)+"/") && fd != fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), mine.Fd()) {
			e := fail.New("context.busy", "the process %s works on the context %s", strings.Split(fd, "/")[2], filepath.Base(dir))
			e.Next = "Wait for its end, then run the command again. A command that was stopped with Ctrl-Z goes on after `fg`."
			return e
		}
	}
	return nil
}
