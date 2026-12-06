package privilege

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Invocation is what the process boundary acquired for one command that must
// cross into root. OutputTerminal and ErrorTerminal are set only when that
// stream is a terminal.
type Invocation struct {
	JSON                          bool
	Arguments                     []string
	Route                         controller.Route
	Terminal                      string
	Input                         io.Reader
	Output, Error                 io.Writer
	InputTerminal                 bool
	OutputTerminal, ErrorTerminal *os.File
	// Session marks a command whose exit status is an SSH session's, which
	// is the remote command's once the child ran.
	Session bool
	// SecretStdin names the Secret a secret set reads from standard input.
	SecretStdin     string
	SecretOutput    bool
	EnrollmentInput bool
	DelegatedEntry  string
}

// Elevator relaunches one invocation as root through the qualified sudo and
// decides what its end reports.
type Elevator struct {
	Executable, Sudo func() (string, error)
	Executor         Executor
	Delay            Delay
	Accounts         AccountResolver
}

// Outcome is how an elevated invocation ends. A nil Diagnostic leaves the
// child's own result standing; otherwise the supervisor reports it with
// ExitCode.
type Outcome struct {
	ExitCode   int
	Diagnostic *diagnostics.Diagnostic
}

func (e Elevator) Run(ctx context.Context, invocation Invocation) Outcome {
	executable, err := e.Executable()
	if err != nil {
		diagnostic := diagnostics.Diagnostic{Severity: "error", Code: "runtime.privilege", Message: "invocation executable cannot be verified"}
		if reported := diagnostics.Of(err); len(reported) == 1 {
			diagnostic = reported[0]
		}
		return Outcome{ExitCode: 1, Diagnostic: &diagnostic}
	}
	sudo, err := e.Sudo()
	if err != nil {
		return Outcome{ExitCode: 1, Diagnostic: &diagnostics.Diagnostic{Severity: "error", Code: "runtime.privilege", Message: "sudo is unavailable; run Bootwright as root"}}
	}
	noninteractive := !invocation.InputTerminal
	interactive := !invocation.JSON && !noninteractive
	output := &countingWriter{writer: invocation.Output}
	// Without a terminal sudo cannot prompt, so its refusal text carries no
	// operator action until the child proves it started.
	errorStream := newStartFilter(invocation.Error, invocation.JSON, noninteractive)
	options := SudoOptions{Executable: executable, Sudo: sudo, Executor: e.Executor, Delay: e.Delay, NonInteractive: noninteractive, Quiet: invocation.JSON, Assignments: RouteAssignments(invocation.Route), SecretStdin: invocation.SecretStdin, SecretOutput: invocation.SecretOutput, EnrollmentInput: invocation.EnrollmentInput, DelegatedEntry: invocation.DelegatedEntry, Input: invocation.Input, Output: output, Error: errorStream}
	if interactive {
		// Sudo relays the terminal only while the child inherits it on stdin
		// and stdout; behind a pipe it parks the child in the background of a
		// new pseudo-terminal until the child claims it through job control.
		// The child runs the operator's SSH sessions, so it keeps the caller's
		// terminal identity.
		options.Terminal = invocation.Terminal
		if invocation.OutputTerminal != nil {
			options.Output = invocation.OutputTerminal
		}
		if invocation.ErrorTerminal != nil {
			options.Error = invocation.ErrorTerminal
		}
	}
	code, err := NewSupervisor(options).Run(ctx, invocation.Arguments)
	errorStream.Close()
	var logged *InputLogged
	if errors.As(err, &logged) {
		return inputLoggedRefusal(logged)
	}
	var unproven *InputUnproven
	if errors.As(err, &unproven) {
		return inputUnprovenRefusal(unproven)
	}
	var outputLogged *OutputLogged
	if errors.As(err, &outputLogged) {
		return outputLoggedRefusal(outputLogged)
	}
	var outputUnproven *OutputUnproven
	if errors.As(err, &outputUnproven) {
		return outputUnprovenRefusal(outputUnproven)
	}
	outcome := conclude(elevationRun{
		json: invocation.JSON, interactive: interactive, failed: err != nil,
		interrupted: ExitCode(ctx, 0) != 0, code: code, wrote: output.bytes != 0,
		session: invocation.Session, denied: e.denied(ctx, errorStream, code, executable),
	}, errorStream)
	if outcome.Diagnostic == nil {
		errorStream.release()
	}
	return outcome
}

type elevationRun struct {
	json, interactive, failed, interrupted, wrote, session, denied bool
	code                                                           int
}

func (e Elevator) denied(ctx context.Context, stderr *startFilter, code int, executable string) bool {
	if code != 1 || stderr.started || stderr.seenCount == 0 || e.Accounts == nil {
		return false
	}
	account, err := e.Accounts.Resolve(ctx)
	if err != nil {
		return false
	}
	prefix := "Sorry, user " + account.Name + " is not allowed to execute '" + executable
	for _, line := range strings.Split(string(stderr.seen), "\n") {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func policyDenial() *diagnostics.Diagnostic {
	return &diagnostics.Diagnostic{Severity: "error", Code: "runtime.privilege", Remediation: policyRemedy,
		Message: "sudo's policy does not allow the invoking account to re-execute Bootwright as root"}
}

// conclude decides what an ended elevation reports. Sudo exits 1 for its own
// refusals and shares the child's standard error, so only the child's start
// announcement separates a refusal from a child that ran and failed. Every
// report written here exits 130 for an interrupt and 1 otherwise, whatever
// status the child or the interrupting signal carried; every other ending
// exits with the status sudo returned, the child's own once it ran, so a JSON
// document's exitCode is the process's status after any signal.
func conclude(run elevationRun, stderr *startFilter) Outcome {
	if run.session {
		return concludeSession(run, stderr)
	}
	switch {
	case run.interrupted && !run.failed && run.code > 128 && run.code != 130:
		if run.wrote {
			return Outcome{ExitCode: 130}
		}
		return interruption()
	case run.failed && run.wrote:
		if run.code == 0 {
			return Outcome{ExitCode: 1}
		}
		return Outcome{ExitCode: run.code}
	case run.failed && run.interrupted:
		return interruption()
	case run.failed:
		return Outcome{ExitCode: 1, Diagnostic: &diagnostics.Diagnostic{Severity: "error", Code: "runtime.privilege", Message: "sudo invocation failed"}}
	case run.denied && !run.interrupted:
		return Outcome{ExitCode: run.code, Diagnostic: policyDenial()}
	case run.code == 0 || run.wrote || run.interactive:
		return Outcome{ExitCode: run.code}
	case run.json && run.interrupted:
		return interruption()
	case run.json && stderr.started:
		return Outcome{ExitCode: 1, Diagnostic: &diagnostics.Diagnostic{Severity: "error", Code: "runtime.internal", Message: "the elevated command exited with status " + strconv.Itoa(run.code) + " without a result"}}
	case run.json:
		return authorizationRefusal(stderr.held)
	case stderr.started || stderr.other:
		return Outcome{ExitCode: run.code}
	case run.interrupted:
		return interruption()
	case run.code == 1 && stderr.count != 0:
		return authorizationRefusal(stderr.held)
	}
	return Outcome{ExitCode: run.code}
}

// concludeSession decides what an ended session elevation reports. Once sudo
// ran the child, the child's status is the session's and nothing replaces it,
// an interrupt included. A sudo that failed, or that a noninteractive
// invocation saw exit 1 before the child announced its start, refused before
// the session opened, so it exits 255, the SSH client's own failure status,
// rather than a status a remote command could have returned; an interrupt that
// stopped sudo keeps 130. Only held lines are reported in sudo's place: any
// other line it wrote, such as a sudoers denial, already reached standard
// error. An interactive invocation hands sudo the terminal, where the child
// announces nothing, so sudo's own refusal there keeps its status, 1.
func concludeSession(run elevationRun, stderr *startFilter) Outcome {
	switch {
	case run.failed && run.interrupted && !run.wrote:
		return interruption()
	case run.failed && run.wrote:
		return Outcome{ExitCode: 255}
	case run.failed:
		return Outcome{ExitCode: 255, Diagnostic: &diagnostics.Diagnostic{Severity: "error", Code: "runtime.privilege", Message: "sudo invocation failed"}}
	case run.denied && !run.interrupted:
		if run.interactive {
			return Outcome{ExitCode: run.code, Diagnostic: policyDenial()}
		}
		return Outcome{ExitCode: 255, Diagnostic: policyDenial()}
	case run.code != 1 || run.interactive || run.wrote || stderr.started:
		return Outcome{ExitCode: run.code}
	case !stderr.other && stderr.count != 0:
		refusal := authorizationRefusal(stderr.held)
		refusal.ExitCode = 255
		return refusal
	}
	return Outcome{ExitCode: 255}
}

const MediaURLInput = "the media URL"
const SSHPasswordInput = "the SSH login password"

func UnsupervisedSSHPassword() diagnostics.Diagnostic {
	return diagnostics.Diagnostic{Severity: "error", Code: "access.unavailable",
		Message:     "this sudo session's input logging policy was not verified for an SSH password prompt",
		Remediation: "run bootwright as the invoking user so Bootwright can check sudo policy, or use --ssh-id-file"}
}

func UnsupervisedInput(input string) diagnostics.Diagnostic {
	diagnostic := diagnostics.Diagnostic{Severity: "error", Code: "secret.input",
		Message:     "this root session was started by sudo, whose I/O logging policy for the value of " + inputSubject(input) + " read from standard input was not verified; nothing was read",
		Remediation: fileRemedy(input) + "; " + rootSessionRemedy}
	if api.ValidLexical(api.LexicalName, input) {
		diagnostic.Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Secret), Name: input}
	}
	return diagnostic
}

func UnsupervisedReveal() diagnostics.Diagnostic {
	return diagnostics.Diagnostic{Severity: "error", Code: "secret.output",
		Message:     "this root session was started by sudo, whose I/O logging policy for the secret material this command writes to standard output was not verified; nothing was read",
		Remediation: "run bootwright as the invoking user, without sudo, so Bootwright checks sudo's policy before it elevates; " + rootSessionRemedy}
}

func inputSubject(input string) string {
	if input == MediaURLInput || input == SSHPasswordInput {
		return input
	}
	return "Secret " + input
}

func fileRemedy(input string) string {
	if input == MediaURLInput {
		return "repeat the command with --from-url-file <path> in place of --from-url-file -"
	}
	if input == SSHPasswordInput {
		return "repeat the command with --ssh-id-file <path> in place of --ssh-ask-password"
	}
	return fileFlagRemedy
}

const (
	fileFlagRemedy    = "repeat the command with --value-file <path> or --password-file <path> in place of the standard-input flag"
	rootSessionRemedy = "or run it in a root login session sudo did not start (a console or SSH root login, or su -), since a command run through sudo, even from a sudo -i or sudo su - shell, is still subject to sudo's I/O log"
)

// inputLoggedRefusal reports, before anything was read, that sudo would log
// a Secret's standard input; it never logs a file flag's value.
func inputLoggedRefusal(logged *InputLogged) Outcome {
	diagnostic := diagnostics.Diagnostic{Severity: "error", Code: "secret.input",
		Message:     "this host's sudo policy sets " + logged.Option + ", so sudo's I/O log would record the value of " + inputSubject(logged.Secret) + " read from standard input; nothing was read",
		Remediation: fileRemedy(logged.Secret) + "; " + rootSessionRemedy}
	if api.ValidLexical(api.LexicalName, logged.Secret) {
		diagnostic.Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Secret), Name: logged.Secret}
	}
	return Outcome{ExitCode: 1, Diagnostic: &diagnostic}
}

// inputUnprovenRefusal reports, before anything was read, that sudo listed no
// policy, so whether it would log a Secret's standard input is unknown. A
// noninteractive invocation is sent to validate the credential first, which an
// interactive one already did.
func inputUnprovenRefusal(unproven *InputUnproven) Outcome {
	remediation := fileRemedy(unproven.Secret) + "; " + rootSessionRemedy
	if !unproven.Validated {
		remediation = "run sudo -v in this terminal so sudo can list its policy, then repeat the command; or " + fileRemedy(unproven.Secret) + "; " + rootSessionRemedy
	}
	diagnostic := diagnostics.Diagnostic{Severity: "error", Code: "secret.input",
		Message:     "sudo did not list its policy, so whether its I/O log would record the value of " + inputSubject(unproven.Secret) + " read from standard input is unknown; nothing was read",
		Remediation: remediation}
	if api.ValidLexical(api.LexicalName, unproven.Secret) {
		diagnostic.Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Secret), Name: unproven.Secret}
	}
	return Outcome{ExitCode: 1, Diagnostic: &diagnostic}
}

func outputLoggedRefusal(logged *OutputLogged) Outcome {
	return Outcome{ExitCode: 1, Diagnostic: &diagnostics.Diagnostic{Severity: "error", Code: "secret.output",
		Message:     "this host's sudo policy sets " + logged.Option + ", so sudo's I/O log would record the secret material this command writes to standard output; nothing was read",
		Remediation: "remove " + logged.Option + " from the sudo policy that matches this command; " + rootSessionRemedy}}
}

func outputUnprovenRefusal(unproven *OutputUnproven) Outcome {
	remediation := strings.TrimPrefix(rootSessionRemedy, "or ")
	if !unproven.Validated {
		remediation = "run sudo -v in this terminal so sudo can list its policy, then repeat the command; " + rootSessionRemedy
	}
	return Outcome{ExitCode: 1, Diagnostic: &diagnostics.Diagnostic{Severity: "error", Code: "secret.output",
		Message:     "sudo did not list its policy, so whether its I/O log would record the secret material this command writes to standard output is unknown; nothing was read",
		Remediation: remediation}}
}

func interruption() Outcome {
	return Outcome{ExitCode: 130, Diagnostic: &diagnostics.Diagnostic{Severity: "error", Code: "runtime.interrupted", Message: "operation interrupted"}}
}

// environmentRefusal opens the line sudo's sudoers policy logs when the rule
// that matched lets no command-line assignment through (validate_env_vars in
// plugins/sudoers/env.c). The supervisor runs sudo under the C locale, so the
// line is never translated.
const environmentRefusal = "sorry, you are not allowed to set the following environment variables"

// authorizationRefusal reports that sudo refused before the child started. The
// report replaces the lines the invocation held, so it carries them as its
// reason, and names the fix of the refusal they report.
func authorizationRefusal(held []byte) Outcome {
	message := "sudo authorization could not be obtained"
	var reasons []string
	for _, line := range strings.Split(string(held), "\n") {
		reason := strings.TrimPrefix(line, sudoLinePrefix)
		if reason == "" {
			continue
		}
		reasons = append(reasons, reason)
	}
	if len(reasons) != 0 {
		message += ": " + strings.Join(reasons, "; ")
	}
	return Outcome{ExitCode: 1, Diagnostic: &diagnostics.Diagnostic{Severity: "error", Code: "runtime.privilege", Message: message, Remediation: refusalRemedy(reasons)}}
}

// accountRemedy names what resolves without the account database: a local
// account, or a clean root login, whose root context selection is not the
// operator's, so it names the context.
const accountRemedy = "run Bootwright as a local account, or from a clean root login (su -, sudo su -, or a root SSH session) naming the context with --context"

// Admit verifies the invoking account before any root state is touched and
// arms the sudo parent guard. The guard belongs to the calling OS thread, so
// it runs on the caller's goroutine and the caller defers release after all
// command work. A refusal names the reason the account could not be verified.
func Admit(ctx context.Context, accounts AccountResolver, guard func(int) (func(), error)) (release func(), refusal *diagnostics.Diagnostic) {
	account, err := accounts.Resolve(ctx)
	if err != nil {
		message := "invoking account cannot be verified"
		var reason accountRefusal
		if errors.As(err, &reason) {
			message += ": " + reason.reason
		}
		return func() {}, &diagnostics.Diagnostic{Severity: "error", Code: "runtime.privilege", Message: message, Remediation: accountRemedy}
	}
	if account.SudoParentPID == 0 {
		return func() {}, nil
	}
	release, err = guard(account.SudoParentPID)
	if err != nil {
		return func() {}, &diagnostics.Diagnostic{Severity: "error", Code: "runtime.privilege", Message: "sudo parent lifetime cannot be guarded"}
	}
	return release, nil
}

// RouteAssignments names the variables the elevated child must see. Nothing
// is forwarded for direct access, so an ordinary setup crosses sudo unchanged.
func RouteAssignments(route controller.Route) []string {
	if !route.Configured() || route.Direct() {
		return nil
	}
	assignments := []string{"HTTPS_PROXY=" + route.HTTPSProxy()}
	if bypass := route.NoProxy(); len(bypass) != 0 {
		assignments = append(assignments, "NO_PROXY="+strings.Join(bypass, ","))
	}
	return assignments
}

// AmbientRoute qualifies the operator's proxy variables for an invocation that
// selected them, before sudo can prompt, so an unusable value costs nothing
// but a diagnostic.
func AmbientRoute(selected bool, lookup func(string) (string, bool)) (controller.Route, *diagnostics.Diagnostic) {
	if !selected {
		return controller.Route{}, nil
	}
	route, err := controller.RouteFromEnvironment(lookup)
	if err == nil {
		return route, nil
	}
	if reported := diagnostics.Of(err); len(reported) == 1 {
		return controller.Route{}, &reported[0]
	}
	return controller.Route{}, &diagnostics.Diagnostic{Severity: "error", Code: "controller.unsupported", Message: "the acquisition route is not qualified"}
}

// startAnnouncement is the one line an elevated child writes before anything
// else, so its supervisor can tell that the child started from a refusal sudo
// wrote on the same stream. It never begins with sudo's own prefix.
const startAnnouncement = "bootwright: elevated command started\n"

// AnnounceStart writes the start announcement when this process is the
// elevated child of a supervising Bootwright and its standard error is not a
// terminal, which the supervisor would not be filtering.
func AnnounceStart(w io.Writer, terminal bool) {
	root := os.Geteuid() == 0
	announceStart(w, terminal, root, !terminal && root && SupervisedChild())
}

func announceStart(w io.Writer, terminal, root, supervised bool) {
	if terminal || !root || !supervised {
		return
	}
	io.WriteString(w, startAnnouncement)
}

type countingWriter struct {
	writer io.Writer
	bytes  int
}

func (w *countingWriter) Write(data []byte) (int, error) {
	n, err := w.writer.Write(data)
	w.bytes += n
	return n, err
}

const (
	sudoLinePrefix = "sudo: "
	heldLineBytes  = 4096
	heldLineCount  = 16
)

type sudoLines int

const (
	passSudoLines sudoLines = iota
	holdSudoLines
	// withholdBeforeStart forwards no byte before the start, whatever line it
	// belongs to, because JSON leaves standard error empty. Only sudo writes
	// there, so it holds every line within the same bounds as the refusal's
	// reason and discards them once the child starts.
	withholdBeforeStart
)

// startFilter carries the elevated child's standard error, on which sudo
// writes too. It removes the child's start announcement and, until then, holds
// complete lines beginning with sudo's prefix or, for JSON, every line, which
// it never forwards. A human invocation's filter holds bytes at a line start
// only while they remain a prefix of a line it could hold, so a prompt without
// a line feed passes at once.
type startFilter struct {
	writer io.Writer
	sudo   sudoLines
	// started marks the announcement; every later byte passes unbuffered.
	started bool
	// other marks output before the start that was not a held line; a
	// holding filter then holds nothing further.
	other     bool
	midLine   bool
	line      []byte
	held      []byte
	count     int
	seen      []byte
	seenLine  []byte
	seenCount int
}

func newStartFilter(writer io.Writer, json, noninteractive bool) *startFilter {
	switch {
	case json:
		return &startFilter{writer: writer, sudo: withholdBeforeStart}
	case noninteractive:
		return &startFilter{writer: writer, sudo: holdSudoLines}
	}
	return &startFilter{writer: writer, sudo: passSudoLines}
}

func (f *startFilter) Write(data []byte) (int, error) {
	for done := 0; done < len(data); {
		recording := !f.started && f.sudo != withholdBeforeStart
		n, err := f.step(data[done:])
		if recording {
			f.record(data[done : done+n])
		}
		done += n
		if err != nil {
			return done, err
		}
	}
	return len(data), nil
}

func (f *startFilter) record(data []byte) {
	for _, b := range data {
		if len(f.seenLine) < heldLineBytes {
			f.seenLine = append(f.seenLine, b)
		}
		if b != '\n' {
			continue
		}
		if f.seenCount < heldLineCount {
			f.seen, f.seenCount = append(f.seen, f.seenLine...), f.seenCount+1
		}
		f.seenLine = f.seenLine[:0]
	}
}

func (f *startFilter) step(data []byte) (int, error) {
	switch {
	case f.started:
		return f.forward(data)
	case f.midLine:
		if end := bytes.IndexByte(data, '\n'); end >= 0 {
			f.midLine, data = false, data[:end+1]
		}
		if f.sudo == withholdBeforeStart {
			return len(data), nil
		}
		return f.forward(data)
	}
	f.line = append(f.line, data[0])
	return 1, f.judge(false)
}

// Close judges an unterminated final line as if it ended in a line feed. Held
// lines stay held until the outcome releases or withholds them.
func (f *startFilter) Close() error {
	if f.started || f.midLine || len(f.line) == 0 {
		return nil
	}
	return f.judge(true)
}

func (f *startFilter) judge(final bool) error {
	line := f.line
	complete := final || line[len(line)-1] == '\n'
	sudoLine := f.sudo == holdSudoLines && !f.other
	switch {
	case string(line) == startAnnouncement || final && string(line)+"\n" == startAnnouncement:
		f.line, f.started = nil, true
		return f.release()
	case !complete && strings.HasPrefix(startAnnouncement, string(line)):
		return nil
	case f.sudo == withholdBeforeStart && !complete && len(line) < heldLineBytes:
		return nil
	case f.sudo == withholdBeforeStart:
		if complete && f.count < heldLineCount {
			f.held, f.count = append(f.held, line...), f.count+1
		}
		f.line, f.midLine = nil, !complete
		return nil
	case sudoLine && complete && bytes.HasPrefix(line, []byte(sudoLinePrefix)):
		f.line = nil
		if f.count < heldLineCount {
			f.held, f.count = append(f.held, line...), f.count+1
			return nil
		}
	case sudoLine && !complete && len(line) < heldLineBytes && (strings.HasPrefix(sudoLinePrefix, string(line)) || bytes.HasPrefix(line, []byte(sudoLinePrefix))):
		return nil
	}
	f.line, f.midLine, f.other = nil, !complete, true
	if err := f.release(); err != nil {
		return err
	}
	_, err := f.forward(line)
	return err
}

// release forwards the held lines in the order they arrived, except a JSON
// invocation's, which it discards.
func (f *startFilter) release() error {
	held := f.held
	f.held = nil
	if len(held) == 0 || f.sudo == withholdBeforeStart {
		return nil
	}
	_, err := f.forward(held)
	return err
}

func (f *startFilter) forward(data []byte) (int, error) {
	n, err := f.writer.Write(data)
	if err == nil && n < len(data) {
		err = io.ErrShortWrite
	}
	return n, err
}

func AdmitDelegatedEntry(allowed bool, effectiveUID int) *diagnostics.Diagnostic {
	if !allowed || effectiveUID != 0 {
		return &diagnostics.Diagnostic{Severity: "error", Code: "access.denied", Message: "the delegated entry admits only privileged session commands and policy permissions"}
	}
	path, err := ReexecutionPath()
	if err != nil || strings.HasPrefix(path, "/proc/") {
		return &diagnostics.Diagnostic{Severity: "error", Code: "runtime.privilege", Message: "delegated access requires an installed root-owned Bootwright executable"}
	}
	return nil
}
