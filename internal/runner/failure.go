package runner

import (
	"strconv"
	"strings"

	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/nativeexec"
)

// PlayError is a play that ended without a verified result. Its message
// starts with Bootwright's own words, so an adapter reason shaped like a
// diagnostic code is never read as one. Reason and warning codes come from
// the adapter: HostText keeps them only as bounded printable ASCII and the
// printer escapes them under OUTPUT-26. Stop is the censored callback's
// stopped record: the task, role and host that ended the play (OUTPUT-33).
// Native is a module's refusal, lent values redacted.
type PlayError struct {
	// Ending is zero for a package play, which has no result protocol.
	Ending   protocol.Kind
	Exit     string
	Failure  error
	Reason   protocol.Text
	Warnings []protocol.Text
	Stop     *protocol.Stop
	Native   *protocol.NativeError
}

func (e *PlayError) ActionCause() string { return e.Error() }

func (e *PlayError) Error() string {
	var b strings.Builder
	var facts []string
	if e.Ending == 0 {
		b.WriteString("package playbook failed")
	} else {
		b.WriteString("playbook did not return verified evidence")
		facts = append(facts, e.Ending.String())
	}
	if e.Exit != "" {
		facts = append(facts, e.Exit)
	}
	if len(facts) > 0 {
		b.WriteString(" (" + strings.Join(facts, ", ") + ")")
	}
	if s := e.Stop; s != nil {
		b.WriteString("; task: " + s.Task)
		if s.Role != "" {
			b.WriteString(" (role " + s.Role + ")")
		}
		b.WriteString(" " + s.Kind + " on host " + s.Host)
		if s.Message != "" {
			b.WriteString(": " + s.Message)
		}
	}
	if e.Failure != nil {
		b.WriteString("; failure: " + e.Failure.Error())
	}
	if !e.Reason.Empty() {
		b.WriteString("; reason: " + e.Reason.Render())
	}
	if n := e.Native; n != nil {
		b.WriteString("; " + n.Coordinate.Render() + ": " + n.Cause.Render())
	}
	if len(e.Warnings) > 0 {
		codes := make([]string, len(e.Warnings))
		for i, code := range e.Warnings {
			codes[i] = code.Render()
		}
		b.WriteString("; warnings: " + strings.Join(codes, ", "))
	}
	return b.String()
}

// StopMessage is the bounded message of the failed task that ended the play.
func (e *PlayError) StopMessage() string {
	if e.Stop == nil {
		return ""
	}
	return e.Stop.Message
}

// Unwrap exposes only a failure the runner's own judge named.
func (e *PlayError) Unwrap() error { return e.Failure }

func playFailure(ending protocol.Ending, refused protocol.Text) *PlayError {
	e := &PlayError{Ending: ending.Kind, Exit: ending.Exit, Failure: ending.Failure, Reason: protocol.NewText(ending.Reason)}
	if ending.Reason == "" {
		e.Reason = refused
	}
	for _, warning := range ending.Warnings {
		e.Warnings = append(e.Warnings, protocol.NewText(warning.Code))
	}
	return e
}

func packageFailure(ended nativeexec.Result) *PlayError {
	exit := map[nativeexec.Outcome]string{
		nativeexec.StartFailed: "not started", nativeexec.Cancelled: "canceled",
		nativeexec.Deadline: "deadline exceeded", nativeexec.Lingered: "output held past exit",
	}[ended.Outcome]
	switch {
	case ended.Outcome == nativeexec.Signalled:
		exit = "signal " + ended.Signal.String()
	case ended.Outcome == nativeexec.Exited:
		exit = "exit status " + strconv.Itoa(ended.ExitCode)
	}
	return &PlayError{Exit: exit}
}
