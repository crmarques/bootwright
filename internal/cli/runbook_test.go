package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Proves: RUNBOOK-4, RUNBOOK-6, RUNBOOK-24
func TestRunbook(t *testing.T) {
	b := newBench(t)
	b.context()
	folder := filepath.Join(t.TempDir(), "runbook")
	b.want("runbook --to "+folder, 2, "runbook.unsupported", "StorageCluster/store")
	if _, err := os.Stat(folder); err == nil {
		t.Error("a runbook with a gap")
	}

	b = newBench(t)
	b.repo = filepath.Join(t.TempDir(), "small")
	ok(t, os.CopyFS(b.repo, os.DirFS("testdata/input")))
	b.git("init", "--quiet", "--initial-branch=main")
	b.commit()
	c := b.context()
	folder = filepath.Join(b.repo, "runbook")
	b.want("runbook --to "+folder, 0, "The runbook is in "+folder, "Next: Read "+folder+"/README.md.", "never both at the same time")
	start, err := os.ReadFile(folder + "/README.md")
	if err != nil || !strings.Contains(string(start), c.ID) || !strings.Contains(string(start), b.git("rev-parse", "HEAD")) {
		t.Errorf("%v %s", err, start)
	}
	b.commit() // of the runbook, so of other files than the input (RUNBOOK-24)
	again := t.TempDir()
	b.want("runbook --to "+again, 0)
	if out, err := exec.Command("diff", "--recursive", folder, again).CombinedOutput(); err != nil {
		t.Errorf("the same input gives another runbook: %s", out)
	}
	write(t, folder+"/README.md", "mine", 0o644)
	b.want("runbook --to "+folder, 2, "runbook.folder", folder)
	if text, err := os.ReadFile(folder + "/README.md"); err != nil || string(text) != "mine" {
		t.Errorf("a file of the operator was changed: %v %s", err, text)
	}
	if found, err := c.FindLogs(""); err != nil || len(found) > 0 {
		t.Error(err, found)
	}
	write(t, b.repo+"/input-files/environment.yaml", "x", 0o644)
	b.want("runbook --to "+folder, 2, "input.uncommitted")
}

// Proves: RUNBOOK-24
func TestRootWritesForTheCallerWithTheirRights(t *testing.T) {
	if os.Geteuid() != 0 { // again as root of a namespace with more than one account
		out, err := exec.Command("unshare", "--user", "--map-root-user", "--map-auto", os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v").CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()+" ") {
			t.Errorf("this needs newuidmap, and this account in /etc/subuid and /etc/subgid: %v\n%s", err, out)
		}
		return
	}
	folder := t.TempDir()
	for at := folder; at != "/tmp" && at != "/"; at = filepath.Dir(at) {
		ok(t, os.Chmod(at, 0o755))
	}
	theirs, ours := folder+"/theirs", folder+"/ours"
	ok(t, errors.Join(os.Mkdir(theirs, 0o755), os.Chown(theirs, 7, 8), os.Mkdir(ours, 0o775), os.Chmod(ours, 0o775)))
	ok(t, os.Symlink(ours, theirs+"/link"))
	t.Setenv("SUDO_GID", "8")
	s := &session{Program: Program{User: 7}}
	ok(t, s.asCaller(func() error { return os.WriteFile(theirs+"/new", nil, 0o644) }))
	if info, err := os.Stat(theirs + "/new"); err != nil || info.Sys().(*syscall.Stat_t).Uid != 7 || info.Sys().(*syscall.Stat_t).Gid != 8 {
		t.Error("the file does not belong to the caller:", err, info)
	}
	if err := s.asCaller(func() error { return os.WriteFile(theirs+"/link/new", nil, 0o644) }); !errors.Is(err, os.ErrPermission) {
		t.Error("a link of the caller leads root to another folder:", err)
	}
	ok(t, os.WriteFile(ours+"/new", nil, 0o600)) // this goroutine is still root
	if info, err := os.Stat(ours + "/new"); err != nil || info.Sys().(*syscall.Stat_t).Uid != 0 {
		t.Error(err, info)
	}
	t.Setenv("SUDO_GID", "")
	if err := s.asCaller(func() error { return nil }); err == nil {
		t.Error("the group is not known")
	}
	s.User = 0
	ok(t, s.asCaller(func() error { return os.WriteFile(ours+"/more", nil, 0o600) }))
}
