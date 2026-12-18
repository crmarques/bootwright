package nativeexec

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
}

// UnreadableError: a process of the recorded user whose environment could not
// be read may carry the marker, so it proves nothing.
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

// Processes reads the process table under Root, /proc on the controller.
type Processes struct{ Root string }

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

// start is the start time of pid in clock ticks after boot, the 22nd field
// of its stat line. The command name may hold anything, so the fields are
// read after its last closing parenthesis.
func (p Processes) start(pid int) (uint64, string, error) {
	data, err := os.ReadFile(p.path(strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, "", err
	}
	end := bytes.LastIndexByte(data, ')')
	var fields []string
	if end >= 0 {
		fields = strings.Fields(string(data[end+1:]))
	}
	if len(fields) < 20 {
		return 0, "", errors.New("safety.unknown-state: unreadable process status")
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	return start, fields[0], err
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
	start, _, err := p.start(os.Getpid())
	if err != nil {
		return Worker{}, err
	}
	nonce := make([]byte, 16)
	if _, err = rand.Read(nonce); err != nil {
		return Worker{}, err
	}
	return Worker{Boot: boot, PID: os.Getpid(), Start: start, UID: os.Geteuid(), Marker: hex.EncodeToString(nonce)}, nil
}

// Survivors lists the processes of w that still run: the dispatching process
// with its recorded start time and every process whose environment carries
// the marker. A changed boot id ended them all (SAFETY-61).
func (p Processes) Survivors(w Worker) ([]Survivor, error) {
	if w.Boot == "" || w.PID <= 0 || w.Marker == "" {
		return nil, errors.New("safety.unknown-state: incomplete worker identity")
	}
	boot, err := p.boot()
	if err != nil {
		return nil, err
	}
	if boot != w.Boot {
		return nil, nil
	}
	var live []Survivor
	if start, state, err := p.start(w.PID); err == nil && start == w.Start && state != "Z" {
		live = append(live, Survivor{PID: w.PID, Command: p.command(w.PID)})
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
		source, running := p.environOf(pid)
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
			if statErr != nil || !ok || owner == w.UID {
				return nil, UnreadableError{PID: pid}
			}
			continue
		}
		for _, variable := range bytes.Split(environ, []byte{0}) {
			if bytes.Equal(variable, want) {
				live = append(live, Survivor{PID: pid, Command: p.command(pid)})
				break
			}
		}
	}
	return live, nil
}

// environOf names where the environment of a running pid reads. A zombie runs
// nothing unless it leads a thread group whose other threads still run, and
// only those threads still map the environment.
func (p Processes) environOf(pid int) (string, bool) {
	dir := strconv.Itoa(pid)
	if _, state, err := p.start(pid); err != nil || state != "Z" {
		return p.path(dir, "environ"), !errors.Is(err, fs.ErrNotExist)
	}
	threads, _ := os.ReadDir(p.path(dir, "task"))
	for _, thread := range threads {
		if thread.Name() != dir {
			return p.path(dir, "task", thread.Name(), "environ"), true
		}
	}
	return "", false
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
