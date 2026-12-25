package store

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	keptCommands = 20 // CONTEXT-20
	logTime      = "20060102T150405.000Z"
)

var (
	commandName   = regexp.MustCompile(`^[a-z][a-z-]*( [a-z-]+)*$`)
	operationName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// Logs makes the log files of one command. The first file makes its folder. Close removes those of older commands.
type Logs struct {
	context *Context
	command string

	mu     sync.Mutex
	folder string
	lock   *os.File // held while the command runs, so that no other one removes the folder
	count  int
}

// Logs starts the logs of a command. It needs no lock of the context, because `plan` also makes calls.
func (c *Context) Logs(command string) *Logs { return &Logs{context: c, command: command} }

// New makes the log of one call. Name is what a record holds. The caller writes only text without secret values
// (SECRETS-12), and closes the file.
func (l *Logs) New(unit, operation string) (file *os.File, name string, err error) {
	if !unitName.MatchString(unit) || !operationName.MatchString(operation) || !commandName.MatchString(l.command) {
		return nil, "", fmt.Errorf("no log can have the names %q, %q and %q", l.command, unit, operation)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.folder == "" {
		if err := l.begin(); err != nil {
			return nil, "", err
		}
	}
	l.count++
	name = fmt.Sprintf("%s/%04d-%s-%s.log", l.folder, l.count, slug(unit), operation)
	file, err = openPrivate(l.context.LogPath(name), unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_APPEND)
	if err != nil {
		return nil, "", err
	}
	if _, err = fmt.Fprintf(file, "# bootwright %s | %s | %s | %s\n", l.command, unit, operation, time.Now().UTC().Format(time.RFC3339)); err != nil {
		file.Close()
		return nil, "", err
	}
	return file, name, nil
}

// Close says that the command has ended, and removes the logs of commands before the last 20. When that fails, the next
// command tries again.
func (l *Logs) Close() { l.end(func() { _ = l.context.pruneLogs() }) }

// Drop is Close for a command that only read the platform, and ended well: its logs go. So they never hide how a unit was
// built, and no older logs go because of them.
func (l *Logs) Drop() { l.end(func() { _ = os.RemoveAll(l.context.LogPath(l.folder)) }) }

// end does the last work while the folder is still in use for others.
func (l *Logs) end(last func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lock != nil {
		last()
		l.lock.Close()
		l.lock = nil
	}
}

func (l *Logs) begin() error {
	for {
		commands, err := os.ReadDir(l.context.path("logs"))
		if err != nil {
			return err
		}
		// The names keep the order of the commands, also when the clock went back.
		now := time.Now().UTC()
		if n := len(commands); n > 0 {
			before, _, _ := strings.Cut(commands[n-1].Name(), "-")
			if last, err := time.Parse(logTime, before); err == nil && !now.After(last) {
				now = last.Add(time.Millisecond)
			}
		}
		folder := now.Format(logTime) + "-" + strings.ReplaceAll(l.command, " ", "-")
		err = os.Mkdir(l.context.LogPath(folder), 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue // another command has just begun too
		}
		if err != nil {
			return err
		}
		lock, err := os.Open(l.context.LogPath(folder))
		if err != nil {
			return err
		}
		if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
			lock.Close()
			return err
		}
		l.folder, l.lock = folder, lock
		return nil
	}
}

func (c *Context) pruneLogs() error {
	commands, err := os.ReadDir(c.path("logs"))
	if err != nil {
		return err
	}
	for _, old := range commands[:max(0, len(commands)-keptCommands)] {
		if path := c.LogPath(old.Name()); !inUse(path) {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
		}
	}
	return nil
}

// inUse says whether a process has the lock of a file or a folder.
func inUse(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return errors.Is(unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB), unix.EWOULDBLOCK)
}

// Log is one log file.
type Log struct {
	Name      string // for LogPath, and in a record
	Command   string
	Unit      string
	Operation string
	Started   time.Time
	Running   bool // the command has not ended
}

// LogPath gives the file of a log.
func (c *Context) LogPath(name string) string { return c.path("logs/" + name) }

// FindLogs lists the logs of a unit, or all for an empty name, oldest first.
func (c *Context) FindLogs(unit string) ([]Log, error) {
	commands, err := os.ReadDir(c.path("logs"))
	if err != nil {
		return nil, err
	}
	var logs []Log
	for _, command := range commands {
		files, err := os.ReadDir(c.LogPath(command.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue // another command removed it
		}
		if err != nil {
			return nil, err
		}
		running := inUse(c.LogPath(command.Name()))
		for _, file := range files {
			if l, there := c.readLog(command.Name() + "/" + file.Name()); there && (unit == "" || l.Unit == unit) {
				l.Running = running
				logs = append(logs, l)
			}
		}
	}
	slices.SortStableFunc(logs, func(a, b Log) int { return cmp.Compare(a.Name, b.Name) })
	return logs, nil
}

// readLog takes what the first line says. A cut line leaves the members empty: the log can still be shown. One that is
// gone, or that has nothing in it yet, is not there.
func (c *Context) readLog(name string) (l Log, there bool) {
	l.Name = name
	f, err := openPrivate(c.LogPath(name), unix.O_RDONLY)
	if err != nil {
		return l, !errors.Is(err, fs.ErrNotExist)
	}
	defer f.Close()
	line, _ := bufio.NewReaderSize(f, 4096).ReadString('\n')
	if fields := strings.Split(strings.TrimSpace(line), " | "); len(fields) == 4 {
		l.Command, l.Unit, l.Operation = strings.TrimPrefix(fields[0], "# bootwright "), fields[1], fields[2]
		l.Started, _ = time.Parse(time.RFC3339, fields[3])
	}
	return l, line != ""
}
