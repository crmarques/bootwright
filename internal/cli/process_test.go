package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/store"
)

// With this variable the test program is Bootwright for a controller in a folder. So a test can interrupt a command
// that otherwise needs root. The real program has no such switch.
const asProgram = "TEST_CONTROLLER_ROOT"

func TestMain(m *testing.M) {
	if root := os.Getenv(asRoot); root != "" {
		fmt.Fprintln(os.Stderr, enter(root, os.Args[1:]))
		os.Exit(99)
	}
	root := os.Getenv(asProgram)
	if root == "" {
		os.Exit(m.Run())
	}
	b := Program{Files: os.DirFS(root + "/build"), Render: os.DirFS(root + "/build"), In: os.Stdin, Out: os.Stdout, Err: os.Stderr,
		Host: controller.Host{Root: root, Owner: os.Getuid()}, User: os.Getuid()}
	if os.Args[1] == "show-progress" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT)
		defer stop()
		s := &session{Program: b, typed: &typed{command: &command{}}, ctx: ctx, out: &cleaner{to: b.Out}, err: &cleaner{to: b.Err}}
		s.code = s.finish(showProgress(s))
		os.Exit(s.code)
	}
	os.Exit(b.untilSignal(os.Args[1:]))
}

// process prepares a command of the bench as a process of its own.
func (b *bench) process(args ...string) *exec.Cmd {
	b.t.Helper()
	if _, err := os.Stat(b.root + "/build"); err != nil {
		ok(b.t, os.CopyFS(b.root+"/build", b.Files))
	}
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = []string{asProgram + "=" + b.root}
	return cmd
}

// pseudoTerminal gives both ends of one: what a person sees and types, and what a program has.
func pseudoTerminal(t *testing.T) (person, program *os.File) {
	t.Helper()
	person, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	ok(t, err)
	fd := int(person.Fd())
	ok(t, unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0))
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	ok(t, err)
	program, err = os.OpenFile("/dev/pts/"+strconv.Itoa(number), os.O_RDWR|unix.O_NOCTTY, 0)
	ok(t, err)
	ok(t, unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80}))
	t.Cleanup(func() { person.Close(); program.Close() })
	return person, program
}

func echoes(t *testing.T, terminal *os.File) bool {
	t.Helper()
	state, err := unix.IoctlGetTermios(int(terminal.Fd()), unix.TCGETS)
	ok(t, err)
	return state.Lflag&unix.ECHO != 0
}

func until(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not in 20 seconds: " + what)
		}
	}
}

// screen reads everything that a person sees.
type screen struct {
	*os.File
	seen  bytes.Buffer
	lines chan []byte
}

func (s *screen) wait(t *testing.T, text string) {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for !strings.Contains(s.seen.String(), text) {
		select {
		case data := <-s.lines:
			s.seen.Write(data)
		case <-timeout:
			t.Fatalf("no %q in %q", text, s.seen.String())
		}
	}
}

func watch(person *os.File) *screen {
	s := &screen{File: person, lines: make(chan []byte, 1000)}
	go func() {
		for {
			data := make([]byte, 4096)
			n, err := person.Read(data)
			if s.lines <- data[:n]; err != nil {
				return
			}
		}
	}()
	return s
}

func (b *bench) onTerminal(args ...string) (*exec.Cmd, *screen, *os.File) {
	b.t.Helper()
	person, program := pseudoTerminal(b.t)
	cmd := b.process(args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = program, program, program
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	ok(b.t, cmd.Start())
	b.t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd, watch(person), program
}

// Proves: SAFETY-85, SAFETY-86, OUTPUT-12
func TestQuestionsOnATerminal(t *testing.T) {
	b := newBench(t)
	init := []string{"context", "init", "--name", "demo", "--repository", b.repo}
	for typed, code := range map[string]int{"no\n": 2, "\x03": 130, "\x04": 2} {
		cmd, screen, program := b.onTerminal(init...)
		screen.wait(t, "Type yes to go on: ")
		_, err := screen.WriteString(typed)
		ok(t, err)
		_ = cmd.Wait()
		if got := cmd.ProcessState.ExitCode(); got != code || !echoes(t, program) {
			t.Errorf("%q: exit code %d, want %d", typed, got, code)
		}
		if entries, _ := os.ReadDir(b.Host.Base() + "/contexts"); len(entries) > 0 {
			t.Fatalf("%q made a context", typed)
		}
	}
	cmd, screen, _ := b.onTerminal(init...)
	screen.wait(t, "Type yes to go on: ")
	_, err := screen.WriteString("yes\n")
	ok(t, err)
	ok(t, cmd.Wait())
	b.want("context use --name demo --yes", 0)

	cmd, screen, _ = b.onTerminal("context", "delete", "--name", "demo")
	screen.wait(t, "Type the name of the context (demo) to go on: ")
	_, err = screen.WriteString("yes\n")
	ok(t, err)
	if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 2 {
		t.Error("yes deletes a context")
	}
}

// Proves: SECRETS-46, CLI-7
func TestASecretIsTypedWithoutEcho(t *testing.T) {
	b := newBench(t)
	c := b.context()
	cmd, screen, program := b.onTerminal("secret", "set", "--name", "hardware", "--yes")
	for _, line := range []string{"username", "password"} {
		screen.wait(t, "Value "+line+": ")
		until(t, "no echo", func() bool { return !echoes(t, program) })
		_, err := screen.WriteString("typed-" + line + "\n")
		ok(t, err)
	}
	ok(t, cmd.Wait())
	screen.wait(t, "Next: ")
	ring, err := c.Keyring()
	ok(t, err)
	if parts := ring["Secret/hardware"].Parts; string(parts["password"]) != "typed-password" || string(parts["username"]) != "typed-username" {
		t.Errorf("%q", parts)
	}
	if strings.Contains(screen.seen.String(), "typed-") || !echoes(t, program) {
		t.Errorf("%q", screen.seen.String())
	}

	cmd, screen, program = b.onTerminal("secret", "set", "--name", "forge-token", "--yes")
	screen.wait(t, "Value: ")
	until(t, "no echo", func() bool { return !echoes(t, program) })
	_, err = screen.WriteString("\x03")
	ok(t, err)
	if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 130 || !echoes(t, program) {
		t.Error("after an interrupt:", cmd.ProcessState, "echo:", echoes(t, program))
	}
	if ring, _ = c.Keyring(); len(ring) != 1 {
		t.Error("an interrupted question gave a value")
	}
}

// Proves: SAFETY-86, SAFETY-88
func TestAChangeWhileTheQuestionWaits(t *testing.T) {
	b := newBench(t)
	c := b.context()
	cmd, screen, _ := b.onTerminal("context", "delete", "--name", "demo", "--abandon")
	screen.wait(t, "Type the name of the context (demo) to go on: ")
	w, err := c.Lock("apply")
	ok(t, err)
	_, err = w.MarkApply(t.Context(), b.git("rev-parse", "HEAD"), map[string]string{"Machine/store-01": "x"})
	ok(t, err)
	ok(t, w.Put(store.Record{Unit: "Machine/store-01", State: store.Working, Built: store.Source{Commit: b.git("rev-parse", "HEAD"), Digest: "x"}}))
	w.Unlock()
	_, err = screen.WriteString("demo\n")
	ok(t, err)
	if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 2 {
		t.Error(cmd.ProcessState)
	}
	screen.wait(t, "safety.no-consent: another command changed the context demo")
	if records, err := c.Records(); err != nil || len(records) != 1 {
		t.Error("the context is gone:", err)
	}
	b.want("context delete --name demo --abandon --confirm demo", 0)

	first := b.context()
	cmd, screen, _ = b.onTerminal("context", "delete", "--name", "demo")
	screen.wait(t, "Type the name of the context (demo) to go on: ")
	b.want("context delete --name demo --confirm demo", 0)
	second := b.context()
	_, err = screen.WriteString("demo\n")
	ok(t, err)
	if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 2 {
		t.Error(cmd.ProcessState)
	}
	if now, err := (store.Store{Base: b.Host.Base(), User: b.User}).Open("demo"); err != nil || now.ID != second.ID || now.ID == first.ID {
		t.Error("another context with the same name is gone:", err)
	}
}

// Proves: CONTROLLER-54
func TestAPipeIsNoFile(t *testing.T) {
	b := newBench(t)
	b.context()
	pipe := filepath.Join(b.root, "pipe")
	ok(t, unix.Mkfifo(pipe, 0o600))
	cmd := b.process("secret", "set", "--name", "forge-token", "--yes", "--from-file", pipe)
	var complaint bytes.Buffer
	cmd.Stderr = &complaint
	ok(t, cmd.Start())
	hangs := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
	defer hangs.Stop()
	if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 2 || !strings.Contains(complaint.String(), "is no regular file") {
		t.Error(cmd.ProcessState, complaint.String())
	}
}

// Proves: OUTPUT-12, OUTPUT-2
func TestAnInterruptEndsACommand(t *testing.T) {
	b := newBench(t)
	c := b.context()
	for _, signal := range []os.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP} {
		cmd := b.process("secret", "set", "--name", "forge-token", "--yes")
		input, err := cmd.StdinPipe() // nothing ever comes
		ok(t, err)
		complaint, err := cmd.StderrPipe()
		ok(t, err)
		ok(t, cmd.Start())
		text := make([]byte, 4096)
		n, err := complaint.Read(text)
		ok(t, err)
		if !strings.HasPrefix(string(text[:n]), "This stores the value of Secret/forge-token") {
			t.Errorf("%q", text[:n])
		}
		ok(t, cmd.Process.Signal(signal))
		rest, err := io.ReadAll(complaint)
		ok(t, err)
		if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 130 || !strings.HasSuffix(string(rest), "Interrupted.\n") {
			t.Errorf("%s: %v %q", signal, cmd.ProcessState, rest)
		}
		input.Close()
	}
	if ring, err := c.Keyring(); err != nil || len(ring) != 0 {
		t.Error("an interrupted command stored a value:", err)
	}
}

// The real program, as `make build` makes it.
//
// Proves: OUTPUT-1, OUTPUT-2, OUTPUT-12, INPUT-15
func TestTheBuiltProgram(t *testing.T) {
	program := filepath.Join(t.TempDir(), "bootwright")
	build := exec.Command("go", "build", "-buildvcs=false", "-ldflags", "-X github.com/crmarques/bootwright/internal/cli.Commit=0123456789ab", "-o", program, "../../cmd/bootwright")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	run := func(code int, args ...string) (string, string) {
		t.Helper()
		var out, complaint bytes.Buffer
		cmd := exec.Command(program, args...)
		cmd.Stdout, cmd.Stderr = &out, &complaint
		_ = cmd.Run()
		if got := cmd.ProcessState.ExitCode(); got != code {
			t.Errorf("%v: exit code %d, want %d\n%s%s", args, got, code, out.String(), complaint.String())
		}
		return out.String(), complaint.String()
	}
	if out, _ := run(0, "version"); !strings.HasPrefix(out, "bootwright 0123456789ab (go") {
		t.Error(out)
	}
	if out, complaint := run(2, "nothing"); out != "" || !strings.HasPrefix(complaint, "error cli.usage: ") {
		t.Errorf("%q %q", out, complaint)
	}
	if out, complaint := run(2, "context", "use", "-o", "json"); complaint != "" || document(t, out)["exitCode"] != 2.0 {
		t.Errorf("%q %q", out, complaint)
	}
	for _, args := range [][]string{{"--help"}, {"explain", "--code", "build.locked", "-o", "json"}} {
		read, write, err := os.Pipe()
		ok(t, err)
		read.Close()
		cmd := exec.Command(program, args...)
		var complaint bytes.Buffer
		cmd.Stdout, cmd.Stderr = write, &complaint
		_ = cmd.Run()
		write.Close()
		if !cmd.ProcessState.Exited() || cmd.ProcessState.ExitCode() != 1 || complaint.Len() > 0 {
			t.Errorf("%v into a closed pipe: %v %q", args, cmd.ProcessState, complaint.String())
		}
	}
	if out, _ := run(0, "validate", "--repository", "testdata/input"); !strings.HasPrefix(out, "The input is valid.") {
		t.Error(out)
	}
	bad := t.TempDir()
	write(t, bad+"/input-files/x.yaml", "kind: [", 0o644)
	if out, _ := run(3, "validate", "-o", "json", "--repository", bad); document(t, out)["exitCode"] != 3.0 {
		t.Error(out)
	}
}
