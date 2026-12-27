package git

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
)

// MaxHistory is the size of the packed history that Copy takes.
const MaxHistory = 1 << 30

// Change is the new content of one file, or its removal.
type Change struct {
	Path       string
	Data       []byte
	Executable bool
	Remove     bool
}

// Commit makes one commit with exactly these changes on the checked out branch, in the name of the owner. Parent must
// still be checked out. Every other change in the working folder and in the index stays as it is.
func (r *Repo) Commit(ctx context.Context, parent, message string, changes []Change) (string, error) {
	if !ValidID(parent) || len(changes) == 0 {
		return "", errors.New("a commit needs a parent and a change")
	}
	if _, err := r.git(ctx, nil, "symbolic-ref", "--quiet", "HEAD"); err != nil {
		return "", cmp.Or(ctx.Err(), r.refuse("Run `git switch <branch>` there.", "no branch is checked out"))
	}
	author, err := r.identity(ctx)
	if err != nil {
		return "", err
	}
	// The name of the branch is needed by Git, and the stream itself removes it again. So nothing is visible until the
	// checked out branch moves.
	const pending = "refs/bootwright/pending"
	var in bytes.Buffer
	fmt.Fprintf(&in, "commit %s\nmark :1\nauthor %s now\ncommitter %s now\ndata %d\n%s\nfrom %s\n", pending, author, author, len(message), message, parent)
	for _, c := range changes {
		if err := checkPath(c.Path); err != nil {
			return "", err
		}
		switch {
		case c.Remove:
			fmt.Fprintf(&in, "D %s\n", c.Path)
		case c.Executable:
			fmt.Fprintf(&in, "M 100755 inline %s\ndata %d\n%s\n", c.Path, len(c.Data), c.Data)
		default:
			fmt.Fprintf(&in, "M 100644 inline %s\ndata %d\n%s\n", c.Path, len(c.Data), c.Data)
		}
	}
	fmt.Fprintf(&in, "\nget-mark :1\nreset %s\nfrom %s\n\ndone\n", pending, strings.Repeat("0", len(parent)))
	commit, err := r.line(ctx, &in, "fast-import", "--quiet", "--done", "--date-format=now")
	if err != nil {
		return "", err
	}
	if !ValidID(commit) {
		return "", errors.New("git fast-import gives no commit")
	}
	return commit, r.FastForward(ctx, commit)
}

// FastForward moves the checked out branch and its files to a commit that follows it, or to the first commit. After an
// interrupt it still gets the time to end: Git would leave new files under the old commit, which nobody could tell from
// work of the operator. But a filter of the operator can hang.
func (r *Repo) FastForward(interrupt context.Context, commit string) error {
	ctx, cancel := context.WithCancel(context.WithoutCancel(interrupt))
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		select {
		case <-interrupt.Done():
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(grace):
			cancel()
		case <-ctx.Done():
		}
	}()
	defer func() { cancel(); <-watched }()
	_, err := r.git(ctx, nil, "merge", "--ff-only", "--quiet", "--no-verify-signatures", "--no-autostash", commit)
	if err == nil {
		var head string
		if head, err = r.Head(ctx); err == nil && head != commit {
			err = errors.New("the branch did not move")
		}
	}
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("the merge did not end within %s after the interrupt", grace)
	}
	if err != nil && fail.Code(err) != "context.repository" {
		return r.refuse("Look at `git status` there, then run the command again.", "the branch cannot go to commit %s: %v", commit, err)
	}
	return err
}

func (r *Repo) identity(ctx context.Context) (string, error) {
	name, err := r.setting(ctx, "user.name")
	if err != nil {
		return "", err
	}
	email, err := r.setting(ctx, "user.email")
	clean := func(text string) string {
		return strings.TrimSpace(strings.Map(func(c rune) rune {
			if c < ' ' || c == '<' || c == '>' {
				return -1
			}
			return c
		}, text))
	}
	return fmt.Sprintf("%s <%s>", cmp.Or(clean(name), r.account.name), cmp.Or(clean(email), r.account.name+"@localhost")), err
}

// Tag is one tag with a message.
type Tag struct{ Name, ID, Commit, Message string }

// Tags lists the tags whose names begin with the prefix, which ends with a slash. ID names the tag object.
func (r *Repo) Tags(ctx context.Context, prefix string) ([]Tag, error) {
	out, err := r.git(ctx, nil, "for-each-ref", "--format=%(refname:strip=2)%00%(objectname)%00%(*objectname)%00%(contents)%00", "refs/tags/"+prefix)
	if err != nil {
		return nil, err
	}
	fields := strings.Split(string(out), "\x00")
	var tags []Tag
	for ; len(fields) > 4; fields = fields[4:] {
		tags = append(tags, Tag{strings.TrimPrefix(fields[0], "\n"), fields[1], cmp.Or(fields[2], fields[1]), fields[3]})
	}
	return tags, nil
}

// Tagged gives the commit of each tag that is no more than a name for one, as SetTags makes it from the id of a commit.
func (r *Repo) Tagged(ctx context.Context) (map[string]string, error) {
	out, err := r.git(ctx, nil, "for-each-ref", "--format=%(objectname) %(refname:strip=2)", "refs/tags/")
	tags := map[string]string{}
	for line := range strings.Lines(string(out)) {
		commit, name, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		tags[name] = commit
	}
	return tags, err
}

// Follows says whether a commit is the earlier one, or has it in its history. The repository holds the commit with its
// whole history, so one that it lacks is no part of that.
func (r *Repo) Follows(ctx context.Context, commit, earlier string) (bool, error) {
	if has, err := r.Has(ctx, earlier); !has[earlier] {
		return false, err
	}
	_, err := r.git(ctx, nil, "merge-base", "--is-ancestor", earlier, commit)
	if ended, isEnd := errors.AsType[*commandError](err); isEnd && ended.code == 1 {
		return false, nil
	}
	return err == nil, err
}

// History gives a commit with all that it follows, but not what the earlier one has. That one can be empty.
func (r *Repo) History(ctx context.Context, commit, earlier string) ([]string, error) {
	args := []string{"rev-list", commit}
	if earlier != "" {
		args = append(args, "^"+earlier)
	}
	out, err := r.git(ctx, nil, append(args, "--")...)
	return strings.Fields(string(out)), err
}

// Pack joins the small packs that each Copy makes, so that a repository with many of them stays fast. It loses nothing.
func (r *Repo) Pack(ctx context.Context) error {
	_, err := r.git(ctx, nil, "repack", "--geometric=2", "-d", "--quiet")
	return err
}

// WriteTag writes the object of a tag and gives its id. SetTags makes it visible.
func (r *Repo) WriteTag(ctx context.Context, name, commit, message string, when time.Time) (string, error) {
	return r.line(ctx, strings.NewReader(fmt.Sprintf("object %s\ntype commit\ntag %s\ntagger Bootwright <bootwright@localhost> %d +0000\n\n%s",
		commit, name, when.Unix(), message)), "mktag")
}

// SetTags lets each name point to its tag object, or removes it for an empty id. All of it happens or nothing. It ignores
// an interrupt, which could leave a lock file. In a repository of Bootwright nobody lists the tags meanwhile: some file
// systems leave a file out of a list when it gets a new name.
func (r *Repo) SetTags(ctx context.Context, tags map[string]string) error {
	if len(tags) == 0 {
		return nil
	}
	var in strings.Builder
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		if id := tags[name]; id != "" {
			fmt.Fprintf(&in, "update refs/tags/%s %s\n", name, id)
		} else {
			fmt.Fprintf(&in, "delete refs/tags/%s\n", name)
		}
	}
	alone := *r
	if r.lock != 0 {
		alone.lock = unix.LOCK_EX
	}
	_, err := alone.git(context.WithoutCancel(ctx), strings.NewReader(in.String()), "update-ref", "--stdin")
	return err
}

// Has says for each id whether the repository holds the object.
func (r *Repo) Has(ctx context.Context, ids ...string) (map[string]bool, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out, err := r.line(ctx, strings.NewReader(strings.Join(ids, "\n")+"\n"), "cat-file", "--batch-check")
	has := map[string]bool{}
	for line := range strings.Lines(out) {
		if fields := strings.Fields(line); len(fields) == 3 {
			has[fields[0]] = true
		}
	}
	return has, err
}

// Copy brings the objects with these ids, with everything that they need, from one repository to another. What both
// already share is found with the help of the commits in known.
func Copy(ctx context.Context, from, to *Repo, ids, known []string) error {
	if from.format != to.format {
		return to.refuse("Name a repository made with `git init --object-format="+from.format+"`.", "it names its objects by %s, the other one by %s", to.format, from.format)
	}
	there, err := to.Has(ctx, slices.Concat(ids, known)...)
	if err != nil {
		return err
	}
	var in strings.Builder
	for _, id := range ids {
		if !there[id] {
			in.WriteString(id + "\n")
		}
	}
	if in.Len() == 0 {
		return nil
	}
	here, err := from.Has(ctx, known...)
	if err != nil {
		return err
	}
	for _, id := range known {
		if there[id] && here[id] {
			in.WriteString("^" + id + "\n")
		}
	}
	read, write := io.Pipe()
	sent := make(chan error, 1)
	go func() {
		err := from.stream(ctx, strings.NewReader(in.String()), write, "pack-objects", "--revs", "--stdout", "-q")
		write.CloseWithError(err)
		sent <- err
	}()
	_, err = to.git(ctx, read, "index-pack", "--stdin", fmt.Sprintf("--max-input-size=%d", MaxHistory))
	read.CloseWithError(errors.New("the receiving Git ended"))
	return errors.Join(<-sent, err)
}

// Bundle writes every tag of the repository with all that it needs as one stream.
func (r *Repo) Bundle(ctx context.Context, w io.Writer) error {
	return r.stream(ctx, nil, w, "bundle", "create", "--quiet", "-", "--tags")
}

// Unbundle takes what Bundle wrote from a file.
func (r *Repo) Unbundle(ctx context.Context, file string) error {
	_, err := r.git(ctx, nil, "fetch", "--quiet", "--no-write-fetch-head", "--no-auto-maintenance", "--", file, "refs/tags/*:refs/tags/*")
	return err
}
