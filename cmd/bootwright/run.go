package main

import (
	"context"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/privilege"
	"github.com/crmarques/bootwright/internal/desiredstate/encoding"
	"github.com/crmarques/bootwright/internal/diagnostics"
	machineaccess "github.com/crmarques/bootwright/internal/machine/access"
	"github.com/crmarques/bootwright/internal/reconciliation/ansiblerunner"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	services, release := wireServices(processDependencies{})
	defer release()
	return runServices(ctx, args, stdout, stderr, services)
}

func runInteractive(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return safeInvocation(args, stdout, stderr, func() int {
		return processBoundary().run(ctx, args, stdout, stderr)
	})
}

// privilegeBoundary is what an interactive invocation acquires from its
// process before it may cross into root.
type privilegeBoundary struct {
	lookupEnv     func(string) (string, bool)
	accounts      privilege.AccountResolver
	guard         func(int) (func(), error)
	euid          func() int
	elevate       func(context.Context, privilege.Invocation) privilege.Outcome
	inputTerminal func() (bool, error)
	sudoEnviron   func() *diagnostics.Diagnostic
	directRoot    func() bool
	restrict      func()
	sweep         func() error
	wire          func(processDependencies) (cli.Services, func())
}

func processBoundary() privilegeBoundary {
	accounts := privilege.NewProcessAccount(privilege.Resolver{})
	elevator := privilege.Elevator{Executable: privilege.ReexecutionPath, Sudo: privilege.QualifiedSudo, Executor: privilege.ProcessExecutor{}, Delay: privilege.Timer{}, Accounts: accounts}
	return privilegeBoundary{lookupEnv: os.LookupEnv, accounts: accounts, guard: privilege.GuardParent, euid: os.Geteuid, elevate: elevator.Run, inputTerminal: stdinTerminal,
		sudoEnviron: privilege.ConfirmSudoEnvironment, directRoot: privilege.DirectRootInput, restrict: restrictCreationMask,
		sweep: ansiblerunner.New(nil, nil).Sweep, wire: wireServices}
}

const delegatedSessionEntry = "__bootwright_delegate"

func delegatedCommand(classification cli.InvocationClass) bool {
	return sessionCommand(classification) || classification.Command == "policy permissions"
}

func (b privilegeBoundary) run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	verifiedInput := len(args) > 0 && args[0] == privilege.VerifiedEnrollmentInput &&
		b.euid() == 0 && privilege.SupervisedChild()
	if verifiedInput {
		args = args[1:]
	}
	delegated := len(args) > 0 && args[0] == delegatedSessionEntry
	if delegated {
		args = args[1:]
	}
	classification := cli.ClassifyInvocation(args)
	if delegated {
		if refusal := privilege.AdmitDelegatedEntry(classification.RequiresRoot && delegatedCommand(classification), b.euid()); refusal != nil {
			return refuseAtBoundary(classification, stdout, stderr, *refusal, 1)
		}
	}
	if classification.JSON && (classification.SecretStdin != "" || classification.URLStdin) && b.inputTerminal != nil {
		terminal, err := b.inputTerminal()
		if err != nil || terminal {
			return refuseAtBoundary(classification, stdout, stderr, cli.StructuredSecretInputDiagnostic(), 2)
		}
	}
	if classification.RequiresRoot {
		_, errorTerminal := terminalFile(stderr)
		privilege.AnnounceStart(stderr, errorTerminal)
	}
	route, refusal := privilege.AmbientRoute(classification.AmbientRoute, b.lookupEnv)
	if refusal != nil {
		return refuseAtBoundary(classification, stdout, stderr, *refusal, 1)
	}
	if b.euid() == 0 && b.sudoEnviron != nil {
		if refusal := b.sudoEnviron(); refusal != nil {
			return refuseAtBoundary(classification, stdout, stderr, *refusal, 1)
		}
	}
	if refusal, code, refused := b.unverifiedSudoLogging(classification); refused {
		return refuseAtBoundary(classification, stdout, stderr, refusal, code)
	}
	if classification.RequiresRoot && b.euid() == 0 && privilege.SupervisedChild() {
		if refusal := privilege.ConfirmElevatedChild(os.Environ()); refusal != nil {
			return refuseAtBoundary(classification, stdout, stderr, *refusal, 1)
		}
	}
	if classification.RequiresRoot {
		release, refusal := privilege.Admit(ctx, b.accounts, b.guard)
		if refusal != nil {
			return refuseAtBoundary(classification, stdout, stderr, *refusal, 1)
		}
		defer release()
	}
	if classification.RequiresRoot && b.euid() != 0 {
		return b.runElevated(ctx, classification, args, stdout, stderr, route)
	}
	digest, refusal := privilege.OperationExecutableDigest(classification.RequiresRoot)
	if refusal != nil {
		return refuseAtBoundary(classification, stdout, stderr, *refusal, 1)
	}
	b.enterRoot(classification)
	process, hooks := interactiveProcess(classification, args, stdout, stderr, route)
	process.Executable.SHA256 = digest
	process.Delegated = delegated
	process.Account = b.accounts
	process.Command = classification.Command
	sudoCommand, _ := b.lookupEnv("SUDO_COMMAND")
	if !delegated && classification.EnrollmentInput && (verifiedInput || sudoCommand == "" && privilege.DirectRootInput()) {
		process.EnrollmentTerminal = process.SecretTerminal
	}
	services, release := b.wired(process)
	defer release()
	return runServices(ctx, args, stdout, stderr, services, hooks)
}

func (b privilegeBoundary) enterRoot(classification cli.InvocationClass) {
	if !classification.RequiresRoot {
		return
	}
	if b.restrict != nil {
		b.restrict()
	}
	if b.sweep != nil {
		_ = b.sweep()
	}
}

func (b privilegeBoundary) wired(process processDependencies) (cli.Services, func()) {
	if b.wire == nil {
		return wireServices(process)
	}
	return b.wire(process)
}

func (b privilegeBoundary) unverifiedSudoLogging(classification cli.InvocationClass) (diagnostics.Diagnostic, int, bool) {
	input := stdinInput(classification)
	if input == "" && !classification.SecretOutput || b.euid() != 0 || privilege.SupervisedChild() || !b.sudoStarted() {
		return diagnostics.Diagnostic{}, 0, false
	}
	switch {
	case input == privilege.SSHPasswordInput:
		return privilege.UnsupervisedSSHPassword(), 255, true
	case input != "":
		return privilege.UnsupervisedInput(input), 1, true
	}
	return privilege.UnsupervisedReveal(), 1, true
}

func (b privilegeBoundary) sudoStarted() bool {
	if command, set := b.lookupEnv("SUDO_COMMAND"); set && command != "" {
		return true
	}
	return b.directRoot != nil && !b.directRoot()
}

func stdinInput(classification cli.InvocationClass) string {
	switch {
	case classification.SSHPassword:
		return privilege.SSHPasswordInput
	case classification.URLStdin:
		return privilege.MediaURLInput
	}
	return classification.SecretStdin
}

// runElevated presents what the privilege boundary reports for the
// invocation it relaunched as root.
func (b privilegeBoundary) runElevated(ctx context.Context, classification cli.InvocationClass, args []string, stdout, stderr io.Writer, route controller.Route) int {
	operation, finish := privilege.Begin(ctx)
	defer finish()
	defer preserveTerminalEcho(stdout)()
	outcome := b.elevate(operation, elevationInvocation(classification, args, route, stdout, stderr))
	if outcome.Diagnostic != nil {
		return refuseAtBoundary(classification, stdout, stderr, *outcome.Diagnostic, outcome.ExitCode)
	}
	return outcome.ExitCode
}

// elevationInvocation acquires the process facts the elevator decides from.
func elevationInvocation(classification cli.InvocationClass, args []string, route controller.Route, stdout, stderr io.Writer) privilege.Invocation {
	terminal, err := stdinTerminal()
	_, noColor := os.LookupEnv("NO_COLOR")
	invocation := privilege.Invocation{
		JSON: classification.JSON, Arguments: cli.CarryPresentation(args, cli.PresentationOptions{NoColor: noColor, Color: "auto"}), Route: route, Terminal: os.Getenv("TERM"),
		Input: os.Stdin, Output: stdout, Error: stderr, InputTerminal: err == nil && terminal,
		Session: sessionCommand(classification), SecretStdin: stdinInput(classification), SecretOutput: classification.SecretOutput, EnrollmentInput: classification.EnrollmentInput,
	}
	if delegatedCommand(classification) {
		invocation.DelegatedEntry = delegatedSessionEntry
	}
	if file, ok := terminalFile(stdout); ok {
		invocation.OutputTerminal = file
	}
	if file, ok := terminalFile(stderr); ok {
		invocation.ErrorTerminal = file
	}
	return invocation
}

// refuseAtBoundary reports a refusal at the privilege boundary with the
// status its command's contract gives it.
func refuseAtBoundary(classification cli.InvocationClass, stdout, stderr io.Writer, refusal diagnostics.Diagnostic, code int) int {
	_, noColor := os.LookupEnv("NO_COLOR")
	classification.Presentation.Columns = terminalColumns(stderr)
	classification.Presentation.NoColor = noColor
	classification.Presentation.Dumb = os.Getenv("TERM") == "dumb"
	return classification.Diagnostic(stdout, stderr, refusal, refusedStatus(classification, refusal, code))
}

// sessionCommand reports an invocation whose exit status is an SSH session's.
func sessionCommand(classification cli.InvocationClass) bool {
	return cli.SessionCommand(classification.Command)
}

// refusedStatus is the status of a refusal at the privilege boundary. A
// session's status from 0 to 254 is the remote command's, so a refusal before
// it opens exits 255, the SSH client's own failure status; an interrupt keeps
// 130.
func refusedStatus(classification cli.InvocationClass, refusal diagnostics.Diagnostic, code int) int {
	if code == 1 && sessionCommand(classification) {
		return 255
	}
	return cli.BoundaryExit(classification.Command, refusal, code)
}

// interactiveProcess builds what an interactive invocation reports through. A
// JSON invocation writes exactly one document, so its lifecycle and power
// reporting writes nothing; the elevated child re-enters with the same
// arguments and selects the same way. A refused confirmation repeats those
// arguments.
func interactiveProcess(classification cli.InvocationClass, args []string, stdout, stderr io.Writer, route controller.Route) (processDependencies, invocationHooks) {
	// A terminal gets its running progress row rewritten in place within the
	// width it can erase; a pipe or file receives every row appended.
	size := terminalSize(stdout)
	var columns func() int
	rows := func() int { return 0 }
	if size != nil {
		columns = func() int { _, width := size(); return width }
		rows = func() int { height, _ := size(); return height }
	}
	_, noColor := os.LookupEnv("NO_COLOR")
	options := cli.ResolvePresentation(args, cli.PresentationOptions{Columns: columns, Rows: rows, NoColor: noColor, Dumb: os.Getenv("TERM") == "dumb"})
	errorOptions := options
	if !classification.JSON {
		options.HoldInputEcho = terminalEchoHold(stdout)
	}
	errorOptions.Columns = terminalColumns(stderr)
	output, errors := cli.WithPresentation(stdout, options), cli.WithPresentation(stderr, errorOptions)
	prompts := promptStream(os.Stdin, stderr)
	questionOptions := errorOptions
	questionOptions.Columns = terminalColumns(prompts)
	confirmationTerminal, confirmationOutput := stdinTerminal, io.Writer(cli.WithPresentation(prompts, questionOptions))
	progressOutput, progressErrors := output, errors
	if classification.JSON {
		confirmationTerminal = func() (bool, error) { return false, nil }
		confirmationOutput = io.Discard
		progressOutput, progressErrors = cli.WithPresentation(io.Discard, options), cli.WithPresentation(io.Discard, errorOptions)
	}
	confirmer := cli.NewConfirmation(readStdin, confirmationOutput, confirmationTerminal).Repeating(args)
	controllerPresenter := cli.NewControllerPresenter(progressOutput, progressErrors, columns)
	lifecyclePlan, lifecycleProgress := cli.NewLifecyclePresenters(progressOutput, columns, classification.JSON)
	// An operation records the build the version command reports, which names
	// the commit of a build stamped with no version.
	build := buildInformation()
	process := processDependencies{
		Confirmer:          confirmer,
		Streams:            machineaccess.Streams{In: os.Stdin, Out: stdout, Err: stderr},
		Terminal:           stdinTerminal,
		SecretInput:        secretInputFunc(readStdin),
		SecretTerminal:     newSecretTerminal(os.Stdin, prompts),
		Progress:           controllerPresenter,
		Presenter:          controllerPresenter,
		LifecycleProgress:  lifecycleProgress,
		LifecyclePresenter: lifecyclePlan,
		MediaPresenter:     cli.NewMediaChangePresenter(progressOutput),
		PurgePresenter:     cli.NewCatalogPurgePresenter(progressOutput),
		Executable:         lifecycle.Executable{Version: build.Version, Commit: build.Commit, Modified: strings.EqualFold(strings.TrimSpace(build.Source), "modified")},
		AmbientRoute:       route,
	}
	if classification.JSON {
		process.SecretTerminal = structuredSecretTerminal{source: process.SecretTerminal}
	} else if classification.EnrollmentInput {
		promptOptions := errorOptions
		promptOptions.Columns = terminalColumns(prompts)
		process.SecretTerminal = enrollmentPromptTerminal{TerminalInput: process.SecretTerminal, withPrompt: lifecycleProgress.WithPrompt,
			access: cli.NewAccessPrompt(cli.WithPresentation(prompts, promptOptions))}
	}
	begin := beginSignalOperation
	var notice *signalNotice
	if !classification.JSON && !classification.Preview && (classification.Command == "apply" || classification.Command == "destroy") {
		notice = &signalNotice{done: make(chan struct{}), show: func(escalates bool) {
			lifecycleProgress.Interrupting(progressErrors, escalates, !escalates && privilege.SupervisedChild())
		}}
		begin = func(parent context.Context) (context.Context, func()) {
			return beginSignalOperation(context.WithValue(parent, signalNoticeKey{}, notice))
		}
	}
	hooks := invocationHooks{output: output, presentation: options, errorColumns: errorOptions.Columns, begin: begin, finish: func() {
		notice.finish()
		controllerPresenter.Finish()
		lifecycleProgress.Finish()
	}}
	return process, hooks
}

// invocationHooks carries what only an interactive process supplies to the
// runner: operation cancellation and the progress finisher.
type invocationHooks struct {
	output       io.Writer
	begin        func(context.Context) (context.Context, func())
	finish       func()
	presentation cli.PresentationOptions
	errorColumns func() int
}

// buildStamp reads the toolchain's own stamp of this executable.
var buildStamp = debug.ReadBuildInfo

// buildInformation prefers the linker-injected release values, then the
// toolchain's own stamp; the dependency bundle is the embedded automation.
func buildInformation() cli.BuildInfo {
	stamp, _ := buildStamp()
	return stampedBuildInformation(cli.BuildInfo{
		Version:            version,
		Commit:             commit,
		Source:             source,
		GoVersion:          runtime.Version(),
		GOOS:               runtime.GOOS,
		GOARCH:             runtime.GOARCH,
		DependencyBundle:   "sha256:" + ansible.Digest(),
		VulnerabilityCheck: vulnerabilityCheck,
	}, stamp)
}

func stampedBuildInformation(info cli.BuildInfo, stamp *debug.BuildInfo) cli.BuildInfo {
	if stamp == nil {
		return info
	}
	if strings.TrimSpace(info.Version) == "" && stamp.Main.Version != "(devel)" {
		info.Version = stamp.Main.Version
	}
	for _, setting := range stamp.Settings {
		switch setting.Key {
		case "vcs.revision":
			if strings.TrimSpace(info.Commit) == "" {
				info.Commit = setting.Value
			}
		case "vcs.modified":
			if strings.TrimSpace(info.Source) == "" {
				info.Source = sourceState(setting.Value)
			}
		}
	}
	if strings.TrimSpace(info.Version) == "" && info.Commit != "" {
		info.Version = "devel+" + info.Commit
		if info.Source == "modified" {
			info.Version += ".dirty"
		}
	}
	return info
}

func sourceState(modified string) string {
	switch modified {
	case "true":
		return "modified"
	case "false":
		return "clean"
	}
	return ""
}

func runServices(ctx context.Context, args []string, stdout, stderr io.Writer, services cli.Services, hooks ...invocationHooks) int {
	var hook invocationHooks
	if len(hooks) > 0 {
		hook = hooks[0]
		if hook.output != nil {
			stdout = hook.output
		}
	}
	return safeInvocation(args, stdout, stderr, func() int {
		return cli.New(cli.Config{
			Out:                 stdout,
			ErrOut:              stderr,
			BuildInfo:           buildInformation(),
			BillOfMaterials:     billOfMaterials,
			Stops:               stopCatalog,
			Acquisitions:        listAcquisitions,
			Services:            services,
			Presentation:        hook.presentation,
			ErrorColumns:        hook.errorColumns,
			CompletionPaths:     completionPaths,
			BeginOperation:      hook.begin,
			FinishProgress:      hook.finish,
			EncodeEffectiveYAML: encoding.YAML,
			EncodeEffectiveJSON: encoding.JSON,
		}).Run(ctx, args)
	})
}
