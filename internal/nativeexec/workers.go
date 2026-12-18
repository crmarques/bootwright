package nativeexec

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// WorkerVariable carries the marker of one effect attempt (SAFETY-60). A
// fork, an SSH client or a tool under a playbook inherits it even when it
// holds no inherited descriptor and left the process group.
const WorkerVariable = "BOOTWRIGHT_WORKER"

// Worker identifies the controller-local worker of one effect attempt.
type Worker struct {
	Boot   string
	PID    int
	Start  uint64
	UID    int
	Marker string
}

// Survivor is a running process of a recorded worker.
type Survivor struct {
	PID     int
	Command string
	Group   int
	Session int
}

// UnreadableError: a process whose environment could not be read may carry
// the marker, so it proves nothing.
type UnreadableError struct{ PID int }

func (e UnreadableError) Error() string {
	return fmt.Sprintf("the environment of process %d cannot be read", e.PID)
}

type workerKey struct{}

// WithWorker marks every process started under ctx with the attempt's marker.
func WithWorker(ctx context.Context, marker string) context.Context {
	return context.WithValue(ctx, workerKey{}, marker)
}

// WorkerEnvironment is the environment entry of the attempt under ctx, if any.
func WorkerEnvironment(ctx context.Context) []string {
	if marker, _ := ctx.Value(workerKey{}).(string); marker != "" {
		return []string{WorkerVariable + "=" + marker}
	}
	return nil
}

// Marked gives cmd the marker of the attempt under ctx, after its whole
// environment is set and before it starts. A cmd without an environment keeps
// the inherited one.
func Marked(ctx context.Context, cmd *exec.Cmd) *exec.Cmd {
	if marker := WorkerEnvironment(ctx); marker != nil {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = append(cmd.Env, marker...)
	}
	return cmd
}

// Processes reads the process table under Root, /proc on the controller.
type Processes struct {
	Root string
	euid func() int
	pass func(int)
}

func (p Processes) user() int {
	if p.euid != nil {
		return p.euid()
	}
	return os.Geteuid()
}

func (p Processes) path(parts ...string) string {
	return filepath.Join(append([]string{p.Root}, parts...)...)
}

func (p Processes) boot() (string, error) {
	data, err := os.ReadFile(p.path("sys/kernel/random/boot_id"))
	boot := strings.TrimSpace(string(data))
	if err == nil && boot == "" {
		err = errors.New("safety.unknown-state: empty kernel boot id")
	}
	return boot, err
}

type status struct {
	state          string
	group, session int
	start          uint64
}

// stat reads the state, process group, session and start time in clock ticks
// after boot of pid: the 3rd, 5th, 6th and 22nd fields of its stat line. The
// command name may hold anything, so the fields are read after its last
// closing parenthesis.
func (p Processes) stat(pid int) (status, error) {
	data, err := os.ReadFile(p.path(strconv.Itoa(pid), "stat"))
	if err != nil {
		return status{}, err
	}
	end := bytes.LastIndexByte(data, ')')
	var fields []string
	if end >= 0 {
		fields = strings.Fields(string(data[end+1:]))
	}
	if len(fields) < 20 {
		return status{}, errors.New("safety.unknown-state: unreadable process status")
	}
	s := status{state: fields[0]}
	if s.start, err = strconv.ParseUint(fields[19], 10, 64); err != nil {
		return status{}, err
	}
	if s.group, err = strconv.Atoi(fields[2]); err != nil {
		return status{}, err
	}
	s.session, err = strconv.Atoi(fields[3])
	return s, err
}

func (p Processes) survivor(pid int, s status) Survivor {
	return Survivor{PID: pid, Command: p.command(pid), Group: s.group, Session: s.session}
}

func (p Processes) command(pid int) string {
	data, _ := os.ReadFile(p.path(strconv.Itoa(pid), "comm"))
	return strings.TrimSpace(string(data))
}

// Self is the identity of this process as the worker of a new attempt, with a
// fresh marker.
func (p Processes) Self() (Worker, error) {
	boot, err := p.boot()
	if err != nil {
		return Worker{}, err
	}
	self, err := p.stat(os.Getpid())
	if err != nil {
		return Worker{}, err
	}
	nonce := make([]byte, 16)
	if _, err = rand.Read(nonce); err != nil {
		return Worker{}, err
	}
	return Worker{Boot: boot, PID: os.Getpid(), Start: self.start, UID: os.Geteuid(), Marker: hex.EncodeToString(nonce)}, nil
}

// scans bounds the reads of the process table that Survivors makes while
// processes of the worker still start and end.
const scans = 8

// Survivors lists the processes of w that still run: the dispatching process
// with its recorded start time and every process whose environment carries
// the marker. A changed boot id ended them all. The answer is two consecutive
// reads of the process table that agree, else every process that any read
// found (SAFETY-61).
func (p Processes) Survivors(w Worker) ([]Survivor, error) {
	if w.Boot == "" || w.PID <= 0 || w.Marker == "" {
		return nil, errors.New("safety.unknown-state: incomplete worker identity")
	}
	if user := p.user(); user != 0 && user != w.UID {
		return nil, fmt.Errorf("safety.unknown-state: the worker ran as user %d, and this command runs as user %d, which cannot read its processes", w.UID, user)
	}
	boot, err := p.boot()
	if err != nil {
		return nil, err
	}
	if boot != w.Boot {
		return nil, nil
	}
	var seen, last []Survivor
	for pass := range scans {
		if p.pass != nil {
			p.pass(pass)
		}
		live, err := p.scan(w)
		if err != nil {
			return nil, err
		}
		if pass > 0 && slices.Equal(live, last) {
			return live, nil
		}
		seen, last = append(seen, live...), live
	}
	slices.SortFunc(seen, func(a, b Survivor) int { return cmp.Compare(a.PID, b.PID) })
	return slices.CompactFunc(seen, func(a, b Survivor) bool { return a.PID == b.PID }), nil
}

func (p Processes) scan(w Worker) ([]Survivor, error) {
	var live []Survivor
	if s, err := p.stat(w.PID); err == nil && s.start == w.Start && s.state != "Z" {
		live = append(live, p.survivor(w.PID, s))
	}
	entries, err := os.ReadDir(p.Root)
	if err != nil {
		return nil, err
	}
	want := []byte(WorkerVariable + "=" + w.Marker)
	self := os.Getpid()
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 || pid == self || pid == w.PID {
			continue
		}
		source, s, running := p.environOf(pid)
		if !running {
			continue
		}
		environ, err := os.ReadFile(source)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue
		}
		if err != nil {
			info, statErr := os.Stat(p.path(entry.Name()))
			if errors.Is(statErr, fs.ErrNotExist) {
				continue
			}
			owner, ok := ownerOf(info)
			if statErr != nil || !ok || owner == w.UID || p.user() != 0 {
				return nil, UnreadableError{PID: pid}
			}
			continue
		}
		for _, variable := range bytes.Split(environ, []byte{0}) {
			if bytes.Equal(variable, want) {
				live = append(live, p.survivor(pid, s))
				break
			}
		}
	}
	return live, nil
}

// environOf names where the environment of a running pid reads. A zombie runs
// nothing unless it leads a thread group whose other threads still run, and
// only those threads still map the environment.
func (p Processes) environOf(pid int) (string, status, bool) {
	dir := strconv.Itoa(pid)
	s, err := p.stat(pid)
	if err != nil || s.state != "Z" {
		return p.path(dir, "environ"), s, !errors.Is(err, fs.ErrNotExist)
	}
	threads, _ := os.ReadDir(p.path(dir, "task"))
	for _, thread := range threads {
		if thread.Name() != dir {
			return p.path(dir, "task", thread.Name(), "environ"), s, true
		}
	}
	return "", s, false
}

func ownerOf(info fs.FileInfo) (int, bool) {
	if info == nil {
		return 0, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(stat.Uid), true
}
