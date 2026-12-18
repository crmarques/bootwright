package cli

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/rivo/uniseg"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/specs"
)

func commandPath(cmd *cobra.Command) string {
	return strings.TrimPrefix(cmd.CommandPath(), "bootwright ")
}

func isTTY(stream any) bool {
	f, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// Standard streams may be separate descriptors for the same terminal or pipe.
func sharedFile(a, b any) bool {
	left, ok := a.(*os.File)
	right, other := b.(*os.File)
	if !ok || !other {
		return false
	}
	l, err := left.Stat()
	r, statErr := right.Stat()
	return err == nil && statErr == nil && os.SameFile(l, r)
}

func (c *command) style(w io.Writer, style, s string) string {
	if s == "" {
		return ""
	}
	if c.output == "text" && (c.color == "always" || c.color == "auto" && isTTY(w) && os.Getenv("TERM") != "dumb" && os.Getenv("NO_COLOR") == "") {
		return "\x1b[" + style + "m" + s + "\x1b[0m"
	}
	return s
}

func lineWidth(w io.Writer) int { return min(100, terminalWidth(w)) }

func terminalWidth(w io.Writer) int {
	if f, ok := w.(*os.File); ok {
		if n, _, err := term.GetSize(int(f.Fd())); err == nil && n > 0 {
			return n
		}
	}
	return 92
}

func wrap(text string, width, indent int) string {
	var b strings.Builder
	n := 0
	for _, word := range strings.Fields(text) {
		if n > 0 {
			if n+1+uniseg.StringWidth(word) > width {
				b.WriteString("\n" + strings.Repeat(" ", indent))
				n = 0
			} else {
				b.WriteByte(' ')
				n++
			}
		}
		b.WriteString(word)
		n += uniseg.StringWidth(word)
	}
	return b.String()
}

type helpRow struct{ label, description string }

var sections = map[string][]struct{ title, names string }{
	"bootwright": {
		{"Provisioning", "validate preflight diff apply"},
		{"Inspection", "get status logs"},
		{"Environment", "context git secret access"},
		{"Infrastructure", "machine cluster"},
		{"Lifecycle", "operation maintenance recovery destroy forget"},
		{"Administration", "controller catalog"},
		{"Reference", "explain schema completion version help"},
	},
	"machine": {
		{"Inspect and connect", "discover check enroll trust rsh exec cp"},
		{"Hardware", "power media bmc"},
	},
	"machine power": {{"Commands", "start stop restart"}},
	"context":       {{"Commands", "init list current use show delete"}},
	"operation":     {{"Commands", "list show resume replan"}},
	"maintenance":   {{"Commands", "status replace resume recover cancel"}},
	"recovery":      {{"Archives", "backup export-git inspect verify"}, {"Recovery", "restore reconstruct activate status"}},
	"secret":        {{"Inspect", "list describe reveal"}, {"Manage", "set generate rotate delete rekey"}},
	"git": {
		{"Inspect", "list log check clone"},
		{"Synchronize", "update sync publish import repair-access delete"},
	},
	"controller":       {{"Commands", "install status check prepare uninstall"}},
	"catalog addon":    {{"Commands", "list show add export delete"}},
	"catalog artifact": {{"Commands", "list show add delete"}},
	"access":           {{"Commands", "show check set delete"}},
}

var examples = map[string]string{
	"bootwright":                 "validate --from-dir ./blueprint",
	"machine bmc info":           "machine bmc info -l group=blue",
	"machine":                    "machine check --name node-1,node-2",
	"machine enroll":             "machine enroll -l role=worker --parallelism 4 --dry-run",
	"machine exec":               "machine exec --name node-1,node-2 -- uptime",
	"cluster oc":                 "cluster oc --name east -- get nodes",
	"cluster kubectl":            "cluster kubectl --name east -- get pods -A",
	"apply":                      "apply --kind Machine --name node-1 --dry-run",
	"get":                        "get --kind Machine -l site=east",
	"maintenance replace member": "maintenance replace member --kind CephCluster --name storage --from node-1 --to node-2 --dry-run",
	"maintenance replace disk":   "maintenance replace disk --kind CephCluster --name storage --machine node-1 --from old --to new --dry-run",
	"git update":                 "git update --context lab --from-dir ./blueprint --dry-run",
	"recovery":                   "recovery inspect --from-file platform.bwbackup",
	"preflight":                  "preflight --offline",
	"context init":               "context init --name lab --from-dir ./input-files --default",
	"controller check":           "controller check --context lab",
	"controller prepare":         "controller prepare --context lab --dry-run",
	"access check":               "access check --user operator --kind Machine --name worker-1 --action exec -- uptime",
	"git check":                  "git check --name blueprint",
	"explain":                    "explain --code cli.usage",
}

func synopsis(cmd *cobra.Command, width int) string {
	forms := specs.CommandHelp(commandPath(cmd)).Forms
	if cmd.HasSubCommands() {
		forms = []string{strings.TrimPrefix(cmd.CommandPath(), "bootwright") + " <command>"}
	}
	var lines []string
	for _, form := range forms {
		before, payload, ok := strings.Cut(form, " -- ")
		line := "bootwright " + strings.TrimSpace(before) + " [flags]"
		if ok {
			line += " -- " + payload
		}
		lines = append(lines, wrap(line, width-4, 4))
	}
	return strings.Join(lines, "\n    ")
}

var flagLabels = map[string]string{
	"from-dir": "dir", "output-dir": "dir", "from-file": "file", "output-file": "file",
	"ssh-id-file": "file", "from-url": "url", "from-url-file": "file", "release-rebuild": "method",
	"accept": "id", "parallelism": "count", "selector": "selector", "candidate": "name=commit", "member": "path", "format": "format", "base": "commit", "output": "format", "color": "mode",
	"context": "name", "name": "name", "kind": "kind", "version": "version", "operation": "id",
	"action": "action", "user": "user", "machine": "machine", "from": "source", "to": "destination", "id": "id", "point": "id", "shell": "shell", "view": "view", "code": "code",
}

func flagRows(path string, flags *pflag.FlagSet) []helpRow {
	var rows []helpRow
	flags.VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		key := "--" + f.Name
		if f.Shorthand != "" {
			key = "-" + f.Shorthand + ", " + key
		}
		value := f.Value.Type()
		if value != "bool" {
			if value == "string" || value == "stringArray" {
				value = flagLabels[f.Name]
				if value == "" {
					value = "value"
				}
			}
			if f.Name == "name" && multipleNames(path) {
				value = "list"
			}
			key += " <" + value + ">"
		}
		desc := f.Usage
		if f.Name == "name" && multipleNames(path) && strings.HasPrefix(path, "machine ") {
			desc = "One name or a comma-separated list of distinct names"
		}
		if f.Name == "help" {
			desc = "Show help for this command"
		}
		if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "[]" && !strings.Contains(desc, "(default ") {
			desc += " (default " + f.DefValue + ")"
		}
		rows = append(rows, helpRow{key, desc})
	})
	return rows
}

func mode(mark string) string {
	switch {
	case strings.HasPrefix(mark, "C;"):
		return "C/S"
	case mark == "C, S":
		return "C/S"
	case mark == "R (reveal)":
		return "R!"
	}
	return mark
}

func (c *command) helpText(cmd *cobra.Command) string {
	width := lineWidth(c.Out)
	var b strings.Builder
	heading := func(text string) { fmt.Fprintf(&b, "\n\n  %s\n\n", c.style(c.Out, accent, text+":")) }
	rows := func(title string, items []helpRow) {
		if len(items) == 0 {
			return
		}
		heading(title)
		maxLen := 0
		if title != "Flags" && title != "Global flags" {
			maxLen = 18
		}
		for _, item := range items {
			maxLen = max(maxLen, len(item.label))
		}
		indent := maxLen + 7
		for i, item := range items {
			if i > 0 {
				b.WriteByte('\n')
			}
			if width-indent < 30 {
				fmt.Fprintf(&b, "    %s\n      %s", c.style(c.Out, identity, item.label), wrap(item.description, width-6, 6))
			} else {
				fmt.Fprintf(&b, "    %s%s   %s", c.style(c.Out, identity, item.label), strings.Repeat(" ", maxLen-len(item.label)), wrap(item.description, width-indent, indent))
			}
		}
	}
	path := commandPath(cmd)
	b.WriteString("  " + c.style(c.Out, identity, wrap(cmd.Short, width-2, 2)))
	mark := specs.CommandHelp(path).Mark
	if mark != "" {
		meanings := map[string]string{"R": "read only", "R!": "reveals a secret and logs access", "X": "utility or direct session", "C": "changes state", "S": "sensitive change", "C/S": "may require sensitive approval"}
		meaning := meanings[mode(mark)]
		if isSession(path) {
			meaning = "direct session, forwarded commands can change the target"
		}
		fmt.Fprintf(&b, "\n\n    %s", wrap("Mode: "+mark+" ("+meaning+")", width-4, 4))
	}
	heading("Usage")
	b.WriteString("    " + synopsis(cmd, width))
	commands := map[string]helpRow{}
	for _, sub := range cmd.Commands() {
		if sub.Hidden {
			continue
		}
		label := sub.Name()
		if sub.HasSubCommands() {
			label += " ..."
		} else {
			label = fmt.Sprintf("%-14s %s", label, mode(specs.CommandHelp(commandPath(sub)).Mark))
		}
		commands[sub.Name()] = helpRow{label, sub.Short}
	}
	for _, section := range sections[path] {
		var items []helpRow
		for _, name := range strings.Fields(section.names) {
			if item, ok := commands[name]; ok {
				items = append(items, item)
				delete(commands, name)
			}
		}
		rows(section.title, items)
	}
	var rest []helpRow
	for _, sub := range cmd.Commands() {
		if item, ok := commands[sub.Name()]; ok {
			rest = append(rest, item)
		}
	}
	rows("Commands", rest)
	if len(commands) > 0 || len(sections[path]) > 0 {
		b.WriteString("\n\n  " + wrap("R read only · R! reveal · C change · S sensitive · X utility or direct session", width-2, 2))
	}
	cmd.InitDefaultHelpFlag()
	local := flagRows(path, cmd.LocalNonPersistentFlags())
	var flags, globals []helpRow
	for _, item := range local {
		if strings.HasPrefix(item.label, "-h,") {
			globals = append(globals, item)
		} else {
			flags = append(flags, item)
		}
	}
	rows("Flags", flags)
	inherited := cmd.InheritedFlags()
	if !cmd.HasParent() {
		inherited = cmd.PersistentFlags()
	}
	rows("Global flags", append(globals, flagRows(path, inherited)...))
	if example := examples[path]; example != "" {
		heading("Example")
		b.WriteString("    " + c.style(c.Out, "1", wrap("bootwright "+example, width-4, 4)))
	}
	if cmd.HasSubCommands() {
		b.WriteString("\n\n  " + wrap("Run "+cmd.CommandPath()+" <command> --help for details.", width-2, 2))
	}
	return b.String() + "\n"
}

// Inspect only presentation options before parsing. Cobra can stop at an
// invalid flag before reaching --output. Never scan the forwarded payload.
func (c *command) presentation(root *cobra.Command, args []string) (*cobra.Command, bool) {
	cmd := root
	help := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if arg == "--help" || arg == "-h" {
			help = true
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			parent := cmd
			if cmd.Name() == "help" {
				parent = root
			}
			for _, sub := range parent.Commands() {
				if sub.Name() == arg {
					cmd = sub
					break
				}
			}
			continue
		}
		key, value, inline := strings.Cut(arg, "=")
		if strings.HasPrefix(key, "-o") && len(key) > 2 {
			key, value, inline = "-o", arg[2:], true
		}
		if key != "--color" && key != "--output" && key != "-o" {
			continue
		}
		if !inline {
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				continue
			}
			i++
			value = args[i]
		}
		if key == "--color" {
			c.color = value
		} else {
			c.output = value
		}
	}
	return cmd, help
}

func (c *command) showHelp(cmd *cobra.Command, incomplete bool) int {
	text := c.helpText(cmd)
	if c.output != "json" && c.output != "yaml" {
		if _, err := io.WriteString(c.Out, text); err != nil {
			return 1
		}
		if incomplete {
			return 2
		}
		return 0
	}
	c.path = commandPath(cmd)
	c.result = map[string]string{"help": text}
	if incomplete {
		c.code = 2
		c.notes = append(c.notes, diagnostic{Code: "cli.usage", Class: "usage", Message: "Choose a command.", Next: cmd.CommandPath() + " --help"})
	}
	return c.report(nil)
}

func (c *command) displayOptions() error {
	if !slices.Contains([]string{"text", "json", "yaml"}, c.output) {
		return invalid("choose text, json or yaml for --output")
	}
	if !slices.Contains([]string{"auto", "always", "never"}, c.color) {
		return invalid("choose auto, always or never for --color")
	}
	return nil
}

// Cobra retains flag completers globally. Register them only for an actual
// shell completion request, without reading a context or probing the host.
func completeFlags(cmd *cobra.Command) {
	flags := cmd.LocalFlags()
	flags.VisitAll(func(f *pflag.Flag) {
		var values []string
		switch f.Name {
		case "color":
			values = []string{"auto", "always", "never"}
		case "format":
			values = []string{"auto", "binary", "tar.gz", "tar.xz", "zip"}
		case "output":
			values = []string{"text", "json", "yaml"}
		case "shell":
			values = []string{"bash", "zsh", "fish", "powershell"}
		case "view":
			values = []string{"authored", "effective"}
		case "disposition":
			values = []string{"retain", "detach", "remove"}
		case "release-rebuild":
			values = []string{"direct", "replay"}
		case "action":
			values = []string{"rsh", "exec"}
		case "kind":
			switch commandPath(cmd) {
			case "maintenance replace member":
				values = []string{"CephCluster", "OpenShiftCluster"}
			case "maintenance replace disk":
				values = []string{"CephCluster"}
			case "access check":
				values = []string{"Machine"}
			}
			if len(values) != 0 {
				break
			}
			for _, kind := range api.Kinds() {
				if cmd.Name() == "schema" || kind.Location() == api.Input {
					values = append(values, string(kind))
				}
			}
		default:
			return
		}
		_ = cmd.RegisterFlagCompletionFunc(f.Name, cobra.FixedCompletions(values, cobra.ShellCompDirectiveNoFileComp))
	})
	for _, sub := range cmd.Commands() {
		completeFlags(sub)
	}
}
