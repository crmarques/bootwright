package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store"
)

// Commit is the commit of this build. The Makefile sets it.
var Commit = "unknown"

// The exit codes (OUTPUT-12).
const (
	exitFailed      = 1
	exitRefused     = 2
	exitDifferent   = 3
	exitInterrupted = 130
)

// Program is what every command gets from outside. A test gives a folder as host and a function that never becomes root.
type Program struct {
	In       *os.File
	Out, Err io.Writer
	Files    fs.FS // of the build
	Render   fs.FS // Helm and Kustomize, compressed
	Host     controller.Host
	User     int                       // the account that called, also behind sudo
	Proxy    call.Proxy                // of the shell, for a command without a context (CLI-38)
	Become   func(args []string) error // starts the command again as root; nil when it is root already
}

// Main runs the program with the real host, and gives the exit code.
func Main(args []string) int {
	p := Program{Files: bootwright.Files, Render: bootwright.Render, In: os.Stdin, Out: os.Stdout, Err: os.Stderr, User: os.Getuid(), Become: becomeRoot}
	if os.Geteuid() == 0 {
		p.User, p.Become = caller(), nil
		if err := cleanEnvironment(); err != nil {
			return p.session(context.Background(), args).finish(err)
		}
	}
	p.Proxy = shellProxy()
	return p.untilSignal(args)
}

// untilSignal runs one command that an interrupt ends in good order.
func (p Program) untilSignal(args []string) int {
	signals := []os.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // nohup
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	// The reader of a pipe can go away. That must not end the work on a platform.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	return p.Run(ctx, args)
}

// session is one run of one command.
type session struct {
	Program
	*typed
	ctx  context.Context
	out  *cleaner // the result
	err  *cleaner // questions, progress and errors
	json bool

	context *store.Context // of a command that needs one
	writer  *store.Writer  // the same, for one that changes it
	changed string         // the name of a context that this command made or deleted
	atEnd   []func()

	result any       // of `-o json`
	notes  fail.List // what the operator should know, and no error
	code   int       // when nothing failed
	began  bool      // something can have changed, so an error is no refusal any more
	checks bool      // a finding is the result of the command, and no refusal

	keepLogs bool // of a look at the platform, because something went wrong
}

func (p Program) session(ctx context.Context, args []string) *session {
	return &session{Program: p, typed: &typed{}, ctx: ctx, json: wantsJSON(args), out: &cleaner{to: p.Out}, err: &cleaner{to: p.Err}}
}

// Run runs one command and gives its exit code.
func (p Program) Run(ctx context.Context, args []string) int {
	s := p.session(ctx, args)
	err := s.start(args)
	if fail.Code(err) == "safety.no-consent" && !s.began {
		s.writer = nil // nothing was changed, so the command only read (CONTEXT-20)
	} else if err != nil || s.code == exitFailed {
		s.keepLogs = true
	}
	for _, end := range slices.Backward(s.atEnd) {
		end()
	}
	s.keepTimer(err)
	return s.finish(err)
}

func (s *session) start(args []string) error {
	t, err := parse(commands(), args)
	if s.typed = t; err != nil {
		return err
	}
	if t.help {
		text := t.helpText()
		s.show(text, func(w io.Writer) { io.WriteString(w, text) })
		return nil
	}
	if t.needs >= rootOnly || t.usesContext() {
		if s.Become != nil {
			return s.Become(args)
		}
		if t.needs != rootOnly {
			if err := s.Host.Ready(); err != nil {
				return err
			}
		}
	}
	if t.usesContext() {
		if s.context, err = s.store().Open(s.get("--context")); err != nil {
			return err
		}
		if err = s.confirmed(s.context.Name); err != nil {
			return err
		}
	}
	if t.needs == toWrite { // no other command changes it while a question waits, so what was shown stays true (SAFETY-88)
		if s.writer, err = s.context.Lock(s.name); err != nil {
			return err
		}
		s.atEnd = append(s.atEnd, s.writer.Unlock)
	}
	return t.run(s)
}

// finish shows notes and errors, and decides about the exit code.
func (s *session) finish(err error) int {
	code, problems := s.code, findings(err)
	switch {
	case err == nil:
	case s.ctx.Err() != nil:
		code = exitInterrupted
		problems = slices.DeleteFunc(problems, func(e *fail.Error) bool { return e.Code == "internal" }) // it only says so
	case s.began || fail.Code(err) == "internal":
		code = exitFailed
	case s.checks:
		code = exitDifferent
	default:
		code = exitRefused
	}
	s.withNext(problems)
	s.withNext(s.notes)
	if s.json {
		s.writeJSON(code, problems)
	} else {
		writeProblems(s.err, "note", s.notes)
		writeProblems(s.err, "error", problems)
		if code == exitInterrupted {
			fmt.Fprintln(s.err, "Interrupted.")
		}
	}
	if s.out.failed != nil && code == 0 {
		code = exitFailed
		if !errors.Is(s.out.failed, syscall.EPIPE) {
			fmt.Fprintf(s.err, "error: the output cannot be written: %v\n", s.out.failed)
		}
	}
	return code
}

// interrupted says whether an error only comes from the interrupt.
func interrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil && fail.Code(err) == "internal"
}

// withNext gives each error without a next command the one that the specs name for its code. They say to run `apply`
// again, and here stands the command that ran. After `plan` it stays `apply`, because that is what `plan` was asked for.
func (s *session) withNext(list fail.List) {
	for _, e := range list {
		if e.Next == "" {
			e.Next = remedy(e.Code)
			if s.command != nil && s.name != "plan" {
				e.Next = strings.NewReplacer("run `apply` again", "run `"+s.name+"` again", "repeat `apply`", "repeat `"+s.name+"`").Replace(e.Next)
			}
		}
	}
}

// findings gives everything inside an error, also of several that were joined.
func findings(err error) fail.List {
	many, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return fail.All(err)
	}
	var list fail.List
	for _, one := range many.Unwrap() {
		list = append(list, findings(one)...)
	}
	return list
}
