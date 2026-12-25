// Package git runs the Git program for Bootwright.
//
// A repository belongs to the account that owns its folder, and every command in it runs as this account, also when
// Bootwright is root. So Git never makes a file that the operator cannot change, and a program that the settings of the
// repository name gets no right that the operator does not have. No hook runs, no setting of the host or of the account
// counts, and nothing contacts another host.
//
// What Git answers is input that somebody else wrote. Read limits its size, its names and its kinds of files.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/cut"
)

const (
	program   = "/usr/bin/git"
	maxAnswer = 64 << 20 // of every command that does not stream
)

var lead = []string{
	"--no-replace-objects", "--no-optional-locks", "--literal-pathspecs",
	"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.fsync=all",
	"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "advice.graftFileDeprecated=false",
}

// Variables only for the tests: how long a Git may go on after an interrupt, and how long a lock may take.
var grace, patience = 30 * time.Second, 3 * time.Second

// account is who runs Git.
type account struct {
	uid, gid   uint32
	groups     []uint32
	name, home string
}

// accountOf asks the name service of the system, which also knows the accounts of a directory server. An owner without
// an entry is possible, for example on a shared disk.
func accountOf(ctx context.Context, uid, gid uint32) (account, error) {
	a := account{uid: uid, gid: gid, name: fmt.Sprintf("uid-%d", uid), home: "/nonexistent"}
	line, err := getent(ctx, "passwd", strconv.Itoa(int(uid)))
	if err != nil || line == "" {
		return a, err
	}
	fields := strings.Split(line, ":")
	if len(fields) != 7 {
		return a, fmt.Errorf("the account database gives no usable entry for the account %d", uid)
	}
	group, err := strconv.ParseUint(fields[3], 10, 32)
	if err != nil {
		return a, fmt.Errorf("the account database gives no usable group for the account %d", uid)
	}
	a.name, a.gid, a.home = fields[0], uint32(group), fields[5]
	if line, err = getent(ctx, "initgroups", a.name); err != nil {
		return a, err
	}
	for _, field := range strings.Fields(strings.TrimPrefix(line, a.name)) {
		if group, err = strconv.ParseUint(field, 10, 32); err != nil {
			return a, fmt.Errorf("the account database gives no usable groups for %s", a.name)
		}
		a.groups = append(a.groups, uint32(group))
	}
	return a, nil
}

func getent(ctx context.Context, database, key string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/getent", database, key)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 2 {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("the account database does not answer for %s: %w", key, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// git runs one command and gives its answer.
func (r *Repo) git(ctx context.Context, in io.Reader, args ...string) ([]byte, error) {
	var out bytes.Buffer
	err := r.stream(ctx, in, &limited{w: &out, left: maxAnswer}, args...)
	return out.Bytes(), err
}

func (r *Repo) line(ctx context.Context, in io.Reader, args ...string) (string, error) {
	out, err := r.git(ctx, in, args...)
	return strings.TrimSuffix(string(out), "\n"), err
}

func (r *Repo) stream(ctx context.Context, in io.Reader, out io.Writer, args ...string) error {
	cut.At("git " + args[0])
	return r.run(ctx, in, out, slices.Concat(lead, args), "GIT_CONFIG_GLOBAL=/dev/null")
}

func (r *Repo) run(ctx context.Context, in io.Reader, out io.Writer, args []string, env ...string) error {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir, cmd.Stdin, cmd.Stdout = r.path, in, out
	cmd.Env = append([]string{
		"PATH=/usr/bin:/bin", "HOME=" + r.account.home, "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_GRAFT_FILE=/dev/null",
		"GIT_ALLOW_PROTOCOL=file", "GIT_NO_LAZY_FETCH=1",
		"GIT_AUTHOR_NAME=Bootwright", "GIT_AUTHOR_EMAIL=bootwright@localhost",
		"GIT_COMMITTER_NAME=Bootwright", "GIT_COMMITTER_EMAIL=bootwright@localhost",
	}, env...)
	// Its own process group: Ctrl-C ends Bootwright, which then ends Git.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if os.Geteuid() == 0 && r.account.uid != 0 {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: r.account.uid, Gid: r.account.gid, Groups: r.account.groups}
	}
	// With this signal Git removes its lock files. After SIGKILL they stay, and refuse each later command.
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = grace
	complaint := &tail{}
	cmd.Stderr = complaint
	err := r.start(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		return nil
	}
	if l, ok := out.(*limited); ok && l.over {
		return errTooLarge
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return fmt.Errorf("git in %s: %w", r.path, err)
	}
	text := complaint.text()
	if held := heldLock.FindStringSubmatch(text); held != nil {
		return r.refuse("Delete this file when no Git works there.", "another Git works there, or one was killed and left %s", held[1])
	}
	return &commandError{text, exit.ExitCode()}
}

var heldLock = regexp.MustCompile(`Unable to create '(.+?\.lock)': File exists`)

// start gives a Git in a kept repository a lock on its folder, which it holds until it ends. So Recover knows whether
// one of a killed command still works.
func (r *Repo) start(cmd *exec.Cmd) error {
	if r.lock == 0 {
		return cmd.Start()
	}
	dir, err := LockFolder(r.path, r.lock)
	if r.lock == unix.LOCK_EX && Busy(err) { // only the list of this reader can miss a name
		dir, err = LockFolder(r.path, unix.LOCK_SH)
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	cmd.ExtraFiles = []*os.File{dir}
	return cmd.Start()
}

// LockFolder waits for a lock on a folder. Closing it, or the end of the last process that has it, gives it back. It does
// not wait for ever, because a process that was stopped (Ctrl-Z) keeps its locks: then the error is Busy.
func LockFolder(path string, how int) (*os.File, error) {
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(patience); ; time.Sleep(time.Millisecond) {
		if err = unix.Flock(int(dir.Fd()), how|unix.LOCK_NB); err == nil {
			return dir, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) || time.Now().After(end) {
			dir.Close()
			return nil, err
		}
	}
}

// Busy says whether LockFolder gave up, because another process still has the lock.
func Busy(err error) bool { return errors.Is(err, unix.EWOULDBLOCK) }

// commandError is how a command ended, and what Git said before.
type commandError struct {
	text string
	code int
}

func (e *commandError) Error() string {
	if e.text == "" {
		return fmt.Sprintf("Git ended with code %d", e.code)
	}
	return "Git says: " + e.text
}

// isUnset says whether `git config` found nothing.
func isUnset(err error) bool {
	var ended *commandError
	return errors.As(err, &ended) && ended.code == 1
}

// refuse is a finding about the repository that the operator can repair.
func (r *Repo) refuse(next, format string, args ...any) error {
	e := fail.New("context.repository", "%s: %s", r.path, fmt.Sprintf(format, args...))
	e.Next = next
	return e
}

var errTooLarge = errors.New("the answer of Git is larger than allowed")

type limited struct {
	w    io.Writer
	left int
	over bool
}

func (l *limited) Write(p []byte) (int, error) {
	if len(p) > l.left {
		l.over = true
		return 0, errTooLarge
	}
	l.left -= len(p)
	return l.w.Write(p)
}

// tail keeps the end of the error output.
type tail struct{ data []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if extra := len(t.data) - 2000; extra > 0 {
		t.data = t.data[extra:]
	}
	return len(p), nil
}

func (t *tail) text() string {
	return strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if !unicode.IsPrint(c) {
			return ' '
		}
		return c
	}, string(t.data))), " ")
}
