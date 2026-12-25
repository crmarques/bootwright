package git

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
)

// The limits of what Read takes from one commit.
const (
	MaxFile  = 1 << 20
	MaxFiles = 10000
	MaxAll   = 64 << 20
)

// Read gives the files of a commit below the folders, in memory. A symbolic link, a submodule, a file above a limit and
// a name that is unsafe to show refuse the whole commit.
func (r *Repo) Read(ctx context.Context, commit string, folders ...string) (fs.FS, error) {
	if !ValidID(commit) {
		return nil, fmt.Errorf("%q names no commit", commit)
	}
	list, err := r.git(ctx, nil, append([]string{"ls-tree", "-r", "-z", "-l", "--full-tree", commit, "--"}, folders...)...)
	if err != nil {
		return nil, err
	}
	files := tree{".": {name: ".", mode: fs.ModeDir | 0o755}}
	var order []*node
	var wanted bytes.Buffer
	var findings fail.List
	total := 0
	for line := range bytes.SplitSeq(bytes.TrimSuffix(list, []byte{0}), []byte{0}) {
		if len(line) == 0 {
			continue
		}
		meta, name, _ := strings.Cut(string(line), "\t")
		facts := strings.Fields(meta) // mode, type, id, size
		if len(facts) != 4 {
			return nil, errors.New("git ls-tree gives no usable answer")
		}
		size, _ := strconv.Atoi(facts[3])
		reason := ""
		switch {
		case checkPath(name) != nil:
			name, reason = strconv.Quote(name), "this file name cannot be used"
		case facts[0] == "120000":
			reason = "a symbolic link cannot be used"
		case facts[1] != "blob":
			reason = "a submodule cannot be used"
		case size > MaxFile:
			reason = fmt.Sprintf("the file has %d bytes, and %d are allowed", size, MaxFile)
		}
		if reason != "" {
			e := fail.New("input.invalid", "%s", reason)
			e.File = name
			findings = append(findings, e)
			continue
		}
		total += size
		n := &node{name: path.Base(name), mode: 0o644, id: facts[2], size: size}
		if facts[0] == "100755" {
			n.mode = 0o755
		}
		files.add(name, n)
		order = append(order, n)
		wanted.WriteString(n.id + "\n")
	}
	if len(order) > MaxFiles || total > MaxAll {
		findings = append(findings, fail.New("input.invalid", "the commit has %d files with %d bytes, and %d files with %d bytes are allowed",
			len(order), total, MaxFiles, MaxAll))
	}
	if err := findings.Err(); err != nil || len(order) == 0 {
		return files, err
	}
	var content bytes.Buffer
	if err := r.stream(ctx, &wanted, &limited{w: &content, left: total + 128*len(order)}, "cat-file", "--batch"); err != nil {
		return nil, err
	}
	data := content.Bytes()
	for _, n := range order {
		body, found := bytes.CutPrefix(data, fmt.Appendf(nil, "%s blob %d\n", n.id, n.size))
		if !found || len(body) <= n.size || body[n.size] != '\n' {
			return nil, errors.New("git cat-file gives another file than the commit names")
		}
		n.data, data = body[:n.size:n.size], body[n.size+1:]
	}
	return files, nil
}

// checkPath accepts a name that Git, a terminal and a file system treat alike.
func checkPath(name string) error {
	if !fs.ValidPath(name) || name == "." || strings.HasPrefix(name, `"`) || strings.ContainsFunc(name, func(c rune) bool { return !strconv.IsPrint(c) }) ||
		slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool { return strings.EqualFold(part, ".git") }) {
		return fmt.Errorf("%q cannot be a file of the repository", name)
	}
	return nil
}

// tree is a read-only file system in memory. It maps each path to its file or folder.
type tree map[string]*node

func (t tree) add(name string, n *node) {
	t[name] = n
	dir := path.Dir(name)
	parent := t[dir]
	if parent == nil {
		parent = &node{name: path.Base(dir), mode: fs.ModeDir | 0o755}
		t.add(dir, parent)
	}
	parent.children = append(parent.children, n)
}

func (t tree) Open(name string) (fs.File, error) {
	n := t[name]
	if n == nil || !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	if !n.IsDir() {
		return &openFile{n, bytes.NewReader(n.data)}, nil
	}
	children := slices.Clone(n.children)
	slices.SortFunc(children, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
	return &openDir{n, children}, nil
}

// node is a file or a folder. It is its own fs.FileInfo and fs.DirEntry.
type node struct {
	name     string
	mode     fs.FileMode
	id       string
	size     int
	data     []byte
	children []fs.DirEntry
}

func (n *node) Name() string               { return n.name }
func (n *node) Size() int64                { return int64(n.size) }
func (n *node) Mode() fs.FileMode          { return n.mode }
func (n *node) Type() fs.FileMode          { return n.mode.Type() }
func (n *node) ModTime() time.Time         { return time.Time{} }
func (n *node) IsDir() bool                { return n.mode.IsDir() }
func (n *node) Sys() any                   { return nil }
func (n *node) Info() (fs.FileInfo, error) { return n, nil }

type openFile struct {
	node *node
	*bytes.Reader
}

func (f *openFile) Stat() (fs.FileInfo, error) { return f.node, nil }
func (f *openFile) Close() error               { return nil }

type openDir struct {
	node *node
	left []fs.DirEntry
}

func (d *openDir) Stat() (fs.FileInfo, error) { return d.node, nil }
func (d *openDir) Close() error               { return nil }
func (d *openDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.node.name, Err: errors.New("is a directory")}
}

func (d *openDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 || n > len(d.left) {
		if n > 0 && len(d.left) == 0 {
			return nil, io.EOF
		}
		n = len(d.left)
	}
	part := d.left[:n]
	d.left = d.left[n:]
	return part, nil
}
