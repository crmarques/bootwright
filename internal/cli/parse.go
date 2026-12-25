package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
)

// flag is one flag of a command.
type flag struct {
	name  string
	value string // what the value is, for the help, or the possible ones as `a|b`. Empty: the flag is a switch.
	does  string
	need  bool // the command does nothing without it
	one   bool // exactly one of the flags with this mark is given
	pairs bool // it can be given several times
}

// typed is what the operator typed, after every check of the grammar.
type typed struct {
	*command // nil for the help of the whole program
	flags    map[string][]string
	words    []string // behind `--`
	help     bool
}

func (t *typed) has(name string) bool { return len(t.flags[name]) > 0 }

func (t *typed) get(name string) string {
	if t.has(name) {
		return t.flags[name][0]
	}
	return ""
}

// number gives the value of a flag that takes a whole number from 1 on, and 0 without the flag.
func (t *typed) number(flag string) (int, error) {
	if !t.has(flag) {
		return 0, nil
	}
	n, err := strconv.Atoi(t.get(flag))
	if err != nil || n < 1 {
		return 0, usage("the value of `%s` must be a whole number from 1 on", flag)
	}
	return n, nil
}

func usage(format string, args ...any) *fail.Error { return fail.New("cli.usage", format, args...) }

func isHelp(arg string) bool { return arg == "-h" || arg == "--help" }

// parse refuses everything that the grammar does not know (CLI-1). An error names what is known instead.
func parse(all []*command, args []string) (*typed, error) {
	t := &typed{flags: map[string][]string{}}
	if len(args) == 0 || isHelp(args[0]) {
		t.help = true
		return t, nil
	}
	words := 0
	for words < min(len(args), 2) && !strings.HasPrefix(args[words], "-") {
		words++
	}
	for n := words; n > 0 && t.command == nil; n-- {
		if i := slices.IndexFunc(all, func(c *command) bool { return c.name == strings.Join(args[:n], " ") }); i >= 0 {
			t.command, words = all[i], n
		}
	}
	if t.command == nil {
		return t, unknownCommand(all, args[:words])
	}
	e := t.parseFlags(args[words:])
	if e == nil && !t.help {
		e = t.check()
	}
	if e != nil {
		e.Next = "Run `bootwright " + t.name + " --help`."
		return t, e
	}
	return t, nil
}

func unknownCommand(all []*command, words []string) error {
	e := usage("there is no command `%s`", strings.Join(words, " "))
	e.Next = "Run `bootwright --help`. It lists every command."
	if len(words) == 0 {
		e.Message = "the command comes first, and its flags after it"
		return e
	}
	var names []string
	for _, c := range all {
		if names = append(names, c.name); strings.HasPrefix(c.name, words[0]+" ") {
			e.Detail = append(e.Detail, "there is `"+c.name+"`")
		}
	}
	if e.Detail == nil {
		e.Detail = nearest(strings.Join(words, " "), names)
	}
	return e
}

func (t *typed) parseFlags(args []string) *fail.Error {
	for i := 0; i < len(args); i++ {
		name, value, inside := strings.Cut(args[i], "=")
		if isHelp(name) {
			t.help = true
			return nil
		}
		if name == "--" && t.takesWords {
			t.words = args[i+1:]
			return nil
		}
		if !strings.HasPrefix(name, "-") { // the word itself can be a password
			return usage("the word at place %d after `%s` has no flag in front of it", i+1, t.name)
		}
		f := t.flag(name)
		if f == nil {
			e := usage("`%s` has no flag `%s`", t.name, name)
			e.Detail = nearest(name, t.flagNames())
			return e
		}
		switch {
		case f.value == "" && inside:
			return usage("the flag `%s` takes no value", name)
		case f.value == "":
			value = "yes"
		case !inside && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-"):
			i++
			value = args[i]
		}
		if value == "" || strings.Contains(f.value, "|") && !slices.Contains(strings.Split(f.value, "|"), value) {
			return usage("the flag `%s` needs a value: %s", name, f.form())
		}
		if t.has(name) && !f.pairs {
			return usage("the flag `%s` is given twice", name)
		}
		t.flags[name] = append(t.flags[name], value)
	}
	return nil
}

// check looks for what is missing.
func (t *typed) check() *fail.Error {
	var one []string
	given := 0
	for _, f := range t.allFlags() {
		if f.need && !t.has(f.name) {
			return usage("the flag `%s` is missing", f.form())
		}
		if f.one {
			one = append(one, "`"+f.name+"`")
			given += len(t.flags[f.name])
		}
	}
	if len(one) > 0 && given != 1 {
		return usage("`%s` needs exactly one of %s", t.name, strings.Join(one, " and "))
	}
	return nil
}

func (c *command) flag(name string) *flag {
	flags := c.allFlags()
	if i := slices.IndexFunc(flags, func(f flag) bool { return f.name == name }); i >= 0 {
		return &flags[i]
	}
	return nil
}

func (c *command) flagNames() []string {
	names := []string{"--help"}
	for _, f := range c.allFlags() {
		names = append(names, f.name)
	}
	return names
}

// nearest gives up to three known names that the operator can have meant.
func nearest(word string, known []string) []string {
	var lines []string
	for known = slices.Clone(known); len(lines) < 3; {
		name := definition.Similar(word, known)
		if name == "" {
			break
		}
		lines = append(lines, "did you mean "+name+"?")
		known = slices.DeleteFunc(known, func(k string) bool { return k == name })
	}
	return lines
}

// unknown refuses a name that nothing has (CLI-21). Without a similar one it shows the known ones.
func unknown(what, name string, known []string) error {
	const most = 20
	e := fail.New("cli.unknown", "there is no %s %q", what, name)
	if e.Detail = nearest(name, known); e.Detail == nil {
		e.Detail = slices.Sorted(slices.Values(known))
		if len(known) > most {
			e.Detail = append(e.Detail[:most], fmt.Sprintf("and %d more", len(known)-most))
		}
	}
	return e
}

// wantsJSON looks for `-o json` also when the rest of the line is wrong, so that an error has the right form too.
func wantsJSON(args []string) bool {
	if end := slices.Index(args, "--"); end >= 0 {
		args = args[:end]
	}
	at := slices.Index(args, "-o")
	return slices.Contains(args, "-o=json") || at >= 0 && at+1 < len(args) && args[at+1] == "json"
}
