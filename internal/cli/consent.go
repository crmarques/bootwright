package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"golang.org/x/term"

	"github.com/crmarques/bootwright/internal/fail"
)

func (s *session) hasTerminal() bool { return s.In != nil && term.IsTerminal(int(s.In.Fd())) }

func noConsent(format string, args ...any) error {
	return fail.New("safety.no-consent", format, args...)
}

// confirmed refuses the name of another context, also when nothing gets lost (SAFETY-86).
func (s *session) confirmed(context string) error {
	if s.has("--confirm") && s.get("--confirm") != context {
		return noConsent("`--confirm` names the context %s, but this is %s", s.get("--confirm"), context)
	}
	return nil
}

// agree asks for `yes` after the command has said what it will do (SAFETY-85). A command that lost no data after all
// takes the stronger answer too.
func (s *session) agree() error {
	if s.has("--yes") || s.has("--confirm") {
		return nil
	}
	if !s.hasTerminal() {
		return noConsent("there is no terminal for the question; `--yes` answers it")
	}
	answer, err := s.ask("Type yes to go on: ", false)
	if err == nil && string(answer) != "yes" {
		err = noConsent("the answer was not yes, so nothing was changed")
	}
	return err
}

func writeLoss(w io.Writer, lost []string) {
	if len(lost) == 0 {
		return
	}
	fmt.Fprintln(w, "\nThis gets lost, and nothing brings it back:")
	for _, one := range lost {
		fmt.Fprintf(w, "  %s\n", line(one))
	}
}

// allowLoss shows what gets lost and asks for the name of the context (SAFETY-86).
func (s *session) allowLoss(context string, lost []string) error {
	writeLoss(s.err, lost)
	if s.has("--confirm") {
		return s.confirmed(context)
	}
	if !s.hasTerminal() {
		return noConsent("there is no terminal for the question; `--confirm %s` answers it", context)
	}
	answer, err := s.ask(fmt.Sprintf("Type the name of the context (%s) to go on: ", context), false)
	if err == nil && string(answer) != context {
		err = noConsent("the answer was not %s, so nothing was changed", context)
	}
	return err
}

// ask reads one line from the terminal, for a secret value without showing it (CLI-7). After an interrupt the terminal
// is as before.
func (s *session) ask(question string, hidden bool) ([]byte, error) {
	fd := int(s.In.Fd())
	before, err := term.GetState(fd)
	if err != nil {
		return nil, err
	}
	fmt.Fprint(s.err, question)
	text, err := s.wait(func() ([]byte, error) {
		if hidden {
			return term.ReadPassword(fd)
		}
		line := make([]byte, 4096) // a terminal gives one line at a time
		n, err := s.In.Read(line)
		return bytes.TrimSpace(line[:n]), err
	})
	if hidden || err != nil {
		fmt.Fprintln(s.err)
	}
	if s.ctx.Err() != nil {
		term.Restore(fd, before)
		return nil, context.Cause(s.ctx)
	}
	if err != nil {
		return nil, noConsent("the terminal gave no answer: %v", err)
	}
	return text, nil
}

// wait gives what a function reads, or the interrupt. The reading itself only ends with the program.
func (s *session) wait(read func() ([]byte, error)) ([]byte, error) {
	type answer struct {
		text []byte
		err  error
	}
	given := make(chan answer, 1)
	go func() {
		text, err := read()
		given <- answer{text, err}
	}()
	select {
	case a := <-given:
		return a.text, a.err
	case <-s.ctx.Done():
		return nil, context.Cause(s.ctx)
	}
}
