package workspace

import (
	"reflect"
	"slices"
	"syscall"
	"testing"
	"time"
)

// Each Git exec keeps its exact hardened argv and environment.
func TestGitCommandPinsHardening(t *testing.T) {
	c := Context{repository: "/state/blueprint.git", account: "alice"}
	identity := []string{
		"PATH=/usr/bin:/bin", "HOME=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=alice", "GIT_AUTHOR_EMAIL=alice@localhost",
		"GIT_COMMITTER_NAME=Bootwright", "GIT_COMMITTER_EMAIL=bootwright@localhost",
	}
	dated := append(slices.Clone(identity), "GIT_AUTHOR_DATE=1700000000 +0000", "GIT_COMMITTER_DATE=1700000000 +0000")
	staged := c
	staged.stage = &LayerStage{date: "1700000000 +0000"}
	for _, tc := range []struct {
		name string
		c    Context
		args []string
		env  []string
	}{
		{"read", c, []string{"cat-file", "-t", "HEAD"}, identity},
		{"commit", c, []string{"commit-tree", "abc"}, identity},
		{"staged read", staged, []string{"rev-parse", "HEAD"}, identity},
		{"staged commit", staged, []string{"commit-tree", "abc"}, dated},
	} {
		cmd := tc.c.gitCommand(t.Context(), tc.args...)
		argv := append([]string{"/usr/bin/git", "--no-replace-objects", "-c", "core.hooksPath=/dev/null", "-c", "core.fsync=all"}, tc.args...)
		if cmd.Path != "/usr/bin/git" || !slices.Equal(cmd.Args, argv) || !slices.Equal(cmd.Env, tc.env) || cmd.Dir != "/state/blueprint.git" {
			t.Errorf("%s: path %q dir %q\nargv %q\nenv %q", tc.name, cmd.Path, cmd.Dir, cmd.Args, cmd.Env)
		}
	}
}

func TestTransferCommandPinsHardening(t *testing.T) {
	action := []string{"ls-remote", "--refs", "--heads", "--", "https://git.example.test/a.git", "refs/heads/main"}
	argv := append([]string{"/usr/bin/git", "--no-replace-objects", "-c", "core.hooksPath=/dev/null",
		"-c", "credential.helper=", "-c", "protocol.allow=never", "-c", "protocol.https.allow=always",
		"-c", "http.followRedirects=false", "-c", "http.sslVerify=true", "-c", "http.proxy="}, action...)
	env := []string{"PATH=/usr/bin:/bin", "HOME=/dev/shm/h", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/shm/h/auth",
		"GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https", "GIT_LFS_SKIP_SMUDGE=1"}
	for _, ca := range []string{"", "/dev/shm/h/ca.pem"} {
		want := slices.Clone(env)
		if ca != "" {
			want = append(want, "GIT_SSL_CAINFO="+ca)
		}
		cmd := transferCommand(t.Context(), "/state/blueprint.git", "/dev/shm/h", "/dev/shm/h/auth", ca, action)
		if cmd.Path != "/usr/bin/git" || !slices.Equal(cmd.Args, argv) || !slices.Equal(cmd.Env, want) || cmd.Dir != "/state/blueprint.git" {
			t.Errorf("ca %q: path %q dir %q\nargv %q\nenv %q", ca, cmd.Path, cmd.Dir, cmd.Args, cmd.Env)
		}
		if !reflect.DeepEqual(cmd.SysProcAttr, &syscall.SysProcAttr{Setpgid: true}) || cmd.Cancel == nil || cmd.WaitDelay != 3*time.Second {
			t.Errorf("ca %q: process group, cancel or wait delay changed", ca)
		}
	}
}
