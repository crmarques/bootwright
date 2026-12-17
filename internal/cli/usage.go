package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func checkWords(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	if !cmd.HasSubCommands() {
		return invalid("unexpected positional argument, use the named flags shown below")
	}
	cmd.SuggestionsMinimumDistance = 2
	msg := fmt.Sprintf("unknown command %q for %s", args[0], cmd.CommandPath())
	if len(args[0]) > 64 {
		return invalid("unknown command for " + cmd.CommandPath())
	}
	if choices := cmd.SuggestionsFor(args[0]); len(choices) > 0 && len(choices) <= 3 {
		msg += ". Did you mean " + strings.Join(choices, " or ") + "?"
	}
	return invalid(msg)
}

// Every command that accepts a list of names also accepts the task limit.
func multipleNames(path string) bool {
	switch path {
	case "get", "apply", "controller prepare", "preflight", "destroy", "forget",
		"machine exec", "machine enroll", "machine cp", "machine trust", "machine discover", "machine check",
		"machine power start", "machine power stop", "machine power restart", "machine media eject", "machine bmc info", "machine bmc restart",
		"secret generate", "git publish", "git sync", "git check":
		return true
	}
	return false
}

func parallelCommand(path string) bool {
	switch path {
	case "operation list", "catalog verify", "catalog artifact list", "catalog addon list",
		"context list", "context show", "status", "recovery status", "recovery activate",
		"diff", "operation resume", "operation replan", "controller check",
		"secret rotate", "secret list", "cluster exec", "git list", "git update":
		return true
	}
	return multipleNames(path)
}

// Check the command shape before opening a controller, elevating privileges
// or reading a context. Checks that depend on state stay in the handler.
func (c *command) checkUsage(cmd *cobra.Command) error {
	if cmd.Flags().Changed("ask-credentials") {
		if c.path == "preflight" && !c.observe {
			return invalid("--ask-credentials requires preflight --observe")
		}
		binding, input, ok := strings.Cut(c.askCredentials, "/")
		if !ok || binding == "" || input == "" || strings.Contains(input, "/") {
			return invalid("use --ask-credentials <binding>/<input>")
		}
		if !c.terminal() {
			return invalid("--ask-credentials requires an interactive terminal and text output")
		}
	}
	if isSession(c.path) && c.output != "text" {
		return invalid("sessions require --output text")
	}
	if (c.abandon || c.discardUnreadable) && (c.yes || c.accept != "") {
		return invalid("--abandon and --discard-unreadable are attended only and take no --yes or --accept")
	}
	if multipleNames(c.path) {
		if cmd.Flags().Changed("name") && c.name == "" {
			return invalid("--name requires a nonempty list")
		}
		if cmd.Flags().Changed("selector") {
			if c.name != "" {
				return invalid("--name and --selector cannot be combined")
			}
			if _, err := api.ParseSelector(c.selector); err != nil {
				return invalid(err.Error())
			}
		}
		if strings.HasPrefix(c.path, "machine ") && !oneOf(c.name, c.selector) {
			return invalid("choose either --name or --selector")
		}
	}
	if c.name != "" {
		names := map[string]bool{}
		for name := range strings.SplitSeq(c.name, ",") {
			if name == "" || names[name] || strings.ContainsAny(name, " \t\n\r") {
				return invalid("use distinct comma-separated names without spaces for --name")
			}
			names[name] = true
		}
		if len(names) > 1 && !multipleNames(c.path) {
			return invalid("select one resource with --name")
		}
	}
	required := ""
	switch c.path {
	case "apply", "controller prepare", "get", "preflight":
		if c.offline && c.observe {
			return invalid("--offline and --observe are mutually exclusive")
		}
		_, err := c.scope()
		return err
	case "destroy", "forget":
		return c.checkRetirement()
	case "maintenance replace member", "maintenance replace disk":
		return c.checkReplacement()
	case "operation show", "operation resume", "operation replan", "maintenance resume", "maintenance recover", "maintenance cancel":
		required = "id"
	case "recovery activate":
		required = "point"
	case "recovery reconstruct":
		if c.yes {
			return invalid("reconstruction requires attended approval")
		}
		required = "name from-git owner-id"
	case "access check":
		if c.kind != "Machine" || c.action != "rsh" && c.action != "exec" || (c.action == "exec") != (len(c.argv) > 0) || len(c.argv) > 0 && c.argv[0] == "" {
			return invalid("use --kind Machine with --action rsh or --action exec -- <command>")
		}
		required = "name user"
	case "secret enroll":
		required = "name user from-file"
	case "context init", "secret describe", "secret rotate", "catalog artifact show":
		required = "name"
	case "recovery inspect", "recovery verify":
		required = "from-file"
	case "git update":
		if strings.ContainsAny(c.repo, ", \t\n\r") {
			return invalid("select one repository with --name")
		}
		if c.local && c.base != "" {
			return invalid("use --local or --base, not both")
		}
		required = "from-dir"
	case "recovery export-git":
		required = "name output-file"
	case "recovery backup":
		required = "output-file"
	case "recovery restore", "access set":
		required = "from-file"
	case "git check":
		c.candidateCommits = map[string]string{}
		for _, pair := range c.candidates {
			name, id, ok := strings.Cut(pair, "=")
			if !ok || name == "" || len(id) != 40 || strings.Trim(id, "0123456789abcdef") != "" || c.candidateCommits[name] != "" {
				return invalid("use --candidate name=commit once per repository with a full 40-digit hexadecimal commit ID")
			}
			c.candidateCommits[name] = id
		}
	case "git log":
		if c.limit < 1 {
			return invalid("--limit must be positive")
		}
		required = "name"
	case "git clone":
		required = "name output-dir"
	case "git repair-access":
		required = "server"
	case "catalog addon add":
		if (c.dir == "") == (c.file == "") {
			return invalid("choose either --from-dir or --from-file")
		}
	case "catalog addon export":
		required = "name version output-dir"
	case "catalog addon delete":
		required = "name version"
	case "catalog artifact add":
		if err := c.packaging.Validate(c.name); err != nil {
			return invalid(err.Error())
		}
		if !oneOf(c.file, c.url, c.urlFile) {
			return invalid("choose exactly one of --from-file, --from-url or --from-url-file")
		}
		required = "name"
	case "secret set", "secret reveal":
		if !oneOf(c.name, c.of) {
			return invalid("choose either --name or --of")
		}
		if c.path == "secret reveal" {
			required = "part"
		}
	case "machine cp":
		required = "from to"
	case "machine enroll":
		if c.sshUser == "" {
			c.sshUser = c.Store.Account
		}
		if !sessionUser.MatchString(c.sshUser) {
			return invalid("supply a valid administrator login with --ssh-user")
		}
		if !cmd.Flags().Changed("ssh-ask-password") {
			c.askPassword = c.sshID == ""
		}
		if !cmd.Flags().Changed("sudo-ask-password") {
			c.askSudoPassword = c.askPassword && c.sshUser != "root"
		}
		if c.askSudoPassword && c.sshUser == "root" {
			return invalid("--sudo-ask-password requires a non-root existing account")
		}
		if c.sshID != "" && c.askPassword {
			return invalid("choose either --ssh-id-file or --ssh-ask-password")
		}
		c.kind = "Machine"
		_, err := c.scope()
		return err
	case "context use", "context delete", "secret delete", "git import", "git delete", "catalog addon show", "catalog artifact delete":
		required = "name"
	default:
		if !multipleNames(c.path) && (strings.HasPrefix(c.path, "machine ") || strings.HasPrefix(c.path, "cluster ")) {
			required = "name"
		}
	}
	var missing []string
	for _, name := range strings.Fields(required) {
		if !cmd.Flags().Changed(name) {
			missing = append(missing, "--"+name)
		}
	}
	if len(missing) > 0 {
		return invalid("required: " + strings.Join(missing, ", "))
	}
	return nil
}

func oneOf(values ...string) bool {
	n := 0
	for _, v := range values {
		if v != "" {
			n++
		}
	}
	return n == 1
}
