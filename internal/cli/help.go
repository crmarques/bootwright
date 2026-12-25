package cli

import (
	"fmt"
	"strings"
)

const intro = `Bootwright builds a platform from the files of an input repository, and hands it over to Git.

Usage: bootwright <command> [flags]

The first build, step by step:
  bootwright controller install                               prepare this host
  bootwright validate --repository <path>                     check the input files
  bootwright context init --name <name> --repository <path>   join the input with a name
  bootwright context use --name <name>                        choose it for the next commands
  bootwright secret list                                      see which secret values are missing
  bootwright plan                                             see what would be built
  bootwright apply                                            build it

Commands:
`

const outro = `
"bootwright <command> --help" explains a command. "bootwright explain --code <code>" explains an error.
Exit codes: 0 done, 1 something failed, 2 refused and nothing changed, 3 a check found something, 130 interrupted.
`

func (t *typed) helpText() string {
	if t.command != nil {
		return t.command.helpText()
	}
	var b strings.Builder
	b.WriteString(intro)
	for _, c := range commands() {
		fmt.Fprintf(&b, "  %-22s %s\n", c.name, c.does)
	}
	return b.String() + outro
}

func (c *command) helpText() string {
	var b strings.Builder
	fmt.Fprintln(&b, strings.TrimSpace(c.does+"\n"+c.more))
	switch c.asks {
	case forYes:
		b.WriteString("It shows what it will do, and asks before it changes something.\n")
	case forName, forBoth:
		b.WriteString("It shows what it will do. When data gets lost, it asks for the name of the context.\n")
	}
	line, flags := "Usage: bootwright "+c.name, append(c.allFlags(), flag{name: "--help", does: "Shows this help. Short: -h."})
	between := " ("
	for i, f := range flags {
		switch {
		case f.one && i+1 < len(flags) && flags[i+1].one:
			line, between = line+between+f.form(), " | "
		case f.one:
			line += between + f.form() + ")"
		case f.need:
			line += " " + f.form()
		default:
			line += " [" + f.form() + "]"
		}
	}
	if c.takesWords {
		line += " [-- <command>]"
	}
	fmt.Fprintf(&b, "\n%s\n\nFlags:\n", line)
	for _, f := range flags {
		fmt.Fprintf(&b, "  %-24s %s\n", f.form(), f.does)
	}
	return b.String()
}

func (f flag) form() string {
	if f.value == "" {
		return f.name
	}
	return f.name + " <" + f.value + ">"
}
