// Package cli owns command grammar, authorization prompts and presentation.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
	"github.com/crmarques/bootwright/internal/workspace/invokerfs"
	"github.com/crmarques/bootwright/internal/yamlformat"
	"github.com/crmarques/bootwright/specs"
)

type App struct {
	delegate   *delegation
	Controller *controller.Host
	Writer     invokerfs.Writer
	Local      services.LocalRunner
	Store      workspace.Store
	Reader     inputfs.Reader
	In         io.Reader
	Out, Err   io.Writer
}

type options struct {
	force                            bool
	target, disposition              string
	source, destination              string
	overwrite, askPassword           bool
	sshUser, sshID, node             string
	sudo                             bool
	argv                             []string
	output, color, context           string
	kind, name, selector             string
	dir, file, repo, message         string
	candidates                       []string
	part, expires, sha               string
	view, shell, version             string
	operation, logPath               string
	outputFile, accept, recoverPoint string
	replan, evidence, releaseRebuild string
	fromGit, ownerID                 string
	of, url, urlFile                 string
	all, undeclared                  bool
	produced                         bool
	limit                            int
	dry, yes, local, hard            bool
	effective, bindings              bool
	exitCode, observe                bool
	follow, renew, replace           bool
}

type command struct {
	deniedTarget  string
	operationInfo *operationInfo
	finished      bool
	App
	options
	path   string
	result any
	notes  []diagnostic
	code   int
}

func outputError(err error) error {
	if errors.Is(err, invokerfs.ErrNotEmpty) {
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
	root.SetArgs(args)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	cmd, err := root.ExecuteContextC(ctx)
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
		c.path = strings.TrimPrefix(cmd.CommandPath(), "bootwright ")
		err = invalid(err.Error())
	}
	return c.report(err)
}

func (c *command) commands() *cobra.Command {
	root := &cobra.Command{Use: "bootwright", Short: "Provision infrastructure and manage GitOps delivery", SilenceUsage: true, SilenceErrors: true}
	missingVerb := func(cmd *cobra.Command, _ []string) error {
		c.path = strings.TrimPrefix(cmd.CommandPath(), "bootwright ")
		if c.output == "text" {
			if err := cmd.Help(); err != nil {
				return err
			}
		}
		return invalid("select a command")
	}
	root.Args, root.RunE = cobra.NoArgs, missingVerb
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().StringVarP(&c.output, "output", "o", "text", "Output format (text, json, yaml)")
	root.PersistentFlags().StringVar(&c.color, "color", "auto", "Color mode (auto, always, never)")
	group := func(parent *cobra.Command, name, description string) *cobra.Command {
		cmd := &cobra.Command{Use: name, Short: description, Args: cobra.NoArgs, RunE: missingVerb}
		parent.AddCommand(cmd)
		return cmd
	}
	add := func(parent *cobra.Command, name, description string, run func(context.Context) error) *pflag.FlagSet {
		cmd := group(parent, name, description)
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
			if !slices.Contains([]string{"text", "json", "yaml"}, c.output) || !slices.Contains([]string{"auto", "always", "never"}, c.color) {
				return invalid("unknown output or color")
			}
			if c.delegate != nil {
				if !canDelegate(c.path) {
					return denied
				}
				if c.context == "" || cmd.Flags().Changed("ssh-user") || cmd.Flags().Changed("ssh-id-file") || cmd.Flags().Changed("ssh-ask-password") {
					return invalid("delegated commands require --context and the configured login")
				}
			}
			return c.controlled(cmd.Context(), run)
		}
		return cmd.Flags()
	}
	named := func(f *pflag.FlagSet) { f.StringVar(&c.name, "name", "", "Object name") }
	contextFlag := func(f *pflag.FlagSet) { f.StringVar(&c.context, "context", "", "Context (default current)") }
	folder := func(f *pflag.FlagSet) { f.StringVar(&c.dir, "from-dir", "", "Source directory") }
	consent := func(f *pflag.FlagSet) {
		f.BoolVar(&c.dry, "dry-run", false, "Preview without changing anything")
		f.BoolVar(&c.yes, "yes", false, "Accept ordinary changes")
	}
	sensitive := func(f *pflag.FlagSet) {
		consent(f)
		f.StringVar(&c.accept, "accept", "", "Acceptance ID from the reviewed preview")
	}
	scope := func(f *pflag.FlagSet) {
		contextFlag(f)
		f.StringVar(&c.kind, "kind", "", "Blueprint kind")
		f.StringVar(&c.name, "name", "", "Comma-separated names")
		f.StringVarP(&c.selector, "selector", "l", "", "Label selector")
	}
	consent(add(root, "install", "Prepare the controller for this build", c.setup))
	consent(add(root, "uninstall", "Remove an unused controller installation", c.setup))
	f := add(root, "validate", "Validate the current blueprint or a local folder", c.validate)
	folder(f)
	contextFlag(f)
	f.BoolVar(&c.effective, "effective", false, "Include the resolved objects")
	f = add(root, "get", "List the declared objects of a kind", c.get)
	scope(f)
	f = add(root, "apply", "Reconcile a blueprint or a selected scope", c.apply)
	scope(f)
	sensitive(f)
	f.StringVar(&c.releaseRebuild, "release-rebuild", "", "Choose replay or direct when Git and the installation version differ")
	f.StringVar(&c.replan, "replan", "", "Review a replacement for an unfinished operation")
	f.StringVar(&c.recoverPoint, "recover", "", "Reobserve a restored recovery point")
	f.BoolVar(&c.bindings, "with-bindings", false, "Include bindings of the selected targets")
	f = add(root, "destroy", "Retire recorded resources after checking dependents", c.retire)
	contextFlag(f)
	sensitive(f)
	named(f)
	f.StringVar(&c.kind, "kind", "", "Blueprint kind")
	f.StringVar(&c.target, "target", "", "Select one recorded target of a single add-on binding")
	f.StringVar(&c.disposition, "disposition", "", "Choose retain, detach or remove for selected add-on runs")
	f.StringVar(&c.replan, "replan", "", "Compare a replacement with the unfinished retirement")
	f.BoolVar(&c.all, "all", false, "Select all recorded managed resources")
	f.BoolVar(&c.undeclared, "undeclared", false, "Select records absent from the blueprint")
	f = add(root, "forget", "Relinquish management without touching the native resource", c.retire)
	contextFlag(f)
	consent(f)
	named(f)
	f.StringVar(&c.kind, "kind", "", "Blueprint kind")
	f = add(root, "logs", "Read operation events", c.logs)
	contextFlag(f)
	f.StringVar(&c.operation, "operation", "", "Operation ID (default most recent)")
	f.BoolVar(&c.follow, "follow", false, "Wait for a running operation to end")
	contextFlag(add(root, "status", "Show pinned work and recorded outcomes", c.status))
	f = add(root, "diff", "Compare the current blueprint with recorded requests", c.apply)
	contextFlag(f)
	f.BoolVar(&c.exitCode, "exit-code", false, "Exit with 1 for a difference")
	f.BoolVar(&c.observe, "observe", false, "Observe the native targets")
	machines := group(root, "machine", "Inspect machines and manage power and access")
	clusters := group(root, "cluster", "Open sessions on a cluster or its nodes")
	for _, parent := range []*cobra.Command{machines, clusters} {
		for _, verb := range []string{"rsh", "exec"} {
			description := "Open an interactive shell"
			if verb == "exec" {
				description = "Run one argument vector on the selected machines"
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
				if parent == machines {
					f.StringVarP(&c.selector, "selector", "l", "", "Machine label selector")
				}
			}
		}
	}
	for _, tool := range []string{"oc", "kubectl"} {
		f = add(clusters, tool, "Run the cluster's "+tool+" client", c.session)
		contextFlag(f)
		named(f)
	}
	f = add(machines, "enroll", "Establish and prove a provided machine's lifecycle login", c.enroll)
	named(f)
	contextFlag(f)
	consent(f)
	f.StringVar(&c.sshUser, "ssh-user", "", "Existing account with administration rights")
	f.StringVar(&c.sshID, "ssh-id-file", "", "Private key for the existing account")
	f.BoolVar(&c.askPassword, "ssh-ask-password", false, "Prompt for the existing account password")
	f = add(machines, "cp", "Copy a regular file or directory to the selected machines", c.copyFiles)
	contextFlag(f)
	consent(f)
	named(f)
	f.StringVar(&c.source, "from", "", "Local file or directory")
	f.StringVar(&c.destination, "to", "", "Absolute destination path")
	f.BoolVar(&c.overwrite, "overwrite", false, "Replace existing regular files atomically")
	f.StringVar(&c.sshUser, "ssh-user", "", "Override the login for this copy")
	f.StringVar(&c.sshID, "ssh-id-file", "", "Read a private key for this copy")
	f = add(machines, "discover", "Read hardware identity and direct disks without booting a host", c.discover)
	named(f)
	contextFlag(f)
	consent(f)
	f = add(machines, "check", "Read the recorded machine's identity, power and media", c.power)
	contextFlag(f)
	named(f)
	for _, verb := range []string{"start", "stop", "restart"} {
		f = add(machines, verb, "Request "+verb+" and verify the resulting power state", c.power)
		contextFlag(f)
		named(f)
		consent(f)
		if verb != "start" {
			f.BoolVar(&c.hard, "hard", false, "Force the operation without a graceful shutdown")
		}
	}
	f = add(group(machines, "media", "Manage recorded installation media"), "eject", "Release a verified installation image without changing power", c.power)
	contextFlag(f)
	named(f)
	consent(f)
	f = add(group(machines, "bmc", "Manage bare-metal controllers"), "restart", "Restart the BMC while preserving host power", c.power)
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
	consent(f)
	f.StringVar(&c.fromGit, "from-git", "", "Reconstruct from an independently verified HTTPS blueprint repository")
	f.StringVar(&c.ownerID, "owner-id", "", "Independently retained owner ID for Git reconstruction")
	f = add(contexts, "update", "Replace the tree with a reviewed folder", c.change)
	contextFlag(f)
	folder(f)
	consent(f)
	f.StringVar(&c.repo, "repository", "blueprint", "Repository name")
	f.StringVar(&c.message, "message", "", "Commit message")
	f.BoolVar(&c.local, "local", false, "Keep the commit local")
	f = add(contexts, "delete", "Remove a context after releasing all owned resources", c.deleteContext)
	named(f)
	sensitive(f)
	f = add(contexts, "backup", "Write an encrypted recovery archive", c.backup)
	contextFlag(f)
	f.StringVar(&c.outputFile, "output-file", "", "New recovery archive")
	f.StringVar(&c.evidence, "evidence", "", "Recovery receipts and data backup references")
	f = add(contexts, "restore", "Restore an authenticated recovery archive", c.restore)
	sensitive(f)
	f.StringVar(&c.file, "from-file", "", "Recovery archive")
	f.BoolVar(&c.replace, "replace", false, "Recover a matching context and preserve its newer evidence")
	named(add(contexts, "use", "Select the current context", c.use))
	add(contexts, "list", "List contexts", func(ctx context.Context) error { entries, err := c.Store.List(ctx); c.result = entries; return err })
	f = add(root, "schema", "Print the JSON schema", func(ctx context.Context) error {
		b, err := api.SchemaFor(api.Kind(c.kind), api.SchemaView(c.view))
		if err != nil {
			return invalid(err.Error())
		}
		c.path = ""
		_, err = fmt.Fprintln(c.Out, string(b))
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
	add(root, "version", "Print version, build ID and API version", func(ctx context.Context) error {
		v, id := "devel", "local"
		if info, ok := debug.ReadBuildInfo(); ok {
			if info.Main.Version != "" {
				v = info.Main.Version
			}
			for _, s := range info.Settings {
				if s.Key == "vcs.revision" {
					id = s.Value
				}
			}
		}
		c.result = map[string]string{"version": v, "build": id, "apiVersion": api.APIVersion}
		return nil
	})
	f = add(root, "completion", "Print shell completions", func(ctx context.Context) error {
		shell := c.shell
		c.path = ""
		switch shell {
		case "bash":
			return root.GenBashCompletionV2(c.Out, true)
		case "zsh":
			return root.GenZshCompletion(c.Out)
		case "fish":
			return root.GenFishCompletion(c.Out, true)
		case "powershell":
			return root.GenPowerShellCompletion(c.Out)
		}
		return invalid("choose bash, zsh, fish or powershell")
	})
	f.StringVar(&c.shell, "shell", "", "Shell name")
	repos := group(group(root, "git", "Inspect Git copies"), "repo", "Inspect local repositories")
	contextFlag(add(repos, "list", "Show local repository heads", c.repositories))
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
	catalog := group(root, "catalog", "Inspect the controller catalog")
	packages := group(catalog, "addon", "Inspect available add-ons")
	add(packages, "list", "List admitted packages", c.catalog)
	f = add(packages, "add", "Admit a versioned add-on", c.addPackage)
	folder(f)
	consent(f)
	f.StringVar(&c.file, "from-file", "", "Package archive (.tar.gz)")
	f.StringVar(&c.sha, "sha256", "", "Required SHA-256 of the archive")
	f = add(packages, "info", "Show the inputs and flow of an add-on", c.catalog)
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
	add(files, "list", "List local artifacts", c.artifacts)
	f = add(files, "add", "Verify and admit an artifact", c.artifacts)
	named(f)
	consent(f)
	f.StringVar(&c.file, "from-file", "", "Local artifact")
	f.StringVar(&c.url, "from-url", "", "Public HTTPS URL")
	f.StringVar(&c.urlFile, "from-url-file", "", "Private file containing an HTTPS URL or - for standard input")
	f.StringVar(&c.sha, "sha256", "", "Expected SHA-256")
	f = add(files, "delete", "Remove an unused installation artifact", c.deleteCatalog)
	named(f)
	consent(f)
	add(catalog, "verify", "Verify packages and artifacts", c.catalog)
	policy := group(root, "policy", "Manage the controller's local session policy")
	f = add(policy, "set", "Review and replace the access policy for a context", c.policy)
	contextFlag(f)
	consent(f)
	f.StringVar(&c.file, "from-file", "", "SessionAccessPolicy file")
	contextFlag(add(policy, "show", "Read the installed policy without expanding targets", c.policy))
	f = add(policy, "delete", "Remove the policy for this context identity", c.policy)
	contextFlag(f)
	consent(f)
	secrets := group(root, "secret", "Manage credentials in the context keyring")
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
	f = add(secrets, "show", "Reveal one credential part and record the access", c.showSecret)
	named(f)
	contextFlag(f)
	f.StringVar(&c.of, "of", "", "Producing Kind/name")
	f.StringVar(&c.part, "part", "", "Part to reveal")
	f.StringVar(&c.outputFile, "output-file", "", "New owner-only output file")
	f = add(secrets, "delete", "Remove all unreferenced versions of a declared credential", c.deleteSecret)
	named(f)
	contextFlag(f)
	consent(f)
	f = add(secrets, "rotate-key", "Re-encrypt the context keyring", c.rotateKey)
	contextFlag(f)
	consent(f)
	strictFlags(root)
	return root
}

func (c *command) catalog(ctx context.Context) error {
	packages, err := c.Store.Packages()
	if err != nil {
		return err
	}
	if c.path == "catalog verify" {
		artifacts, err := c.Store.Artifacts(true)
		c.result = map[string]any{"packages": packages, "artifacts": artifacts}
		return err
	}
	if c.path == "catalog addon info" {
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
			if _, ok := f.Value.(*single); !ok {
				f.Value = &single{Value: f.Value}
			}
		})
	}
	for _, sub := range cmd.Commands() {
		strictFlags(sub)
	}
}

type diagnostic struct {
	Details map[string]any `json:"details,omitempty"`
	Next    string         `json:"next,omitempty"`
	Code    string         `json:"code"`
	Class   string         `json:"class"`
	Message string         `json:"message"`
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

func (c *command) report(err error) int {
	ds := []diagnostic{}
	if err != nil {
		code, class := "input.invalid", "refused"
		c.code = 3
		if errors.Is(err, usage) {
			code, class, c.code = "cli.usage", "usage", 2
		} else if errors.Is(err, context.Canceled) {
			code, class, c.code = "apply.interrupted", "failed", 130
		} else if prefix, _, _ := strings.Cut(err.Error(), ":"); strings.Contains(prefix, ".") && !strings.ContainsAny(prefix, " /") {
			code = prefix
		}
		if c.finished {
			class = "failed"
			if c.code != 130 {
				c.code = 1
			}
		} else {
			c.result = nil
		}
		d := diagnostic{Code: code, Class: class, Message: err.Error()}
		var stalled *engine.CheckProgress
		if errors.As(err, &stalled) {
			d.Code = stalled.Code
			d.Message = stalled.Error()
			d.Details = map[string]any{"step": stalled.Step, "target": stalled.Target, "check": stalled.Check, "lastObservation": stalled.Last}
			d.Next = stalled.Next
		}
		var mismatch *rebuildRequired
		if errors.As(err, &mismatch) {
			d.Details = map[string]any{"alternatives": mismatch.alternatives, "clusters": mismatch.targets}
			d.Next = mismatch.next
		}
		if issues := diagnostics.Of(err); len(issues) > 0 {
			for _, issue := range issues {
				entry := diagnostic{Code: issue.Code, Class: class, Message: issue.Message, Next: issue.Remediation}
				if loc := issue.Source; loc != nil {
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
	}
	if err != nil && isSession(c.path) {
		c.code = 255
	}
	ds = append(ds, c.notes...)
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
		if err != nil {
			for _, entry := range ds[:len(ds)-len(c.notes)] {
				fmt.Fprintln(c.Err, entry.Message)
				if entry.Next != "" {
					fmt.Fprintln(c.Err, "Next", entry.Next)
				}
			}
		}
		for _, note := range c.notes {
			fmt.Fprintln(c.Err, note.Code, note.Message)
		}
		if err == nil || c.finished {
			if c.finished && c.operationInfo != nil {
				fmt.Fprintln(c.Out, "Operation", c.operationInfo.ID)
			}
			if c.result != nil && writeYAML(c.Out, c.result) != nil {
				return 1
			}
			if c.finished && err == nil {
				fmt.Fprintln(c.Out, "Next command    none")
			}
			if c.dry {
				fmt.Fprintln(c.Out, "Dry run. Nothing changed.")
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
