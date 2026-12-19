// Package cli owns command grammar, authorization prompts and presentation.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/privilege"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
	"github.com/crmarques/bootwright/internal/workspace/invokerfs"
	"github.com/crmarques/bootwright/internal/yamlformat"
	"github.com/crmarques/bootwright/specs"
)

type App struct {
	reviewWorker     func(plan.Step, engine.Record) error
	reviewController func(*workspace.Point, *providers.ControllerReview) (providers.ControllerReview, error)
	delegate         *delegation
	sudoLogging      func(context.Context) privilege.Logging
	trustLock        func(context.Context) (func(error) error, error)
	Controller       *controller.Host
	Writer           invokerfs.Writer
	Local            runner.LocalRunner
	Store            workspace.Store
	Reader           inputfs.Reader
	In               io.Reader
	Out, Err         io.Writer
}

var processTable = nativeexec.Processes{Root: "/proc"}

func (a App) workerCheck(owner string, drivers map[string]engine.Driver) func(plan.Step, engine.Record) error {
	if a.reviewWorker != nil {
		return a.reviewWorker
	}
	return providers.CheckStopped(owner, drivers, processTable)
}

func (a App) dispatcher() engine.Dispatcher { return providers.Dispatch(processTable) }

type options struct {
	makeDefault                      bool
	offline                          bool
	id, user, action                 string
	force                            bool
	target, disposition              string
	source, destination              string
	overwrite                        bool
	askPassword, askSudoPassword     bool
	sshUser, sshID, node             string
	sudo                             bool
	argv                             []string
	output, color, context           string
	kind, name, selector             string
	dir, file, repo, message         string
	candidates                       []string
	candidateCommits                 map[string]string
	part, expires, sha               string
	view, shell, version             string
	operation, logPath, base         string
	synced                           bool
	outputFile, accept, recoverPoint string
	changesDir                       string
	replan, evidence, releaseRebuild string
	fromGit, ownerID                 string
	of, url, urlFile                 string
	packaging                        workspace.Packaging
	all, undeclared                  bool
	produced                         bool
	detailed                         bool
	limit                            int
	dry, yes, local, hard            bool
	effective, portable, bindings    bool
	exitCode, observe                bool
	follow, renew, replace           bool
	raw, abandon, discardUnreadable  bool
	step                             string
	attempt                          int
}

type command struct {
	inputCommit                            string
	lifecycle                              string
	savedScope                             *api.TargetSet
	expectedOperation                      string
	consentOperation                       string
	rotationSecret                         string
	isolation                              *providers.ControllerReview
	oldMember, newMember, oldDisk, newDisk string
	deniedTarget                           string
	operationInfo                          *operationInfo
	hints                                  logHints
	finished                               bool
	takesAccept                            bool
	// inventory names the Machines whose inventory steps machine discover
	// plans through the apply pipeline (MACHINES-58).
	inventory []string
	drivers   map[string]engine.Driver
	// enterWrite takes the controller lock for a command whose rule says
	// lockAfterConfirm; the returned func logs the outcome and releases it.
	enterWrite func(context.Context) (func(error) error, error)
	App
	options
	trust         trustOptions
	helpTarget    *cobra.Command
	current       *cobra.Command
	incomplete    bool
	shown         string
	progressShown bool
	elevated      bool
	path          string
	result        any
	notes         []diagnostic
	rowFields     [][]field
	code          int
}

func outputError(err error) error {
	if errors.Is(err, invokerfs.ErrNotEmpty) || errors.Is(err, invokerfs.ErrExists) {
		return invalid(err.Error())
	}
	return err
}

var usage = errors.New("cli.usage")

func invalid(msg string) error { return fmt.Errorf("%w: %s", usage, msg) }

func (a App) Run(ctx context.Context, args []string) int {
	if a.delegate != nil {
		copy := *a.delegate
		copy.admitted = false
		a.delegate = &copy
	}
	c := &command{App: a}
	if a.delegate != nil && (len(args) < 2 || !canDelegate(strings.Join(args[:2], " "))) {
		_ = a.delegate.audit(ctx, "delegated request", "", "", "denied")
		fmt.Fprintln(a.Err, denied)
		return 255
	}
	root := c.commands()
	completing := a.delegate == nil && len(args) > 0 && (args[0] == cobra.ShellCompRequestCmd || args[0] == cobra.ShellCompNoDescRequestCmd)
	if completing {
		// Cobra parses completed flags twice to locate the current argument.
		// Only execution should count occurrences across Set calls.
		completeFlags(root)
	} else {
		strictFlags(root)
	}
	if a.delegate == nil && !completing {
		presentation := *c
		if target, help := presentation.presentation(root, args); help {
			return presentation.showHelp(target, false)
		}
	}
	root.SetArgs(args)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	cmd, err := root.ExecuteContextC(ctx)
	c.current = cmd
	if c.helpTarget != nil && a.delegate == nil && err == nil {
		return c.showHelp(c.helpTarget, c.incomplete)
	}
	if d := c.delegate; d != nil && !d.admitted {
		c.notes = nil
		if c.path == "" {
			c.path = strings.Join(args[:2], " ")
		}
		_ = d.audit(ctx, c.path, c.deniedTarget, "", "denied")
		if !errors.Is(err, usage) {
			err = fmt.Errorf("%w: %s %s", denied, c.path, c.deniedTarget)
		}
	}
	if c.path == "" {
		if err == nil {
			return 0
		}
		c.path = commandPath(cmd)
		if a.delegate == nil {
			c.presentation(root, args)
		}
		err = parserError(err)
	}
	return c.report(err)
}

func (c *command) commands() *cobra.Command {
	root := &cobra.Command{Use: "bootwright", Short: "Provision infrastructure and manage GitOps delivery", SilenceUsage: true, SilenceErrors: true}
	missingVerb := func(cmd *cobra.Command, _ []string) error {
		c.path = commandPath(cmd)
		c.helpTarget, c.incomplete = cmd, true
		return c.displayOptions()
	}
	root.Args, root.RunE = checkWords, missingVerb
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) { c.helpTarget = cmd })
	root.SetHelpCommand(&cobra.Command{Use: "help", Short: "Show command help", RunE: func(cmd *cobra.Command, args []string) error {
		target, rest, err := root.Find(args)
		if err != nil || len(rest) > 0 || target == cmd {
			return invalid("choose a command listed by bootwright --help")
		}
		c.helpTarget = target
		return c.displayOptions()
	}})
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().StringVarP(&c.output, "output", "o", "text", "Output format (text, json, yaml)")
	root.PersistentFlags().StringVar(&c.color, "color", "auto", "Color mode (auto, always, never)")
	group := func(parent *cobra.Command, name, description string) *cobra.Command {
		cmd := &cobra.Command{Use: name, Short: description, Args: checkWords, RunE: missingVerb}
		parent.AddCommand(cmd)
		return cmd
	}
	add := func(parent *cobra.Command, name, description string, run func(context.Context) error) *pflag.FlagSet {
		cmd := group(parent, name, description)
		var limit string
		if multipleNames(commandPath(cmd)) {
			cmd.Flags().StringVarP(&c.selector, "selector", "l", "", "Select by label instead of --name (for example, group=blue)")
		}
		if parallelCommand(commandPath(cmd)) {
			cmd.Flags().StringVar(&limit, "parallelism", strconv.Itoa(parallel.Default), "Maximum simultaneous tasks, use 1 for serial execution")
		}
		if name == "list" || name == "get" {
			cmd.Flags().BoolVar(&c.detailed, "detailed", false, "Show one block per item with additional fields (text only)")
		}
		if parent.Name() == "access" && name == "check" {
			cmd.Args = func(cmd *cobra.Command, args []string) error {
				if len(args) > 0 && cmd.ArgsLenAtDash() != 0 {
					return invalid("pass the exact command after --")
				}
				c.argv = args
				return nil
			}
		}
		if (parent.Name() == "machine" || parent.Name() == "cluster") && (name == "exec" || name == "oc" || name == "kubectl") {
			cmd.Use = name + " -- <command> [args...]"
			cmd.Args = func(cmd *cobra.Command, args []string) error {
				if cmd.ArgsLenAtDash() != 0 || len(args) == 0 || args[0] == "" {
					return invalid("expected -- followed by a command")
				}
				c.argv = args
				return nil
			}
		}
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			c.path = strings.TrimPrefix(cmd.CommandPath(), "bootwright ")
			c.Store.Command = c.path
			c.takesAccept = cmd.Flags().Lookup("accept") != nil
			if err := c.displayOptions(); err != nil {
				return err
			}
			if c.delegate != nil {
				if !canDelegate(c.path) {
					return denied
				}
				if !cmd.Flags().Changed("context") || strings.TrimSpace(c.context) == "" || cmd.Flags().Changed("ssh-user") || cmd.Flags().Changed("ssh-id-file") || cmd.Flags().Changed("ssh-ask-password") {
					return invalid("delegated commands require --context and the configured login")
				}
			}
			if err := c.checkUsage(cmd); err != nil {
				return err
			}
			ctx := cmd.Context()
			if cmd.Flags().Changed("parallelism") {
				n, err := strconv.Atoi(limit)
				if err != nil || n < 1 || strings.HasPrefix(limit, "+") {
					return invalid("--parallelism requires a positive decimal integer")
				}
				ctx = parallel.WithLimit(ctx, n)
			}
			return c.controlled(ctx, run)
		}
		return cmd.Flags()
	}
	named := func(f *pflag.FlagSet) { f.StringVar(&c.name, "name", "", "Name of the selected resource") }
	contextFlag := func(f *pflag.FlagSet) { f.StringVar(&c.context, "context", "", "Context (default current)") }
	folder := func(f *pflag.FlagSet) { f.StringVar(&c.dir, "from-dir", "", "Source directory") }
	consent := func(f *pflag.FlagSet) {
		f.BoolVar(&c.dry, "dry-run", false, "Preview without changing anything")
		f.BoolVar(&c.yes, "yes", false, "Confirm ordinary changes only")
	}
	sensitive := func(f *pflag.FlagSet) {
		consent(f)
		f.StringVar(&c.accept, "accept", "", "Acceptance ID from the reviewed preview")
	}
	scope := func(f *pflag.FlagSet) {
		contextFlag(f)
		f.StringVar(&c.kind, "kind", "", "Blueprint kind")
		f.StringVar(&c.name, "name", "", "Comma-separated names")
	}
	controllers := group(root, "controller", "Manage the Bootwright controller")
	consent(add(controllers, "install", "Prepare the controller for this build", c.setup))
	f := add(controllers, "uninstall", "Remove an unused controller installation", c.setup)
	consent(f)
	f.BoolVar(&c.discardUnreadable, "discard-unreadable", false, "Also discard the contexts and claims this build cannot read (attended only)")
	add(controllers, "status", "Show the installed controller identity", c.controllerInfo)
	contextFlag(add(controllers, "check", "Check host readiness and local prerequisites for the named or current context", c.controllerInfo))
	prepare := add(controllers, "prepare", "Install missing host packages and acquire approved tools for the selected scope", c.prepareController)
	scope(prepare)
	consent(prepare)
	prepare.StringVar(&c.releaseRebuild, "release-rebuild", "", "Select the same direct or replay route as apply")
	prepare.BoolVar(&c.bindings, "with-bindings", false, "Include bindings of the selected targets")
	c.trustCommands(group(controllers, "trust", "Manage the controller's tool policy: signers, approvals and revocations"), group, add, consent)
	repos := group(root, "git", "Manage desired-state repositories")
	recovery := group(root, "recovery", "Manage backups and disaster recovery")
	f = add(root, "validate", "Validate the current blueprint or a local folder", c.validate)
	folder(f)
	contextFlag(f)
	f.BoolVar(&c.effective, "effective", false, "Include the resolved objects")
	f.BoolVar(&c.portable, "portable", false, "Export the complete authored document set for reimport")
	f = add(root, "preflight", "Check readiness without changing infrastructure", c.preflight)
	scope(f)
	f.BoolVar(&c.offline, "offline", false, "Use local evidence only (default)")
	f.BoolVar(&c.observe, "observe", false, "Include native observations")
	f.BoolVar(&c.bindings, "with-bindings", false, "Include bindings of the selected targets")
	f = add(root, "get", "List the declared objects of a kind", c.get)
	scope(f)
	f = add(root, "apply", "Reconcile a blueprint or a selected scope", c.apply)
	scope(f)
	sensitive(f)
	f.StringVar(&c.releaseRebuild, "release-rebuild", "", "Select direct, replay or comma-separated cluster=method routes for new installations")
	f.BoolVar(&c.bindings, "with-bindings", false, "Include bindings of the selected targets")
	identified := func(f *pflag.FlagSet) {
		contextFlag(f)
		f.StringVar(&c.id, "id", "", "Recorded ID")
	}
	ops := group(root, "operation", "Inspect and resume recorded operations")
	contextFlag(add(ops, "list", "List operations, newest first", c.operations))
	identified(add(ops, "show", "Show the recorded scope and outcomes", c.operations))
	f = add(ops, "resume", "Continue a pinned apply or destroy", c.operations)
	identified(f)
	sensitive(f)
	f = add(ops, "replan", "Review a new plan for the unfinished scope", c.operations)
	identified(f)
	sensitive(f)
	f.StringVar(&c.releaseRebuild, "release-rebuild", "", "Select direct or replay routes for a new installation")
	maint := group(root, "maintenance", "Coordinate attended infrastructure maintenance")
	contextFlag(add(maint, "status", "Show pending maintenance and its ID", c.maintenance))
	for _, item := range []struct{ verb, summary string }{{"resume", "Verify a prepared replacement"}, {"recover", "Verify restored original membership from recorded history"}, {"cancel", "Release a hold after proving the original membership"}} {
		f = add(maint, item.verb, item.summary, c.maintenance)
		identified(f)
		sensitive(f)
	}
	replace := group(maint, "replace", "Review and verify a member or disk replacement")
	for _, verb := range []string{"member", "disk"} {
		f = add(replace, verb, "Review and verify an attended "+verb+" replacement", c.replaceMember)
		contextFlag(f)
		sensitive(f)
		named(f)
		if verb == "member" {
			f.StringVar(&c.kind, "kind", "", "CephCluster or OpenShiftCluster")
			f.StringVar(&c.oldMember, "from", "", "Recorded machine name")
			f.StringVar(&c.newMember, "to", "", "Prepared successor machine name")
		} else {
			f.StringVar(&c.kind, "kind", "", "CephCluster")
			f.StringVar(&c.oldMember, "machine", "", "Host of the data disk")
			f.StringVar(&c.oldDisk, "from", "", "Failed data disk serial")
			f.StringVar(&c.newDisk, "to", "", "Replacement disk serial")
		}
	}
	f = add(root, "destroy", "Retire recorded resources after checking dependents", c.retire)
	contextFlag(f)
	sensitive(f)
	named(f)
	f.StringVar(&c.kind, "kind", "", "Blueprint kind")
	f.StringVar(&c.target, "target", "", "Select one recorded target of a single add-on binding")
	f.StringVar(&c.disposition, "disposition", "", "Choose retain, detach or remove for selected add-on runs")
	f.BoolVar(&c.all, "all", false, "Select all recorded managed resources")
	f.BoolVar(&c.undeclared, "undeclared", false, "Select records absent from the blueprint")
	f = add(root, "forget", "Relinquish management without touching the native resource", c.retire)
	contextFlag(f)
	consent(f)
	named(f)
	f.StringVar(&c.kind, "kind", "", "Blueprint kind")
	f = add(root, "logs", "Read operation events or retained step output", c.logs)
	contextFlag(f)
	f.StringVar(&c.operation, "operation", "", "Operation ID (default most recent)")
	f.BoolVar(&c.follow, "follow", false, "Stream new entries until the operation ends")
	f.BoolVar(&c.raw, "raw", false, "Print the retained output of one step's effect attempt")
	f.StringVar(&c.step, "step", "", "Step ID whose retained output --raw prints")
	f.IntVar(&c.attempt, "attempt", 0, "Attempt number within the operation (default latest)")
	contextFlag(add(root, "status", "Show pinned work and recorded outcomes", c.status))
	f = add(root, "diff", "Compare the current blueprint with recorded requests", c.apply)
	contextFlag(f)
	f.BoolVar(&c.exitCode, "exit-code", false, "Exit with 1 for a difference")
	f.BoolVar(&c.observe, "observe", false, "Observe the native targets")
	f.StringVar(&c.changesDir, "output-dir", "", "Write the recorded and desired document of each changed object into a new or empty directory")
	machines := group(root, "machine", "Inspect machines and manage power and access")
	clusters := group(root, "cluster", "Open sessions on a cluster or its nodes")
	for _, parent := range []*cobra.Command{machines, clusters} {
		for _, verb := range []string{"rsh", "exec"} {
			description := "Open an interactive shell"
			if verb == "exec" {
				description = "Run a command on the selected machines"
			}
			f = add(parent, verb, description, c.session)
			contextFlag(f)
			named(f)
			f.StringVar(&c.sshUser, "ssh-user", "", "Override the login for this session")
			f.StringVar(&c.sshID, "ssh-id-file", "", "Read a private key for this session")
			if parent == clusters {
				f.StringVar(&c.node, "node", "", "Cluster member name or FQDN")
			}
			if verb == "exec" {
				f.BoolVar(&c.sudo, "sudo", false, "Use noninteractive sudo on the remote host")
			}
		}
	}
	for _, tool := range []string{"oc", "kubectl"} {
		f = add(clusters, tool, "Run the cluster's "+tool+" client", c.session)
		contextFlag(f)
		named(f)
	}
	f = add(machines, "enroll", "Set up and verify lifecycle logins on provided machines with one administrator", c.enroll)
	named(f)
	contextFlag(f)
	consent(f)
	f.StringVar(&c.sshUser, "ssh-user", "", "Existing administrator (defaults to the invoking operator)")
	f.StringVar(&c.sshID, "ssh-id-file", "", "Private key for the existing account")
	f.BoolVar(&c.askPassword, "ssh-ask-password", false, "Prompt once for SSH unless a key file is supplied, set to false for the lifecycle key")
	f.BoolVar(&c.askSudoPassword, "sudo-ask-password", false, "Prompt once for sudo. Press Enter to reuse the SSH password when available. Set to false for passwordless sudo")
	f = add(machines, "cp", "Copy a regular file or directory to the selected machines", c.copyFiles)
	contextFlag(f)
	consent(f)
	named(f)
	f.StringVar(&c.source, "from", "", "Local file or directory")
	f.StringVar(&c.destination, "to", "", "Absolute destination path")
	f.BoolVar(&c.overwrite, "overwrite", false, "Replace existing regular files atomically")
	f.StringVar(&c.sshUser, "ssh-user", "", "Override the login for this copy")
	f.StringVar(&c.sshID, "ssh-id-file", "", "Read a private key for this copy")
	f = add(machines, "discover", "Read Redfish disks and, with approval, boot RAM-only Linux inventory when needed", c.discover)
	named(f)
	contextFlag(f)
	consent(f)
	f = add(machines, "check", "Read machine identity, power and media, including before bare-metal installation", c.power)
	contextFlag(f)
	f.StringVar(&c.name, "name", "", "Comma-separated machine names")
	power := group(machines, "power", "Manage host power")
	for _, verb := range []string{"start", "stop", "restart"} {
		f = add(power, verb, "Request "+verb+" and verify the resulting power state", c.power)
		contextFlag(f)
		named(f)
		if verb == "start" {
			consent(f)
		} else {
			sensitive(f)
			f.BoolVar(&c.hard, "hard", false, "Force the operation without a graceful shutdown")
		}
	}
	f = add(group(machines, "media", "Release verified virtual media"), "eject", "Eject verified media, requiring acceptance for unrecorded bare-metal images", c.power)
	contextFlag(f)
	named(f)
	sensitive(f)
	bmc := group(machines, "bmc", "Manage bare-metal controllers")
	f = add(bmc, "info", "Read Redfish controller, power, media and drive status without proving machine identity", c.bmcInfo)
	contextFlag(f)
	named(f)
	f = add(bmc, "restart", "Restart the BMC while preserving host power", c.power)
	contextFlag(f)
	named(f)
	consent(f)
	f = add(machines, "trust", "Review and record SSH host fingerprints", c.trustMachine)
	contextFlag(f)
	named(f)
	sensitive(f)
	contexts := group(root, "context", "Manage local blueprint copies")
	f = add(contexts, "init", "Create a context with its first blueprint commit", c.change)
	named(f)
	folder(f)
	f.BoolVar(&c.makeDefault, "default", false, "Select the new context for this account")
	consent(f)
	add(contexts, "current", "Show the current context", c.contextInfo)
	contextFlag(add(contexts, "show", "Describe context identity and repository ownership", c.contextInfo))
	f = add(recovery, "reconstruct", "Reconstruct local copies from trusted Git history", c.reconstruct)
	named(f)
	consent(f)
	f.StringVar(&c.fromGit, "from-git", "", "Reconstruct from verified HTTPS Git (attended only)")
	f.StringVar(&c.ownerID, "owner-id", "", "Independently retained owner ID for Git reconstruction")
	f = add(repos, "update", "Update the blueprint or a named GitOps repository from a folder", c.change)
	contextFlag(f)
	folder(f)
	consent(f)
	f.StringVar(&c.repo, "name", "blueprint", "Repository in the selected context")
	f.StringVar(&c.message, "message", "", "Commit message")
	f.BoolVar(&c.local, "local", false, "Keep the commit local")
	f.StringVar(&c.base, "base", "", "Commit the folder was made from (default recorded)")
	f = add(contexts, "delete", "Remove a context after releasing all owned resources", c.deleteContext)
	named(f)
	sensitive(f)
	f.BoolVar(&c.abandon, "abandon", false, "Give up the context with what it owns, also when its records cannot be read (attended only)")
	f = add(recovery, "export-git", "Export one published branch and its history as a private Git bundle", c.exportGit)
	contextFlag(f)
	named(f)
	f.BoolVar(&c.synced, "synced", false, "Use the last confirmed server tip outside recovery holds")
	f.StringVar(&c.outputFile, "output-file", "", "New owner-only Git bundle")
	f = add(recovery, "backup", "Write an encrypted recovery archive", c.backup)
	contextFlag(f)
	f.StringVar(&c.outputFile, "output-file", "", "New recovery archive")
	f.StringVar(&c.evidence, "evidence", "", "Recovery receipts and data backup references")
	f = add(recovery, "restore", "Restore an authenticated recovery archive", c.restore)
	sensitive(f)
	f.StringVar(&c.file, "from-file", "", "Recovery archive")
	f.BoolVar(&c.replace, "replace", false, "Recover a matching context and preserve its newer evidence")
	contextFlag(add(recovery, "status", "Inspect coverage, gaps and activation holds", c.recoveryStatus))
	for _, item := range []struct{ verb, summary string }{{"inspect", "Authenticate and inspect the recovery manifest"}, {"verify", "Check archive integrity and local dependencies"}} {
		f = add(recovery, item.verb, item.summary, c.archive)
		f.StringVar(&c.file, "from-file", "", "Encrypted archive")
	}
	f = add(recovery, "activate", "Verify and activate a restored point", c.activate)
	contextFlag(f)
	sensitive(f)
	f.StringVar(&c.recoverPoint, "point", "", "Restored point ID")
	named(add(contexts, "use", "Select the current context", c.use))
	add(contexts, "list", "List contexts", func(ctx context.Context) error { entries, err := c.Store.List(ctx); c.result = entries; return err })
	f = add(root, "schema", "Print the JSON schema", func(ctx context.Context) error {
		if c.view != "authored" && c.view != "effective" {
			return invalid("choose authored or effective for --view")
		}
		if c.kind != "" && api.Kind(c.kind).Location() == "" {
			return invalid("choose a known API kind for --kind")
		}
		b, err := api.SchemaFor(api.Kind(c.kind), api.SchemaView(c.view))
		if err != nil {
			return invalid(err.Error())
		}
		c.path = ""
		_, err = fmt.Fprintln(c.Out, strings.TrimRight(string(b), "\n"))
		return err
	})
	f.StringVar(&c.kind, "kind", "", "Limit output to one kind")
	f.StringVar(&c.view, "view", "authored", "Schema view (authored, effective)")
	var code string
	f = add(root, "explain", "Explain a diagnostic and the operator action", func(ctx context.Context) error {
		row, err := specs.Explain(code)
		if err != nil {
			return err
		}
		if row.Code == "" {
			return invalid("provide a known diagnostic with --code")
		}
		c.result = row
		return nil
	})
	f.StringVar(&code, "code", "", "Diagnostic code")
	add(root, "version", "Print version, Git commit, source state and API version", func(ctx context.Context) error {
		c.result = versionResult()
		return nil
	})
	f = add(root, "completion", "Print shell completions", func(ctx context.Context) error {
		shell := c.shell
		if shell != "bash" && shell != "zsh" && shell != "fish" && shell != "powershell" {
			return invalid("choose bash, zsh, fish or powershell for --shell")
		}
		c.path = ""
		switch shell {
		case "bash":
			return root.GenBashCompletionV2(c.Out, true)
		case "zsh":
			return root.GenZshCompletion(c.Out)
		case "fish":
			return root.GenFishCompletion(c.Out, true)
		default:
			return root.GenPowerShellCompletion(c.Out)
		}
	})
	f.StringVar(&c.shell, "shell", "", "Shell (bash, zsh, fish, powershell)")

	contextFlag(add(repos, "list", "List repositories and their last known sync state", c.repositories))
	f = add(repos, "delete", "Remove an undeclared local copy after reviewing its history", c.deleteLayer)
	contextFlag(f)
	named(f)
	sensitive(f)
	f = add(repos, "import", "Replace a copy with the verified server branch", c.importRepository)
	contextFlag(f)
	named(f)
	sensitive(f)
	f = add(repos, "repair-access", "Restore verified fetch access to a recorded Git server", c.repairAccess)
	contextFlag(f)
	sensitive(f)
	f.StringVar(&c.name, "server", "", "Recorded server name")
	f = add(repos, "publish", "Publish reviewed commits to recorded branches", c.publishRepositories)
	contextFlag(f)
	sensitive(f)
	f.BoolVar(&c.force, "force", false, "Review displaced server commits under a single-use branch grant")
	f.StringVar(&c.name, "name", "", "Comma-separated repository names in publication order")
	f = add(repos, "sync", "Fetch published branches and fast-forward the local copies", c.syncRepositories)
	contextFlag(f)
	consent(f)
	f.StringVar(&c.name, "name", "", "Comma-separated repository names")
	f = add(repos, "check", "Check local repository revisions and their dependencies", c.checkRepositories)
	contextFlag(f)
	f.StringVar(&c.name, "name", "", "Comma-separated repository names")
	f.StringArrayVar(&c.candidates, "candidate", nil, "Replacement name=commit (repeatable)")
	f = add(repos, "clone", "Export a working clone of the private Git copy", c.cloneRepository)
	named(f)
	contextFlag(f)
	f.StringVar(&c.dir, "output-dir", "", "New or empty working directory")
	f = add(repos, "log", "Show local commits", c.repositories)
	named(f)
	contextFlag(f)
	f.IntVar(&c.limit, "limit", 50, "Maximum number of commits")
	f.StringVar(&c.logPath, "path", "", "Filter commits by path")
	catalog := group(root, "catalog", "Manage add-ons and artifacts")
	packages := group(catalog, "addon", "Manage add-on packages")
	add(packages, "list", "List admitted packages", c.catalog)
	f = add(packages, "add", "Admit a versioned add-on", c.addPackage)
	folder(f)
	consent(f)
	f.StringVar(&c.file, "from-file", "", "Package archive (.tar.gz)")
	f.StringVar(&c.sha, "sha256", "", "Required SHA-256 of the archive")
	f = add(packages, "show", "Show the inputs and flow of an add-on", c.catalog)
	named(f)
	f.StringVar(&c.version, "version", "", "Package version")
	f = add(packages, "export", "Export an admitted package to a new directory", c.exportPackage)
	named(f)
	f.StringVar(&c.version, "version", "", "Package version")
	f.StringVar(&c.dir, "output-dir", "", "New package directory")
	f = add(packages, "delete", "Remove an unused package version", c.deleteCatalog)
	named(f)
	consent(f)
	f.StringVar(&c.version, "version", "", "Package version")
	files := group(catalog, "artifact", "Manage installation media and tools")
	named(add(files, "show", "Show a local artifact", c.artifacts))
	add(files, "list", "List local artifacts", c.artifacts)
	f = add(files, "add", "Verify and admit an artifact", c.artifacts)
	named(f)
	consent(f)
	f.StringVar(&c.file, "from-file", "", "Local artifact")
	f.StringVar(&c.url, "from-url", "", "Public HTTPS URL")
	f.StringVar(&c.urlFile, "from-url-file", "", "Private file containing an HTTPS URL or - for standard input")
	f.StringVar(&c.sha, "sha256", "", "Expected SHA-256 of the original file")
	f.StringVar(&c.packaging.Format, "format", "auto", "Package format (auto, binary, tar.gz, tar.xz, zip)")
	f.StringArrayVar(&c.packaging.Members, "member", nil, "Exact relative path (repeat for oc and kubectl, optionally name=path)")
	f = add(files, "delete", "Remove an unused installation artifact", c.deleteCatalog)
	named(f)
	consent(f)
	add(catalog, "verify", "Verify packages and artifacts", c.catalog)
	policy := group(root, "access", "Manage the controller's local session policy")
	f = add(policy, "check", "Evaluate delegated machine access without opening a session", c.accessCheck)
	contextFlag(f)
	named(f)
	f.StringVar(&c.user, "user", "", "Local account")
	f.StringVar(&c.kind, "kind", "", "Machine")
	f.StringVar(&c.action, "action", "", "rsh or exec")
	f = add(policy, "set", "Review and replace the access policy for a context", c.policy)
	contextFlag(f)
	consent(f)
	f.StringVar(&c.file, "from-file", "", "SessionAccessPolicy file")
	contextFlag(add(policy, "show", "Read the installed policy without expanding targets", c.policy))
	f = add(policy, "delete", "Remove the policy for this context identity", c.policy)
	contextFlag(f)
	consent(f)
	secrets := group(root, "secret", "Manage credentials in the context keyring")
	f = add(secrets, "describe", "Inspect credential versions, usage and expiry", c.describeSecret)
	named(f)
	contextFlag(f)
	f = add(secrets, "enroll", "Ask an installed Git service to issue its first Owner token", c.enrollSecret)
	named(f)
	contextFlag(f)
	sensitive(f)
	f.StringVar(&c.user, "user", "", "Numeric ID of the dedicated non-admin account")
	f.StringVar(&c.file, "from-file", "", "Owner-only file containing temporary administrator API authorization")
	f = add(secrets, "rotate", "Coordinate managed Git grants for a staged management token", c.rotateSecret)
	named(f)
	contextFlag(f)
	sensitive(f)
	f = add(secrets, "set", "Store a declared credential from a private file or standard input", c.setSecret)
	named(f)
	contextFlag(f)
	consent(f)
	f.StringVar(&c.file, "from-file", "", "Owner-only regular file")
	f.StringVar(&c.of, "of", "", "Producing Kind/name")
	f.StringVar(&c.part, "part", "", "Replace one part")
	f.StringVar(&c.expires, "expires", "", "Expiry date (YYYY-MM-DD)")
	f = add(secrets, "generate", "Generate missing credentials", c.generate)
	contextFlag(f)
	consent(f)
	f.StringVar(&c.name, "name", "", "Comma-separated Secret names")
	f.BoolVar(&c.renew, "renew", false, "Replace selected credentials and their dependent certificates")
	f = add(secrets, "list", "List declared credentials and their availability", c.listSecrets)
	contextFlag(f)
	f.BoolVar(&c.produced, "produced", false, "List credentials produced by native objects")
	f = add(secrets, "reveal", "Reveal one credential part and record the access", c.showSecret)
	named(f)
	contextFlag(f)
	f.StringVar(&c.of, "of", "", "Producing Kind/name")
	f.StringVar(&c.part, "part", "", "Part to reveal")
	f.StringVar(&c.outputFile, "output-file", "", "New owner-only output file")
	f = add(secrets, "delete", "Remove all unreferenced versions of a declared credential", c.deleteSecret)
	named(f)
	contextFlag(f)
	consent(f)
	f = add(secrets, "rekey", "Re-encrypt the context keyring", c.rotateKey)
	contextFlag(f)
	consent(f)
	root.InitDefaultHelpCmd()
	return root
}

func (c *command) catalog(ctx context.Context) error {
	packages, err := c.Store.PackagesContext(ctx)
	if err != nil {
		return err
	}
	if c.path == "catalog verify" {
		artifacts, err := c.Store.ArtifactsContext(ctx, true)
		if err != nil {
			c.result = map[string]any{"packages": packages, "artifacts": summaries(artifacts)}
			return err
		}
		shown, err := c.recheckProvenance(ctx, artifacts)
		c.result = map[string]any{"packages": packages, "artifacts": shown}
		return err
	}
	if c.path == "catalog addon show" {
		if c.name == "" {
			return invalid("--name required")
		}
		for _, p := range packages {
			if p.Ref.Name == c.name && (c.version == "" || c.version == p.Ref.Version) {
				c.result = p.Descriptor
				return nil
			}
		}
		return errors.New("package not found")
	}
	c.result = packages
	return ctx.Err()
}

type single struct {
	pflag.Value
	seen bool
}

func (v *single) Set(s string) error {
	if v.seen || s == "" {
		return errors.New("expected one nonempty value")
	}
	v.seen = true
	return v.Value.Set(s)
}
func strictFlags(cmd *cobra.Command) {
	for _, set := range []*pflag.FlagSet{cmd.PersistentFlags(), cmd.Flags()} {
		set.VisitAll(func(f *pflag.Flag) {
			if _, ok := f.Value.(*single); !ok && f.Name != "candidate" && f.Name != "member" {
				f.Value = &single{Value: f.Value}
			}
		})
	}
	for _, sub := range cmd.Commands() {
		strictFlags(sub)
	}
}

type inputSource struct {
	File       string `json:"file"`
	Field      string `json:"field"`
	Line       int    `json:"line"`
	Column     int    `json:"column,omitempty"`
	Directory  string `json:"directory,omitempty"`
	Repository string `json:"repository,omitempty"`
	Commit     string `json:"commit,omitempty"`
}

type diagnostic struct {
	Source  *inputSource      `json:"source,omitempty"`
	Object  map[string]string `json:"object,omitempty"`
	Actions []string          `json:"next,omitempty"`
	Details map[string]any    `json:"details,omitempty"`
	Next    string            `json:"-"`
	Code    string            `json:"code"`
	Class   string            `json:"class"`
	Message string            `json:"message"`
}

// Keep the text view of a decoded diagnostic in sync with the wire format.
func (d *diagnostic) UnmarshalJSON(raw []byte) error {
	type wire diagnostic
	var entry wire
	if err := json.Unmarshal(raw, &entry); err != nil {
		return err
	}
	*d = diagnostic(entry)
	d.Next = strings.Join(d.Actions, "\n")
	return nil
}

type document struct {
	Schema      string         `json:"schemaVersion"`
	Command     string         `json:"command"`
	OK          bool           `json:"ok"`
	Exit        int            `json:"exitCode"`
	Operation   *operationInfo `json:"operation,omitempty"`
	Result      any            `json:"result"`
	Diagnostics []diagnostic   `json:"diagnostics"`
}

// OUTPUT-15, the exit code of each class.
var classExit = map[string]int{"usage": 2, "refused": 3, "blocked": 1, "failed": 1, "waiting": 4, "defect": 70}

// OUTPUT-13, the first applicable exit code wins.
var exitOrder = []int{2, 3, 70, 130, 1, 4, 0}

// OUTPUT-22. The owning row states the class; the phase is the fallback for
// a code without a row. OUTPUT-28: refused never follows a managed effect.
func (c *command) classify(code, fallback string) string {
	row, err := specs.Explain(code)
	if err != nil || row.Class == "" || row.Class == "note" || row.Class == "refused" && c.finished {
		return fallback
	}
	return row.Class
}

// OUTPUT-36. An error without a listed code is a defect.
func (c *command) report(err error) int {
	if c.elevated {
		// The elevated command already wrote its complete response.
		return c.code
	}
	ds := []diagnostic{}
	var batch diagnosticBatch
	partial := errors.As(err, &batch) && (c.path == "machine check" || c.path == "machine discover" || c.path == "machine bmc info") && c.result != nil
	if err != nil {
		code, class := "cli.defect", "refused"
		interrupted := false
		if errors.Is(err, usage) {
			code, class = "cli.usage", "usage"
		} else if errors.Is(err, context.Canceled) {
			code, class, interrupted = "apply.interrupted", "failed", true
		} else if carried, ok := errorCode(err); ok {
			code = carried
		}
		if c.finished && class == "refused" {
			class = "failed"
		}
		if !c.finished && !partial {
			c.result = nil
		}
		fallback := class
		d := diagnostic{Code: code, Class: c.classify(code, fallback), Message: err.Error()}
		var renderer *workspace.RendererError
		if errors.As(err, &renderer) {
			d.Code = "trust.content-unavailable"
			d.Class = c.classify(d.Code, fallback)
			d.Message, d.Next = renderer.Problem, renderer.Remedy
		}
		var stalled *engine.CheckProgress
		if errors.As(err, &stalled) {
			d = c.stalledCheck(*stalled, fallback)
		}
		var remedy engine.Remedy
		if d.Next == "" && errors.As(err, &remedy) && remedy.Next != "" {
			d.Next = strings.ReplaceAll(remedy.Next, "<context>", c.context)
		}
		var mismatch *rebuildRequired
		if errors.As(err, &mismatch) {
			d.Message, _, _ = strings.Cut(d.Message, "\n")
			d.Details = map[string]any{"alternatives": mismatch.alternatives, "clusters": mismatch.targets}
			d.Next = mismatch.next
		}
		if len(batch) > 0 {
			ds = append(ds, batch...)
		} else if issues := diagnostics.Of(err); len(issues) > 0 {
			for _, issue := range issues {
				entry := diagnostic{Code: issue.Code, Class: c.classify(issue.Code, fallback), Message: issue.Message, Next: issue.Remediation}
				if id := issue.Object; id != nil {
					entry.Object = map[string]string{"kind": id.Kind, "name": id.Name}
				}
				if loc := issue.Source; loc != nil {
					entry.Source = &inputSource{File: loc.Path, Field: issue.Field, Line: loc.Line, Column: loc.Column, Directory: c.dir}
					if c.dir == "" && c.inputCommit != "" {
						entry.Source.Repository, entry.Source.Commit = api.Blueprint, c.inputCommit
					}
					path := loc.Path
					if c.dir != "" {
						path = filepath.Join(c.dir, path)
					}
					entry.Details = map[string]any{"file": path, "line": loc.Line, "field": issue.Field}
					if loc.Line > 0 {
						path += fmt.Sprintf(":%d", loc.Line)
					}
					if issue.Field != "" {
						path += " " + issue.Field
					}
					entry.Message = path + ": " + issue.Message
				}
				ds = append(ds, entry)
			}
		} else {
			ds = append(ds, d)
		}
		codes := []int{}
		if interrupted {
			codes = append(codes, 130)
		}
		for _, entry := range ds {
			if exit, ok := classExit[entry.Class]; ok {
				codes = append(codes, exit)
			}
		}
		c.code = slices.MinFunc(codes, func(a, b int) int { return slices.Index(exitOrder, a) - slices.Index(exitOrder, b) })
	}
	if err != nil && isSession(c.path) {
		c.code = 255
	}
	ds = append(ds, c.notes...)
	for i := range ds {
		c.guidance(&ds[i])
		if ds[i].Next != "" {
			ds[i].Actions = []string{ds[i].Next}
		}
	}
	doc := document{"v1alpha1", c.path, c.code == 0, c.code, c.operationInfo, c.result, ds}
	switch c.output {
	case "json":
		if json.NewEncoder(c.Out).Encode(doc) != nil {
			return 1
		}
	case "yaml":
		if writeYAML(c.Out, doc) != nil {
			return 1
		}
	default:
		combined := len(ds) > 0 && sharedFile(c.Out, c.Err)
		if combined && (c.shown != "" || c.progressShown) {
			fmt.Fprintln(c.Err)
		}
		c.printDiagnostics(ds)
		if err != nil {
			if hints := c.logFields(c.Err, ds); len(hints) != 0 {
				fmt.Fprintln(c.Err)
				c.writeFields(c.Err, c.Err, 4, hints)
			}
		}
		if err == nil || c.finished || partial {
			if err := c.printResult(combined); err != nil {
				return 1
			}
		}
	}
	return c.code
}

func writeYAML(w io.Writer, v any) error {
	data, err := yamlformat.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}
