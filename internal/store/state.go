package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/cut"
	"github.com/crmarques/bootwright/internal/store/git"
)

// The names of the states of a commit. A commit without a state is a draft.
const (
	Incomplete = "incomplete"
	Applied    = "applied"
	Captured   = "captured"
)

// folders are the parts of the input repository that Bootwright reads.
var folders = []string{"input-files", "gitops-repos", "addons"}

// State is what one commit of the input repository proves.
type State struct {
	Number  int
	Name    string // Incomplete, Applied or Captured
	Commit  string
	Time    time.Time
	Build   string
	Unbuilt []Unbuilt // the declared units that were not built from this commit or from equal input
	id      string    // of the tag object
}

// Unbuilt is a unit that was not built from the commit of a state. Built is the commit that it was built from.
type Unbuilt struct {
	Unit  string
	State string // of its record, or empty without one
	Built string
}

// input opens the input repository.
func (c *Context) input(ctx context.Context) (*git.Repo, error) {
	repo, err := git.Open(ctx, c.Repository)
	if err != nil {
		return nil, err
	}
	if repo.Path() != c.Repository {
		return nil, fail.New("context.repository", "%s leads to %s now", c.Repository, repo.Path())
	}
	return repo, nil
}

// kept opens the copy of every commit that was used. Its tags are the states of this context.
func (c *Context) kept(ctx context.Context) (*git.Repo, error) {
	repo, err := git.OpenKept(ctx, c.path("commits.git"))
	if err != nil {
		return nil, cmp.Or(ctx.Err(), error(damaged(c.path("commits.git"), err)))
	}
	return repo, nil
}

// Head gives the commit that is checked out in the input repository, or an empty text before the first one.
func (c *Context) Head(ctx context.Context) (string, error) {
	repo, err := c.input(ctx)
	if err != nil {
		return "", err
	}
	return repo.Head(ctx)
}

// Input gives the commit that is checked out in the input repository, and its files. It refuses uncommitted changes
// (BUILD-1, CAPTURE-6).
func (c *Context) Input(ctx context.Context) (commit string, files fs.FS, err error) {
	repo, err := c.input(ctx)
	if err != nil {
		return "", nil, err
	}
	names, err := repo.Uncommitted(ctx, folders...)
	if err != nil {
		return "", nil, err
	}
	if len(names) > 0 {
		e := fail.New("input.uncommitted", "%s has %d uncommitted changes", c.Repository, len(names))
		for _, name := range names[:min(len(names), 20)] {
			e.Detail = append(e.Detail, strings.Trim(strconv.Quote(name), `"`))
		}
		e.Next = "Commit them, or undo those that nobody needs."
		return "", nil, e
	}
	if commit, err = repo.Head(ctx); err != nil {
		return "", nil, err
	}
	if commit == "" {
		e := fail.New("context.repository", "%s has no commit yet", c.Repository)
		e.Next = "Commit the input files."
		return "", nil, e
	}
	files, err = repo.Read(ctx, commit, folders...)
	return commit, files, err
}

// LastChange gives the last commit up to this one that changed the input (RUNBOOK-24).
func (c *Context) LastChange(ctx context.Context, commit string) (string, error) {
	repo, err := c.input(ctx)
	if err != nil {
		return "", err
	}
	return repo.LastChange(ctx, commit, folders...)
}

// Files gives the files of a commit that has a state, from the kept copy.
func (c *Context) Files(ctx context.Context, commit string) (fs.FS, error) {
	repo, err := c.kept(ctx)
	if err != nil {
		return nil, err
	}
	return repo.Read(ctx, commit, folders...)
}

// Past gives the files of a commit that needs no state, from the input repository.
func (c *Context) Past(ctx context.Context, commit string) (fs.FS, error) {
	repo, err := c.input(ctx)
	if err != nil {
		return nil, err
	}
	return repo.Read(ctx, commit, folders...)
}

// Date gives the time of a commit that has a state, from the kept copy (GIT-93).
func (c *Context) Date(ctx context.Context, commit string) (time.Time, error) {
	repo, err := c.kept(ctx)
	if err != nil {
		return time.Time{}, err
	}
	return repo.Date(ctx, commit)
}

// Commit makes one commit with exactly these changes in the input repository (CAPTURE-6). Parent is what Input gave.
func (w *Writer) Commit(ctx context.Context, parent, message string, changes []git.Change) (string, error) {
	repo, err := w.input(ctx)
	if err != nil {
		return "", err
	}
	return repo.Commit(ctx, parent, message, changes)
}

// States gives every state, newest first.
func (c *Context) States(ctx context.Context) ([]State, error) {
	kept, err := c.kept(ctx)
	if err != nil {
		return nil, err
	}
	return c.states(ctx, kept)
}

func (c *Context) states(ctx context.Context, kept *git.Repo) ([]State, error) {
	tags, err := kept.Tags(ctx, c.prefix())
	if err != nil {
		return nil, err
	}
	var states []State
	for _, tag := range tags {
		s, err := c.parseState(tag)
		if err != nil {
			return nil, damaged(c.path("commits.git"), fmt.Errorf("the tag %s: %w", tag.Name, err))
		}
		s.id = tag.ID
		states = append(states, s)
	}
	slices.SortFunc(states, newerFirst)
	return slices.CompactFunc(states, func(a, b State) bool { return a.Number == b.Number }), nil
}

// newerFirst also orders two tags of one number: Git leaves both when it is killed while it replaces one by the other.
// Nothing follows on `applied`. Within one second the state that promises less counts, and the next command corrects it.
func newerFirst(a, b State) int {
	last := func(s State) int {
		if s.Name == Applied {
			return 1
		}
		return 0
	}
	return cmp.Or(cmp.Compare(b.Number, a.Number), last(b)-last(a), b.Time.Compare(a.Time), strings.Compare(b.Name, a.Name))
}

func (c *Context) prefix() string { return "bootwright/" + c.Name + "/" }

func (c *Context) tag(s State) string { return fmt.Sprintf("%s%d/%s", c.prefix(), s.Number, s.Name) }

var tagName = regexp.MustCompile(`^([1-9][0-9]{0,8})/(incomplete|applied|captured)$`)

func (c *Context) message(s State) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Context %s, state %d: %s\n\nBuild: %s\nTime: %s\n", c.Name, s.Number, s.Name, s.Build, s.Time.Format(time.RFC3339))
	if len(s.Unbuilt) > 0 {
		b.WriteString("\nNot built from this commit:\n")
	}
	for _, u := range s.Unbuilt {
		about := cmp.Or(u.State, "no record")
		if u.Built != "" {
			about += ", built from " + u.Built
		}
		fmt.Fprintf(&b, "- %s (%s)\n", u.Unit, about)
	}
	return b.String()
}

var (
	messageForm = regexp.MustCompile(`^.*\n\nBuild: (.*)\nTime: (.*)\n(?:\nNot built from this commit:\n((?:- .*\n)+))?$`)
	unbuiltForm = regexp.MustCompile(`^- (.+) \((no record|working|failed|done)(?:, built from ([0-9a-f]+))?\)$`)
)

func (c *Context) parseState(tag git.Tag) (State, error) {
	name := tagName.FindStringSubmatch(strings.TrimPrefix(tag.Name, c.prefix()))
	text := messageForm.FindStringSubmatch(tag.Message)
	if name == nil || text == nil || !git.ValidID(tag.Commit) {
		return State{}, errors.New("it is not as Bootwright wrote it")
	}
	number, _ := strconv.Atoi(name[1])
	when, err := time.Parse(time.RFC3339, text[2])
	s := State{Number: number, Name: name[2], Commit: tag.Commit, Build: text[1], Time: when}
	for line := range strings.Lines(text[3]) {
		unit := unbuiltForm.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
		if unit == nil {
			return s, errors.New("it is not as Bootwright wrote it")
		}
		s.Unbuilt = append(s.Unbuilt, Unbuilt{unit[1], strings.TrimPrefix(unit[2], "no record"), unit[3]})
	}
	return s, err
}

// MarkApply gives the commit of an `apply` the state that follows from the records (CONTEXT-11, CONTEXT-12). Digests
// holds every declared unit with the digest of its input, or with an empty one when it is not complete although it is
// `done`. `apply` calls it before its first effect and at its end.
func (w *Writer) MarkApply(ctx context.Context, commit string, digests map[string]string) (State, error) {
	return w.mark(ctx, commit, digests, false)
}

// MarkCapture marks the commit that a `capture` made as `captured`. A commit that is `applied` stays so.
func (w *Writer) MarkCapture(ctx context.Context, commit string, digests map[string]string) (State, error) {
	return w.mark(ctx, commit, digests, true)
}

func (w *Writer) mark(ctx context.Context, commit string, digests map[string]string, captured bool) (State, error) {
	records, err := w.Records()
	if err != nil {
		return State{}, err
	}
	repo, err := w.input(ctx)
	if err != nil {
		return State{}, err
	}
	kept, err := w.kept(ctx)
	if err != nil {
		return State{}, err
	}
	states, err := w.states(ctx, kept)
	if err != nil {
		return State{}, err
	}
	next := State{Commit: commit, Build: w.store.Build, Time: time.Now().UTC().Truncate(time.Second)}
	next.Name, next.Unbuilt = judge(records, commit, digests)
	old := State{}
	if i := slices.IndexFunc(states, func(s State) bool { return s.Commit == commit }); i >= 0 {
		old = states[i]
	}
	fromHere := func(unit string) bool { return records[unit].Built.Commit == commit }
	if captured || old.Name == Captured && next.Name == Applied && !slices.ContainsFunc(slices.Collect(maps.Keys(digests)), fromHere) {
		next.Name = Captured // nothing was ever built from this commit
	}
	if old.Name == Applied || old.Name == next.Name && slices.Equal(old.Unbuilt, next.Unbuilt) {
		return old, w.syncTags(ctx, kept, repo)
	}
	if next.Number = old.Number; next.Number == 0 {
		if next.Number, err = w.nextNumber(ctx, states, repo); err != nil {
			return State{}, err
		}
	}
	var known []string
	for _, s := range states {
		known = append(known, s.Commit)
	}
	if err := git.Copy(ctx, repo, kept, []string{commit}, known); err != nil {
		return State{}, err
	}
	id, err := kept.WriteTag(ctx, w.tag(next), commit, w.message(next), next.Time)
	if err != nil {
		return State{}, err
	}
	change := map[string]string{w.tag(next): id}
	if old.Name != "" && old.Name != next.Name {
		change[w.tag(old)] = ""
	}
	if err := kept.SetTags(ctx, change); err != nil {
		return State{}, err
	}
	cut.At("kept")
	return next, w.syncTags(ctx, kept, repo)
}

// judge gives the state of a commit, and the units that were not built from it.
func judge(records map[string]Record, commit string, digests map[string]string) (string, []Unbuilt) {
	name := Applied
	var unbuilt []Unbuilt
	for _, unit := range slices.Sorted(maps.Keys(digests)) {
		r, exists := records[unit]
		digest := digests[unit]
		if exists && r.State == Done && digest != "" && (r.Built.Commit == commit || r.Built.Digest == digest) {
			continue
		}
		unbuilt = append(unbuilt, Unbuilt{unit, r.State, r.Built.Commit})
		if !exists || r.State != Done || r.Known.Digest != digest {
			name = Incomplete
		} else if name == Applied {
			name = Captured
		}
	}
	return name, unbuilt
}

// nextNumber counts up. It leaves out the numbers of an earlier context with this name, whose tags can still be in the
// input repository. A tag there with nine digits is of no context, and after it no number would be left.
func (c *Context) nextNumber(ctx context.Context, states []State, repo *git.Repo) (int, error) {
	last := 0
	if len(states) > 0 {
		last = states[0].Number
	}
	tags, err := repo.Tags(ctx, c.prefix())
	for _, tag := range tags {
		if name := tagName.FindStringSubmatch(strings.TrimPrefix(tag.Name, c.prefix())); name != nil && len(name[1]) < 9 {
			number, _ := strconv.Atoi(name[1])
			last = max(last, number)
		}
	}
	return last + 1, err
}

// syncTags writes the tags of the states into the input repository again, where one is missing or differs (CONTEXT-14).
// It brings back a commit too, when the history was rewritten. In both repositories it leaves one tag for each number and
// for each commit that has a state.
func (c *Context) syncTags(ctx context.Context, kept, repo *git.Repo) error {
	states, err := c.states(ctx, kept)
	if err != nil {
		return err
	}
	for _, to := range []*git.Repo{kept, repo} {
		tags, err := to.Tags(ctx, c.prefix())
		if err != nil {
			return err
		}
		has, change := map[string]string{}, map[string]string{}
		for _, tag := range tags {
			has[tag.Name] = tag.ID
			if tagName.MatchString(strings.TrimPrefix(tag.Name, c.prefix())) && slices.ContainsFunc(states, func(s State) bool {
				return tag.Name != c.tag(s) && (tag.Commit == s.Commit || c.isNumber(tag, s))
			}) {
				change[tag.Name] = ""
			}
		}
		var ids, commits []string
		for _, s := range states {
			commits = append(commits, s.Commit)
			delete(change, c.tag(s))
			if has[c.tag(s)] != s.id {
				change[c.tag(s)] = s.id
				ids = append(ids, s.id)
			}
		}
		if len(change) == 0 {
			continue
		}
		if err := git.Copy(ctx, kept, to, ids, commits); err != nil {
			return err
		}
		if err := to.SetTags(ctx, change); err != nil {
			return err
		}
	}
	return nil
}

// isNumber says whether a tag has the number of a state, with any name.
func (c *Context) isNumber(tag git.Tag, s State) bool {
	return path.Dir(tag.Name) == path.Dir(c.tag(s))
}
