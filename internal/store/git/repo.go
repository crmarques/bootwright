package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Repo is one repository on this controller.
type Repo struct {
	path    string // absolute, without a symbolic link
	format  string // `sha1` or `sha256`
	account account
	lock    int // how a Git locks the folder of a repository of Bootwright itself, else 0
}

var objectID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// ValidID says whether a text has the form of a whole object id.
func ValidID(id string) bool { return objectID.MatchString(id) }

// Open finds the repository whose working folder is path, and its owner.
func Open(ctx context.Context, path string) (*Repo, error) {
	r := &Repo{path: path}
	real, err := filepath.Abs(path)
	if err == nil {
		real, err = filepath.EvalSymlinks(real)
	}
	if err != nil {
		return nil, r.refuse("Name the folder of a Git repository.", "this folder cannot be opened: %v", err)
	}
	r.path = real
	info, err := os.Stat(real)
	if err != nil {
		return nil, err
	}
	owner := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || strings.ContainsFunc(real, func(c rune) bool { return c < ' ' }) {
		return nil, r.refuse("Name the folder of a Git repository.", "this is no usable folder")
	}
	if r.account, err = accountOf(ctx, owner.Uid, owner.Gid); err != nil {
		return nil, err
	}
	if me := os.Geteuid(); me != 0 && me != int(owner.Uid) {
		return nil, r.refuse("Run the command as root.", "the folder belongs to %s", r.account.name)
	}
	out, err := r.line(ctx, nil, "rev-parse", "--show-object-format", "--is-bare-repository", "--is-shallow-repository")
	if err != nil {
		return nil, r.unusable(err)
	}
	facts := strings.Split(out, "\n")
	switch {
	case len(facts) != 3:
		return nil, r.refuse("", "Git gives no usable answer")
	case facts[1] != "false":
		return nil, r.refuse("Name a clone with checked out files.", "this repository has no working folder")
	case facts[2] != "false":
		return nil, r.refuse("Run `git fetch --unshallow` there.", "this clone holds only a part of the history")
	}
	r.format = facts[0]
	top, err := r.line(ctx, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, r.unusable(err)
	}
	if top != real {
		return nil, r.refuse("Name "+top+".", "this is only a part of a repository")
	}
	return r, r.checkHooks(ctx)
}

// checkHooks refuses a repository whose own settings name hooks, which Git knows from release 2.54 on. The folder of
// hooks is left out by a setting of each command, but that does not cover these.
func (r *Repo) checkHooks(ctx context.Context) error {
	names, err := r.line(ctx, nil, "config", "--name-only", "--get-regexp", `^hook\..*\.command$`)
	if isUnset(err) {
		return nil
	}
	if err != nil {
		return r.unusable(err)
	}
	return r.refuse("Move these hooks to the settings of your account, or use another clone.",
		"its settings name hooks, and Bootwright must not run them: %s", strings.Join(strings.Fields(names), ", "))
}

func (r *Repo) unusable(err error) error {
	var ended *commandError
	if !errors.As(err, &ended) {
		return err
	}
	return r.refuse("Name the folder of a Git repository. `git init` makes one.", "%v", ended)
}

// Create makes an empty repository with a working folder for the given account. The folder must not exist.
func Create(ctx context.Context, path, format string, uid int) (*Repo, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	who, err := accountOf(ctx, uint32(uid), uint32(uid))
	if err != nil {
		return nil, err
	}
	parent := &Repo{path: filepath.Dir(path), account: who}
	// It ignores an interrupt, because half a repository would refuse the next try.
	if _, err = parent.git(context.WithoutCancel(ctx), nil, "init", "--quiet", "--template=", "--initial-branch=main", "--object-format="+format, "--", path); err != nil {
		return nil, parent.refuse("", "%s cannot make a repository here: %v", who.name, err)
	}
	return Open(ctx, path)
}

// InitKept makes a repository without a working folder that belongs to Bootwright itself.
func InitKept(ctx context.Context, path, format string) (*Repo, error) {
	if err := os.Mkdir(path, 0o700); err != nil {
		return nil, err
	}
	r := &Repo{path: filepath.Dir(path), account: self()}
	if _, err := r.git(ctx, nil, "init", "--quiet", "--bare", "--template=", "--initial-branch=main", "--object-format="+format, "--", path); err != nil {
		return nil, err
	}
	return OpenKept(ctx, path)
}

// OpenKept opens what InitKept made.
func OpenKept(ctx context.Context, path string) (*Repo, error) {
	r := &Repo{path: path, account: self(), lock: unix.LOCK_SH}
	out, err := r.line(ctx, nil, "rev-parse", "--show-object-format", "--git-dir")
	if err != nil {
		return nil, err
	}
	// Without this check, Git would also take a repository around a damaged one.
	format, dir, _ := strings.Cut(out, "\n")
	if dir != "." {
		return nil, errors.New("this folder is no repository")
	}
	r.format = format
	return r, nil
}

// Recover removes the lock files that a Git left in a kept repository when it was killed, or the power went. First it
// waits for the end of each Git that still works there, or gives up (Busy). The caller holds the lock of the context, so
// no other one begins to write.
func Recover(path string) error {
	dir, err := LockFolder(path, unix.LOCK_EX)
	if err != nil {
		return err
	}
	defer dir.Close()
	return filepath.WalkDir(path, func(file string, _ fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case file == filepath.Join(path, "objects"):
			return fs.SkipDir
		case strings.HasSuffix(file, ".lock"):
			return os.Remove(file)
		}
		return nil
	})
}

func self() account {
	return account{uid: uint32(os.Geteuid()), gid: uint32(os.Getegid()), name: "bootwright", home: "/nonexistent"}
}

// Path is the real path of the folder.
func (r *Repo) Path() string { return r.path }

// Format is how this repository names its objects, for InitKept and Create.
func (r *Repo) Format() string { return r.format }

// Head gives the commit that is checked out, or an empty text before the first one.
func (r *Repo) Head(ctx context.Context) (string, error) {
	id, err := r.line(ctx, nil, "rev-parse", "--quiet", "--verify", "HEAD^{commit}")
	if err == nil {
		return id, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	// Without a commit HEAD names a branch that does not exist.
	branch, err := r.line(ctx, nil, "symbolic-ref", "HEAD")
	if err != nil {
		return "", r.unusable(err)
	}
	refs, err := r.git(ctx, nil, "for-each-ref", branch)
	if err != nil || len(refs) > 0 {
		return "", r.refuse("Run `git fsck` there.", "the checked out commit cannot be read")
	}
	return "", nil
}

// Date gives the time of a commit, as its committer wrote it.
func (r *Repo) Date(ctx context.Context, commit string) (time.Time, error) {
	if !ValidID(commit) {
		return time.Time{}, fmt.Errorf("%q names no commit", commit)
	}
	text, err := r.line(ctx, nil, "show", "--no-patch", "--format=%cI", commit+"^{commit}")
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339, text)
}

// LastChange gives the last commit up to this one that changed a file below the folders. They have the same content there.
func (r *Repo) LastChange(ctx context.Context, commit string, folders ...string) (string, error) {
	if !ValidID(commit) {
		return "", fmt.Errorf("%q names no commit", commit)
	}
	id, err := r.line(ctx, nil, append([]string{"rev-list", "--max-count=1", commit, "--"}, folders...)...)
	return cmp.Or(id, commit), err
}

// Uncommitted names every file below the folders that differs from the checked out commit, also a new one. A file that
// `git status` hides from its owner is not among them.
func (r *Repo) Uncommitted(ctx context.Context, folders ...string) ([]string, error) {
	args := []string{"status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--ignore-submodules=none", "--"}
	if ignore, err := r.setting(ctx, "core.excludesFile"); err != nil {
		return nil, err
	} else if ignore != "" {
		args = append([]string{"-c", "core.excludesFile=" + ignore}, args...)
	}
	out, err := r.git(ctx, nil, append(args, folders...)...)
	if err != nil {
		return nil, r.unusable(err)
	}
	var names []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if len(entry) > 3 {
			names = append(names, entry[3:])
		}
	}
	return names, nil
}

// setting reads one value as the owner sees it, with the settings of the account.
func (r *Repo) setting(ctx context.Context, key string) (string, error) {
	args := []string{"config", "--get", key}
	if key == "core.excludesFile" {
		args = []string{"config", "--type=path", "--get", key}
	}
	var out strings.Builder
	err := r.run(ctx, nil, &limited{w: &out, left: 4096}, args)
	if isUnset(err) {
		return "", nil
	}
	return strings.TrimSuffix(out.String(), "\n"), err
}
