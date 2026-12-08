package nativeexec

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"
	"time"
)

type metadata struct {
	mode fs.FileMode
	uid  uint32
}

func (m metadata) Name() string       { return "entry" }
func (m metadata) Size() int64        { return 0 }
func (m metadata) Mode() fs.FileMode  { return m.mode }
func (m metadata) ModTime() time.Time { return time.Time{} }
func (m metadata) IsDir() bool        { return m.mode.IsDir() }
func (m metadata) Sys() any           { return &syscall.Stat_t{Uid: m.uid} }

func TestQualificationProvesFileAndEveryResolvedAncestor(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		mode       fs.FileMode
		uid        uint32
	}{
		{"writable executable", "/usr/bin/tool", 0o777, 0},
		{"foreign executable", "/usr/bin/tool", 0o755, 1000},
		{"not executable", "/usr/bin/tool", 0o644, 0},
		{"directory executable", "/usr/bin/tool", fs.ModeDir | 0o755, 0},
		{"writable ancestor", "/usr", fs.ModeDir | 0o775, 0},
		{"foreign ancestor", "/usr/bin", fs.ModeDir | 0o755, 1000},
		{"writable root", "/", fs.ModeDir | 0o777, 0},
		{"sticky root-owned ancestor", "/usr", fs.ModeDir | fs.ModeSticky | 0o777, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stat := func(path string) (fs.FileInfo, error) {
				if path == tc.path {
					return metadata{tc.mode, tc.uid}, nil
				}
				if path == "/usr/bin/tool" {
					return metadata{0o755, 0}, nil
				}
				return metadata{fs.ModeDir | 0o755, 0}, nil
			}
			if _, err := qualify("/usr/bin/tool", unlinked, stat); err == nil {
				t.Fatal("untrusted executable admitted")
			}
		})
	}
	seen := map[string]bool{}
	stat := linkedStat(seen, 0)
	got, err := qualify("/bin/tool", usrMerge, stat)
	if err != nil || got != "/usr/bin/tool" || len(seen) != 5 || !seen["/"] || !seen["/bin"] {
		t.Fatalf("qualification %q %v, observed %v", got, err, seen)
	}
	if _, err := qualify("relative", func(string) (string, error) { t.Fatal("relative path resolved"); return "", nil }, stat); err == nil {
		t.Fatal("relative executable admitted")
	}
	if _, err := qualify("/missing", usrMerge, stat); err == nil {
		t.Fatal("missing executable admitted")
	}
}

func TestQualificationRefusesAForeignLinkOnTheWay(t *testing.T) {
	if _, err := qualify("/bin/tool", usrMerge, linkedStat(map[string]bool{}, 1000)); err == nil {
		t.Fatal("an executable reached through a foreign link admitted")
	}
}

func unlinked(string) (string, error) { return "", errors.New("not a link") }

func usrMerge(path string) (string, error) {
	if path == "/bin" {
		return "usr/bin", nil
	}
	return unlinked(path)
}

func linkedStat(seen map[string]bool, linkOwner uint32) func(string) (fs.FileInfo, error) {
	return func(path string) (fs.FileInfo, error) {
		seen[path] = true
		switch path {
		case "/bin":
			return metadata{fs.ModeSymlink | 0o777, linkOwner}, nil
		case "/usr/bin/tool":
			return metadata{0o755, 0}, nil
		case "/", "/usr", "/usr/bin":
			return metadata{fs.ModeDir | 0o755, 0}, nil
		}
		return nil, fs.ErrNotExist
	}
}
