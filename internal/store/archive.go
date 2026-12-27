package store

import (
	"bytes"
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/cut"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// An export is: the magic, a salt, the encrypted content, and the SHA-256 of all before it. The checksum tells a damaged
// file from a wrong passphrase. It protects from no attacker: that does the encryption, with the first two parts as
// additional data.
const (
	magic    = "Bootwright export 1\n"
	saltSize = 16
)

// archive is the content of an export, as one JSON text.
type archive struct {
	Format  int          `json:"format"`
	Name    string       `json:"name"`
	ID      string       `json:"id"`
	Objects string       `json:"objects"` // how the input repository names its objects
	States  []State      `json:"states"`  // newest first
	Commits []byte       `json:"commits"` // a bundle of Git with the tags of the states, empty without one
	Records []Record     `json:"records"`
	Ring    keyring.Ring `json:"keyring"`

	Copies  map[string]fetched `json:"copies,omitempty"`  // the copies of the platform repositories (COPIES-5)
	History []byte             `json:"history,omitempty"` // a bundle of Git with them
}

// exported remembers the last export, for ExportNote.
type exported struct {
	Format int       `json:"format"`
	Time   time.Time `json:"time"`
	Digest string    `json:"digest"`
}

// digest covers the files of records and keyring as they are on the disk.
func (c *Context) digest() (sum string, empty bool, err error) {
	names, err := filepath.Glob(c.path("records/*.json"))
	if err != nil {
		return "", false, err
	}
	hash := sha256.New()
	for _, name := range append(names, c.path("keyring")) {
		data, err := os.ReadFile(name)
		if err != nil {
			return "", false, err
		}
		fmt.Fprintf(hash, "%s %d\n", filepath.Base(name), len(data))
		hash.Write(data)
	}
	if len(names) == 0 {
		ring, err := c.Keyring()
		empty = err == nil && len(ring) == 0
	}
	return hex.EncodeToString(hash.Sum(nil)), empty, nil
}

func (c *Context) markExported() error {
	sum, _, err := c.digest()
	if err != nil {
		return err
	}
	data, err := encode(exported{format, time.Now().UTC().Truncate(time.Second), sum})
	if err != nil {
		return err
	}
	return writeFile(c.path("exported.json"), data)
}

// ExportNote gives the note `context.export-due`, or nil when the last export holds the present records and values
// (CONTEXT-18). A context that was always empty needs no export.
func (c *Context) ExportNote() *fail.Error {
	sum, empty, err := c.digest()
	var last exported
	data, readErr := readFile(c.path("exported.json"))
	if readErr == nil {
		readErr = decode(data, &last)
	}
	if err == nil && readErr == nil && last.Digest == sum || empty && errors.Is(readErr, fs.ErrNotExist) {
		return nil
	}
	e := fail.New("context.export-due", "the context %s was never exported", c.Name)
	if readErr == nil {
		e.Message = fmt.Sprintf("the context %s changed after its last export of %s", c.Name, last.Time.Format(time.RFC3339))
	}
	e.Next = "Run `bootwright export --to <file>` and store the file away from the platform."
	return e
}

// Export writes the context into one encrypted file that does not exist yet, and reads it back (CONTEXT-15).
func (w *Writer) Export(ctx context.Context, to string, passphrase []byte) error {
	if len(passphrase) == 0 {
		return fail.New("cli.usage", "an empty passphrase protects nothing")
	}
	to, err := filepath.Abs(to)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		return cmp.Or(err, error(fail.New("cli.usage", "%s exists already: name a new file", to)))
	}
	plain, err := w.pack(ctx)
	if err != nil {
		return err
	}
	defer clear(plain)
	f, err := os.CreateTemp(filepath.Dir(to), unfinished)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	cut.At("export created")
	if _, err = f.Write(seal(plain, passphrase)); err != nil {
		return err
	}
	if os.Geteuid() == 0 && w.store.User != 0 {
		// The person copies the file to another place. A medium with a simple file system knows no owners.
		if err = f.Chown(w.store.User, -1); err != nil && !errors.Is(err, unix.EPERM) && !errors.Is(err, unix.ENOTSUP) {
			return err
		}
	}
	if err = f.Sync(); err != nil {
		return err
	}
	unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED) // read from the disk and not from memory
	cut.At("export written")
	back, err := readExport(f.Name(), passphrase)
	if err == nil && !bytes.Equal(back, plain) {
		err = errors.New("it holds something else")
	}
	if err == nil {
		_, err = unpack(back)
	}
	clear(back)
	if err != nil {
		return fmt.Errorf("the export cannot be read back: %w", err)
	}
	err = unix.Renameat2(unix.AT_FDCWD, f.Name(), unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EINVAL) { // a file system without this kind of rename, such as NFS: look once more
		if _, err = os.Lstat(to); err == nil {
			err = fail.New("cli.usage", "%s exists already: name a new file", to)
		} else if errors.Is(err, fs.ErrNotExist) {
			err = os.Rename(f.Name(), to)
		}
	}
	if err != nil {
		return err
	}
	if err := syncFolder(filepath.Dir(to)); err != nil {
		return err
	}
	cut.At("export named")
	return w.markExported()
}

func (w *Writer) pack(ctx context.Context) ([]byte, error) {
	records, err := w.Records()
	if err != nil {
		return nil, err // a damaged record would only be damaged again
	}
	ring, err := w.Keyring()
	if err != nil {
		return nil, err
	}
	kept, err := w.kept(ctx)
	if err != nil {
		return nil, err
	}
	states, err := w.states(ctx, kept)
	if err != nil {
		return nil, err
	}
	a := archive{Format: format, Name: w.Name, ID: w.ID, Objects: kept.Format(), States: states, Ring: ring}
	for _, unit := range slices.Sorted(maps.Keys(records)) {
		a.Records = append(a.Records, records[unit])
	}
	if len(states) > 0 {
		var commits bytes.Buffer
		if err := kept.Bundle(ctx, &commits); err != nil {
			return nil, err
		}
		a.Commits = commits.Bytes()
	}
	if a.Copies, a.History, err = w.packCopies(ctx); err != nil {
		return nil, err
	}
	return encode(a)
}

func unpack(plain []byte) (*archive, error) {
	a := &archive{}
	if err := decode(plain, a); err != nil {
		return nil, err
	}
	if !contextName.MatchString(a.Name) || !contextID.MatchString(a.ID) || a.Ring == nil {
		return nil, errors.New("a part of it is missing")
	}
	units := map[string]bool{}
	for _, r := range a.Records {
		if err := r.check(); err != nil {
			return nil, fmt.Errorf("a record in it cannot be read: %w", err)
		}
		if r.Format != format || units[r.Unit] {
			return nil, fmt.Errorf("the record of %s in it has another format, or is there twice", r.Unit)
		}
		units[r.Unit] = true
	}
	return a, nil
}

// choose gives the state whose input the new context gets. For a rebuild that is no `incomplete` one, unless its number
// is given (CONTEXT-17). The state is empty when the export has none.
func (a *archive) choose(rebuild *Rebuild) (State, error) {
	number := 0
	if rebuild != nil {
		number = rebuild.State
	}
	if number == 0 && len(a.States) == 0 {
		return State{}, nil
	}
	if number == 0 && (rebuild == nil || a.States[0].Name != Incomplete) {
		return a.States[0], nil
	}
	var list []string
	for _, s := range a.States {
		if s.Number == number {
			return s, nil
		}
		list = append(list, fmt.Sprintf("%d %s, commit %.12s, %s", s.Number, s.Name, s.Commit, s.Time.Format(time.RFC3339)))
	}
	e := fail.New("cli.unknown", "the export has no state %d", number)
	if number == 0 {
		e = fail.New("cli.usage", "the newest state of the export is `%s`: its input was never built as a whole", Incomplete)
	}
	e.Detail = list
	e.Next = "Name the state to take with `--state <number>`."
	return State{}, e
}

func exportCipher(head, passphrase []byte) cipher.AEAD {
	key := argon2.IDKey(passphrase, head[len(magic):], 3, 64*1024, 2, 32)
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err) // only for another length of the key
	}
	c, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return c
}

func seal(plain, passphrase []byte) []byte {
	head := append([]byte(magic), make([]byte, saltSize)...)
	rand.Read(head[len(magic):])
	sealed := exportCipher(head, passphrase).Seal(bytes.Clone(head), nil, plain, head)
	sum := sha256.Sum256(sealed)
	return append(sealed, sum[:]...)
}

// readExport gives the decrypted content of an export.
func readExport(path string, passphrase []byte) ([]byte, error) {
	refuse := func(format string, args ...any) ([]byte, error) {
		return nil, fail.New("context.export-unreadable", "%s %s", path, fmt.Sprintf(format, args...))
	}
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return refuse("cannot be opened: %v", err)
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return refuse("is no regular file")
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return refuse("cannot be read: %v", err)
	}
	if kind, _, _ := strings.Cut(magic, "1"); !bytes.HasPrefix(data, []byte(kind)) {
		return refuse("is no export of Bootwright")
	}
	if !bytes.HasPrefix(data, []byte(magic)) {
		return refuse("was written by another build of Bootwright. Import it with that build")
	}
	end := len(data) - sha256.Size
	if end < len(magic)+saltSize || sha256.Sum256(data[:end]) != [sha256.Size]byte(data[end:]) {
		return refuse("is damaged: a part of it was changed or cut off. Take another copy")
	}
	head, sealed := data[:len(magic)+saltSize], data[len(magic)+saltSize:end]
	plain, err := exportCipher(head, passphrase).Open(nil, nil, sealed, head)
	if err != nil {
		return refuse("does not open with this passphrase")
	}
	return plain, nil
}

// Rebuild asks Import for a new context with the input of one state (CONTEXT-17).
type Rebuild struct {
	State    int                                 // its number, or 0 for the newest one
	Declared func(files fs.FS) ([]string, error) // the names of the values that an input declares, such as `Secret/login`
	Left     []string                            // from Import: the values that this input does not declare
}

// Import makes a context from an export. Without a rebuild it is exactly the exported one (CONTEXT-16). With one it is
// new, with only the values that the input declares and that no unit gave. When the folder of the repository does not
// exist, or has no commit, the input is checked out there. Import also gives the state.
func (s Store) Import(ctx context.Context, from, repository string, passphrase []byte, rebuild *Rebuild) (*Context, State, error) {
	plain, err := readExport(from, passphrase)
	if err != nil {
		return nil, State{}, err
	}
	defer clear(plain)
	a, err := unpack(plain)
	if err != nil {
		return nil, State{}, fail.New("context.export-unreadable", "%s cannot be used: %v", from, err)
	}
	state, err := a.choose(rebuild)
	if err != nil {
		return nil, State{}, err
	}
	if rebuild != nil {
		for _, r := range a.Records {
			a.Ring.Drop(r.Unit, r.Secrets) // the new build gives them again
		}
		a.ID, a.Records, a.Copies, a.History = newID(), nil, nil, nil
	}
	release, err := s.Exclusive(ctx)
	if err != nil {
		return nil, State{}, err
	}
	defer release()
	if err := s.checkNew(a.Name, a.ID); err != nil {
		return nil, State{}, err
	}
	var repo *git.Repo
	if _, err = os.Lstat(repository); errors.Is(err, fs.ErrNotExist) && state.Commit != "" {
		repo, err = git.Create(ctx, repository, a.Objects, s.User)
	} else {
		repo, err = git.Open(ctx, repository)
	}
	if err != nil {
		return nil, State{}, err
	}
	cut.At("repository")
	c, err := s.create(ctx, a.Name, a.ID, repo, func(c *Context) error { return c.fill(ctx, a, repo, state, rebuild) })
	return c, state, err
}

func (c *Context) fill(ctx context.Context, a *archive, repo *git.Repo, state State, rebuild *Rebuild) error {
	exportedName := "commits.git"
	if rebuild != nil {
		if _, err := git.InitKept(ctx, c.path("commits.git"), a.Objects); err != nil {
			return err
		}
		exportedName = unfinished + "commits.git"
		defer os.RemoveAll(c.path(exportedName))
	} else if err := c.checkTags(ctx, a.States, repo); err != nil {
		return err
	}
	kept, err := git.InitKept(ctx, c.path(exportedName), a.Objects)
	if err != nil {
		return err
	}
	if len(a.Commits) > 0 {
		if err := c.unbundle(ctx, kept, a.Commits); err != nil {
			return err
		}
	}
	if rebuild != nil && state.Commit != "" {
		if err := rebuild.keepDeclared(ctx, kept, state.Commit, a.Ring); err != nil {
			return err
		}
	}
	if err := c.unpackCopies(ctx, a); err != nil {
		return err
	}
	if err := checkOut(ctx, kept, repo, state.Commit, rebuild != nil); err != nil {
		return err
	}
	cut.At("checked out")
	for _, r := range a.Records {
		data, err := encode(r)
		if err == nil {
			err = writeFile(c.path("records/"+slug(r.Unit)+".json"), data)
		}
		if err != nil {
			return err
		}
	}
	if err := c.saveKeyring(a.Ring); err != nil || rebuild != nil {
		return err
	}
	return errors.Join(c.markExported(), c.syncTags(ctx, kept, repo))
}

func (c *Context) unbundle(ctx context.Context, repo *git.Repo, data []byte) error {
	bundle := c.path(unfinished + "bundle")
	if err := writeFile(bundle, data); err != nil {
		return err
	}
	return errors.Join(repo.Unbundle(ctx, bundle), os.Remove(bundle))
}

func (r *Rebuild) keepDeclared(ctx context.Context, kept *git.Repo, commit string, ring keyring.Ring) error {
	files, err := kept.Read(ctx, commit, folders...)
	if err != nil {
		return err
	}
	declared, err := r.Declared(files)
	if err != nil {
		e := fail.New(fail.Code(err), "this build of Bootwright does not accept the input of the commit %s", commit)
		e.Detail = strings.Split(err.Error(), "\n")
		e.Next = "Name another state with `--state <number>`, or import without `--rebuild`."
		return e
	}
	for _, name := range slices.Sorted(maps.Keys(ring)) {
		if !slices.Contains(declared, name) {
			delete(ring, name)
			r.Left = append(r.Left, name)
		}
	}
	return nil
}

const otherRepository = "Name the input repository of this context. Or name a folder that does not exist: then Bootwright makes the repository from the export."

// checkTags refuses a repository in which a number of these states belongs to another commit.
func (c *Context) checkTags(ctx context.Context, states []State, repo *git.Repo) error {
	tags, err := repo.Tags(ctx, c.prefix())
	for _, tag := range tags {
		for _, s := range states {
			if c.isNumber(tag, s) && tag.Commit != s.Commit {
				e := fail.New("context.repository", "%s gives the tag %s to the commit %s, and the export gives it to %s", repo.Path(), tag.Name, tag.Commit, s.Commit)
				e.Next = otherRepository
				return e
			}
		}
	}
	return err
}

// checkOut fills a repository without a commit. One with a commit must hold the input of the state, and for a rebuild
// have it checked out, because the next `apply` builds what is checked out.
func checkOut(ctx context.Context, kept, repo *git.Repo, commit string, rebuild bool) error {
	head, err := repo.Head(ctx)
	if err != nil || commit == "" || head == commit {
		return err
	}
	if head == "" {
		if err := git.Copy(ctx, kept, repo, []string{commit}, nil); err != nil {
			return err
		}
		return repo.FastForward(ctx, commit)
	}
	has, err := repo.Has(ctx, commit)
	if err != nil || has[commit] && !rebuild {
		return err
	}
	e := fail.New("context.repository", "%s does not hold the commit %s, the input of the export", repo.Path(), commit)
	e.Next = otherRepository
	if has[commit] {
		e.Message = fmt.Sprintf("%s has the commit %s checked out, and not %s, the input to build again", repo.Path(), head, commit)
		e.Next = "Check that commit out there. Or name a folder that does not exist: then Bootwright makes the repository from the export."
	}
	return e
}
