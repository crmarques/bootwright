package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"testing/fstest"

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
	type blob struct {
		id   string
		size int
		file *fstest.MapFile
	}
	files := fstest.MapFS{}
	var blobs []blob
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
		files[name] = &fstest.MapFile{Mode: 0o644}
		if facts[0] == "100755" {
			files[name].Mode = 0o755
		}
		blobs = append(blobs, blob{facts[2], size, files[name]})
		wanted.WriteString(facts[2] + "\n")
	}
	if len(blobs) > MaxFiles || total > MaxAll {
		findings = append(findings, fail.New("input.invalid", "the commit has %d files with %d bytes, and %d files with %d bytes are allowed",
			len(blobs), total, MaxFiles, MaxAll))
	}
	if err := findings.Err(); err != nil || len(blobs) == 0 {
		return files, err
	}
	var content bytes.Buffer
	if err := r.stream(ctx, &wanted, &limited{w: &content, left: total + 128*len(blobs)}, "cat-file", "--batch"); err != nil {
		return nil, err
	}
	data := content.Bytes()
	for _, b := range blobs {
		body, found := bytes.CutPrefix(data, fmt.Appendf(nil, "%s blob %d\n", b.id, b.size))
		if !found || len(body) <= b.size || body[b.size] != '\n' {
			return nil, errors.New("git cat-file gives another file than the commit names")
		}
		b.file.Data, data = body[:b.size:b.size], body[b.size+1:]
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
