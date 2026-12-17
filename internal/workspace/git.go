// Package workspace manages controller-local contexts and their private Git copies.
package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

const branch = "HEAD"

// CheckWithdrawal requires a single parent and a complete tree diff.
// No hidden changes to modes, templates, overlays or other applications.
func (c Context) CheckWithdrawal(ctx context.Context, base, target string, paths []string) error {
	if len(paths) == 0 || !commitID.MatchString(base) || !commitID.MatchString(target) || base == target {
		return Diverged
	}
	parents, err := c.git(ctx, nil, "rev-list", "--parents", "--max-count=1", target)
	if err != nil || !slices.Equal(strings.Fields(string(parents)), []string{target, base}) {
		return Diverged
	}
	diff, err := c.git(ctx, nil, "diff-tree", "--no-renames", "--no-commit-id", "-r", "--name-status", "-z", base, target)
	if err != nil {
		return err
	}
	var expected bytes.Buffer
	ordered := slices.Clone(paths)
	slices.Sort(ordered)
	for _, path := range ordered {
		if !validPath(path) {
			return Diverged
		}
		expected.WriteString("D\x00" + path + "\x00")
	}
	if !bytes.Equal(diff, expected.Bytes()) {
		return Diverged
	}
	return nil
}

// Run Git without ambient configuration, attributes, credential helpers,
// hooks, filters, replace refs or a working checkout.
func (c Context) git(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	action := args[0]
	cmd := c.gitCommand(ctx, args...)
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("Git %s failed: %w", action, err)
	}
	return out, nil
}

func (c Context) gitCommand(ctx context.Context, args ...string) *exec.Cmd {
	action := args[0]
	args = append([]string{"--no-replace-objects", "-c", "core.hooksPath=/dev/null", "-c", "core.fsync=all"}, args...)
	cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
	cmd.Dir = c.repository
	cmd.Env = []string{
		"PATH=/usr/bin:/bin", "HOME=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=" + c.account, "GIT_AUTHOR_EMAIL=" + c.account + "@localhost",
		"GIT_COMMITTER_NAME=Bootwright", "GIT_COMMITTER_EMAIL=bootwright@localhost",
	}
	if action == "commit-tree" && c.stage != nil {
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+c.stage.date, "GIT_COMMITTER_DATE="+c.stage.date)
	}
	return cmd
}

func (c Context) oid(ctx context.Context, input []byte, args ...string) (string, error) {
	out, err := c.git(ctx, input, args...)
	return strings.TrimSpace(string(out)), err
}

func (c Context) Read(ctx context.Context) (string, []desiredstate.SourceFile, error) {
	head, err := c.Head(ctx)
	if err != nil {
		return "", nil, err
	}
	files, err := c.Files(ctx, head)
	return head, files, err
}

func (c Context) Files(ctx context.Context, head string) ([]desiredstate.SourceFile, error) {
	if !commitID.MatchString(head) {
		return nil, errors.New("invalid commit")
	}
	if kind, err := c.oid(ctx, nil, "cat-file", "-t", head); err != nil || kind != "commit" {
		return nil, errors.New("commit unavailable")
	}
	list, err := c.git(ctx, nil, "ls-tree", "-r", "-z", "-l", head)
	if err != nil {
		return nil, err
	}
	type blob struct {
		name, hash string
		mode       uint32
		size       int
	}
	var entries []blob
	var queries bytes.Buffer
	total := 0
	for entry := range bytes.SplitSeq(list, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		meta, name, found := strings.Cut(string(entry), "\t")
		parts := strings.Fields(meta)
		if !found || len(parts) != 4 || parts[1] != "blob" || !commitID.MatchString(parts[2]) || !validPath(name) {
			return nil, errors.New("unexpected Git tree entry")
		}
		mode := uint32(0644)
		if parts[0] == "100755" {
			mode = 0755
		} else if parts[0] != "100644" {
			return nil, errors.New("expected regular file")
		}
		size, err := strconv.Atoi(parts[3])
		if err != nil || size < 0 || size > desiredstate.MaxFileBytes || len(entries) >= desiredstate.MaxFiles || total+size > desiredstate.MaxAllFileBytes {
			return nil, errors.New("input.limit")
		}
		total += size
		entries = append(entries, blob{name, parts[2], mode, size})
		fmt.Fprintln(&queries, parts[2])
	}
	if len(entries) == 0 {
		return nil, nil
	}
	// Size and type are checked before requesting content. One Git process
	// serves the entire pinned tree and each response must match its request.
	data, err := c.git(ctx, queries.Bytes(), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	files := make([]desiredstate.SourceFile, 0, len(entries))
	for _, e := range entries {
		header := fmt.Sprintf("%s blob %d\n", e.hash, e.size)
		body, ok := bytes.CutPrefix(data, []byte(header))
		if !ok || len(body) <= e.size || body[e.size] != '\n' {
			return nil, errors.New("Git object response does not match tree")
		}
		files = append(files, desiredstate.NewSourceFile(e.name, body[:e.size]).WithMode(e.mode))
		data = body[e.size+1:]
	}
	if len(data) > 0 {
		return nil, errors.New("unexpected extra Git object")
	}
	if err := checkGitContent(files); err != nil {
		return nil, err
	}
	return files, nil
}

func validPath(name string) bool {
	return fs.ValidPath(name) && name != "." && !strings.ContainsAny(name, "\x00\r\n") && !slices.Contains(strings.Split(strings.ToLower(name), "/"), ".git")
}

type tree struct {
	files map[string]string
	dirs  map[string]*tree
}

func newTree() *tree { return &tree{files: map[string]string{}, dirs: map[string]*tree{}} }

func (c Context) writeTree(ctx context.Context, t *tree) (string, error) {
	var entries bytes.Buffer
	for name, entry := range t.files {
		fmt.Fprintf(&entries, "%s\t%s\x00", entry, name)
	}
	for name, sub := range t.dirs {
		hash, err := c.writeTree(ctx, sub)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&entries, "040000 tree %s\t%s\x00", hash, name)
	}
	return c.oid(ctx, entries.Bytes(), "mktree", "-z")
}

// Update publishes a single new commit with a compare-and-swap against
// the reviewed head. No index is shared between concurrent updates.
func (c Context) Update(ctx context.Context, base string, files []desiredstate.SourceFile, message string) (string, error) {
	if base != "" {
		current, err := c.oid(ctx, nil, "rev-parse", "--verify", branch)
		if err != nil {
			return "", err
		}
		if current != base {
			return "", errors.New("context changed since preview")
		}
	}
	if err := checkGitContent(files); err != nil {
		return "", err
	}
	root := newTree()
	for _, f := range files {
		if !validPath(f.Path()) {
			return "", errors.New("invalid Git path")
		}
		t := root
		parts := strings.Split(f.Path(), "/")
		for _, dir := range parts[:len(parts)-1] {
			if t.files[dir] != "" {
				return "", errors.New("conflicting file and directory")
			}
			if t.dirs[dir] == nil {
				t.dirs[dir] = newTree()
			}
			t = t.dirs[dir]
		}
		name := parts[len(parts)-1]
		if t.files[name] != "" || t.dirs[name] != nil {
			return "", errors.New("duplicate Git path")
		}
		hash, err := c.oid(ctx, f.Bytes(), "hash-object", "-w", "--stdin")
		if err != nil {
			return "", err
		}
		mode := "100644"
		if f.Mode()&0111 != 0 {
			mode = "100755"
		}
		t.files[name] = mode + " blob " + hash
	}
	hash, err := c.writeTree(ctx, root)
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", hash}
	expected := strings.Repeat("0", 40)
	if base != "" {
		before, err := c.oid(ctx, nil, "rev-parse", base+"^{tree}")
		if err != nil || before == hash {
			return base, err
		}
		args = append(args, "-p", base)
		expected = base
	}
	if message == "" {
		message = "Update desired state"
	}
	commit, err := c.oid(ctx, []byte(message+"\n"), args...)
	if err != nil {
		return "", err
	}
	_, err = c.git(ctx, nil, "update-ref", branch, commit, expected)
	if err != nil {
		return "", err
	}
	return commit, nil
}
