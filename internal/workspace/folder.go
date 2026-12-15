package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

const folderFile = "bootwright-folder.json"

var NotAncestor = errors.New("commit is not an ancestor of the synced head")

type folderBase struct {
	Base string `json:"base"`
}

func (c Context) SaveFolderBase(commit string) error {
	if !commitID.MatchString(commit) {
		return errors.New("invalid commit")
	}
	data, err := json.Marshal(folderBase{commit})
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(c.repository, folderFile), data)
}

func (c Context) FolderBase() (string, error) {
	data, err := os.ReadFile(filepath.Join(c.repository, folderFile))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var record folderBase
	if err = json.Unmarshal(data, &record); err != nil || !commitID.MatchString(record.Base) {
		return "", errors.New("invalid folder base record")
	}
	return record.Base, nil
}

func (c Context) ResolveAncestor(ctx context.Context, base, head string) (string, error) {
	if base == "" || strings.HasPrefix(base, "-") || strings.ContainsAny(base, " \t\r\n:^~@{}") {
		return "", NotAncestor
	}
	id, err := c.oid(ctx, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", base+"^{commit}")
	if err != nil || !commitID.MatchString(id) || c.FastForward(ctx, id, head) != nil {
		return "", NotAncestor
	}
	return id, nil
}

// MovedPaths lists each path that changed between base and head and in
// which files differ from head. Committing files on head would revert those.
func (c Context) MovedPaths(ctx context.Context, base, head string, files []desiredstate.SourceFile) ([]string, error) {
	if !commitID.MatchString(base) || c.FastForward(ctx, base, head) != nil {
		return nil, NotAncestor
	}
	if base == head {
		return nil, nil
	}
	diff, err := c.git(ctx, nil, "diff-tree", "--no-renames", "--no-commit-id", "-r", "--name-only", "-z", base, head)
	if err != nil {
		return nil, err
	}
	current, err := c.Files(ctx, head)
	if err != nil {
		return nil, err
	}
	index := func(list []desiredstate.SourceFile) map[string]desiredstate.SourceFile {
		result := map[string]desiredstate.SourceFile{}
		for _, f := range list {
			result[f.Path()] = f
		}
		return result
	}
	server, folder := index(current), index(files)
	var moved []string
	for raw := range bytes.SplitSeq(diff, []byte{0}) {
		path := string(raw)
		if path == "" {
			continue
		}
		left, inServer := server[path]
		right, inFolder := folder[path]
		if inServer && inFolder && bytes.Equal(left.Bytes(), right.Bytes()) && (left.Mode()&0111 == 0) == (right.Mode()&0111 == 0) {
			continue
		}
		if !inServer && !inFolder {
			continue
		}
		moved = append(moved, path)
	}
	slices.Sort(moved)
	return moved, nil
}

func (c Context) CloneBundle(ctx context.Context, name string) ([]byte, string, error) {
	data, err := c.Bundle(ctx, name)
	if err != nil {
		return nil, "", err
	}
	header, _, ok := bytes.Cut(data, []byte("\n\n"))
	if !ok {
		return nil, "", errors.New("invalid bundle")
	}
	for line := range strings.Lines(string(header)) {
		id, ref, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if ref == "HEAD" && commitID.MatchString(id) {
			return data, id, nil
		}
	}
	return nil, "", errors.New("invalid bundle")
}

func (c Context) SaveCopyFolderBase(name, commit string) error {
	copies, err := c.repositories()
	if err != nil {
		return err
	}
	copy, ok := copies[name]
	if !ok {
		return errors.New("local repository unavailable")
	}
	return copy.SaveFolderBase(commit)
}
