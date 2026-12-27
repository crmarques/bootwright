package handover

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/store/git"
)

// Push says what a repository gets.
type Push struct {
	Context string
	Commit  string                       // of the input
	Date    time.Time                    // of this commit
	Runs    []string                     // that get their content now, and that need this repository
	Base    fs.FS                        // `gitops-repos/<name>/`, or nil
	Parts   map[string]map[string][]byte // per folder or file, what it holds, by path in the repository
	Known   []string                     // each commit that the record has: announced, pushed or captured
	// Announce returns when the commit is in the record.
	Announce func(commit string) error
	// Older refuses a branch that is older than the copy (GIT-91). It may be nil.
	Older func(ctx context.Context, head string) error

	// What the controller has of the branch (COPIES-1). A server without the branch gets it back (COPIES-10).
	Copy   string    // the newest commit, or empty
	Copies *git.Repo // the repository of all copies, or nil: Git borrows from it
	NoCopy error     // why nobody can say whether there is a copy: then only a branch that exists gets a push
	// Keep gets what the read login found at the end, for the copy (COPIES-1). It may be nil. The repository goes after it.
	Keep func(commit string, from *git.Repo)
}

// Parts gives the folders that a run has in its repository, with their files.
func Parts(run *addon.Run) (map[string]map[string][]byte, error) {
	parts := map[string]map[string][]byte{}
	for _, s := range run.InGit() {
		files, err := run.Files(s, nil)
		if err != nil {
			return nil, err
		}
		for _, folder := range run.Folders(s) {
			part := map[string][]byte{}
			for name, data := range files {
				if within(name, folder) {
					part[name] = data
				}
			}
			parts[folder] = part
		}
	}
	return parts, nil
}

func within(name, folder string) bool { return name == folder || strings.HasPrefix(name, folder+"/") }

// file is one file of a branch.
type file struct {
	data       []byte
	executable bool
}

func filesOf(from fs.FS) (map[string]file, error) {
	files := map[string]file{}
	if from == nil {
		return files, nil
	}
	err := fs.WalkDir(from, ".", func(name string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && name == "." {
			return nil
		}
		if err != nil || entry.IsDir() {
			return err
		}
		about, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := fs.ReadFile(from, name)
		files[name] = file{data, about.Mode()&0o100 != 0}
		return err
	})
	return files, err
}

func (f file) same(other file) bool {
	return f.executable == other.executable && bytes.Equal(f.data, other.data)
}

// pushing lets one push after the other go. The engine files of all clusters go to one branch.
var pushing sync.Mutex

// Push brings the parts to the branch, and gives the commit that the read login then finds there. It changes no file of
// a branch that this context pushed before, or of the copy (GIT-91).
func (r *Repository) Push(ctx context.Context, p Push) (commit string, err error) {
	pushing.Lock()
	defer pushing.Unlock()
	err = r.open(ctx, func(w *work) (err error) {
		if err = w.borrow(p.Copies); err == nil {
			commit, err = w.push(ctx, p)
		}
		if err == nil && p.Keep != nil {
			p.Keep(commit, w.repo)
		}
		return err
	})
	return commit, err
}

func (w *work) push(ctx context.Context, p Push) (string, error) {
	known, last := slices.Clone(p.Known), "none"
	if p.Copy != "" {
		known = append(known, p.Copy)
	}
	var refused error
	for try := 0; ; try++ {
		head, now, err := w.look(ctx)
		if err != nil {
			return "", err
		}
		if refused != nil && head == last { // nobody was faster: the server does not want it
			return "", refused
		}
		last = head
		commit := head
		if head == "" {
			if commit, err = p.Copy, p.NoCopy; commit != "" && err == nil {
				now, err = w.repo.Read(ctx, commit)
			}
		} else if p.Older != nil {
			err = p.Older(ctx, head)
		}
		if err != nil {
			return "", err
		}
		missing, err := w.missing(ctx, commit, now, known, p)
		if err != nil || head != "" && len(missing) == 0 {
			return head, err
		}
		if try == 3 {
			return "", w.refuse("git.refused", "after three pushes, the branch `%s` still does not have the content.", w.Branch)
		}
		if commit == "" || len(missing) > 0 { // else the copy goes there as it is
			if commit, err = w.commit(ctx, commit, missing, p); err != nil {
				return "", err
			}
		}
		if err := p.Announce(commit); err != nil {
			return "", err
		}
		known = append(known, commit)
		target := commit + ":refs/heads/" + w.Branch
		if _, err := w.git(ctx, w.Write, nil, "push", "--quiet", "--dry-run", w.URL, target); err == nil {
			_, refused = w.git(ctx, w.Write, nil, "push", "--quiet", w.URL, target)
		} else {
			refused = err
		}
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
	}
}

func (r *Repository) refuse(code, format string, args ...any) error {
	e := fail.New(code, "%s", r.URL+": "+fmt.Sprintf(format, args...))
	e.Object = "GitRepository/" + r.Name
	return e
}

// missing gives the files that the branch needs (GIT-91).
func (w *work) missing(ctx context.Context, head string, now fs.FS, known []string, p Push) (map[string]file, error) {
	whole, err := filesOf(p.Base) // the first commit
	if err != nil {
		return nil, err
	}
	for _, part := range p.Parts {
		for name, data := range part {
			if _, ok := whole[name]; !ok {
				whole[name] = file{data: data}
			}
		}
	}
	if head == "" {
		return whole, nil
	}
	there, err := filesOf(now)
	if err != nil || maps.EqualFunc(whole, there, file.same) {
		return nil, err
	}
	history, err := w.git(ctx, Login{}, nil, "rev-list", head)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(strings.Fields(history), func(commit string) bool { return slices.Contains(known, commit) }) {
		return nil, w.refuse("handover.not-empty", "the branch `%s` has content that this context did not push.", w.Branch)
	}
	missing := map[string]file{}
	for folder, part := range p.Parts {
		if !slices.ContainsFunc(slices.Collect(maps.Keys(there)), func(name string) bool { return within(name, folder) }) {
			for name := range part {
				missing[name] = whole[name]
			}
		}
	}
	return missing, nil
}

// commit makes a commit that follows head. The same input gives the same commit (GIT-93).
func (w *work) commit(ctx context.Context, head string, files map[string]file, p Push) (string, error) {
	const made = "refs/bootwright/made"
	var in bytes.Buffer
	message := fmt.Sprintf("Hand over the content of %s\n\nInput: %s\n", p.Context, p.Commit)
	for _, run := range slices.Sorted(slices.Values(p.Runs)) {
		message += "Run: " + run + "\n"
	}
	who := fmt.Sprintf("Bootwright <bootwright@%s> %d +0000", w.host(), p.Date.Unix())
	fmt.Fprintf(&in, "commit %s\nauthor %s\ncommitter %s\ndata %d\n%s\n", made, who, who, len(message), message)
	if head != "" {
		fmt.Fprintf(&in, "from %s\n", head)
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		mode := "100644"
		if files[name].executable {
			mode = "100755"
		}
		fmt.Fprintf(&in, "M %s inline %s\ndata %d\n%s\n", mode, name, len(files[name].data), files[name].data)
	}
	in.WriteString("done\n")
	if _, err := w.git(ctx, Login{}, &in, "fast-import", "--quiet", "--done", "--force"); err != nil {
		return "", err
	}
	commit, err := w.git(ctx, Login{}, nil, "rev-parse", "--verify", made)
	if err != nil {
		return "", err
	}
	pushed, err := w.repo.Read(ctx, commit) // also refuses a name that Git or a terminal takes in another way
	if err != nil {
		return "", err
	}
	var found fail.List // HANDOVER-6
	for _, one := range input.FindSecrets(pushed, ".") {
		if _, ok := files[one.File]; ok {
			found = append(found, one)
		}
	}
	return commit, found.Err()
}

// Changes gives what makes `gitops-repos/<name>/` equal to the branch, with paths below this folder (GIT-89).
func Changes(base, branch fs.FS) ([]git.Change, error) {
	old, err := filesOf(base)
	if err != nil {
		return nil, err
	}
	now, err := filesOf(branch)
	if err != nil {
		return nil, err
	}
	var changes []git.Change
	for _, name := range slices.Sorted(maps.Keys(now)) {
		if have, ok := old[name]; !ok || !have.same(now[name]) {
			changes = append(changes, git.Change{Path: path.Clean(name), Data: now[name].data, Executable: now[name].executable})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(old)) {
		if _, ok := now[name]; !ok {
			changes = append(changes, git.Change{Path: name, Remove: true})
		}
	}
	return changes, nil
}
