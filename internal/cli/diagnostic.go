package cli

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/pflag"

	"github.com/crmarques/bootwright/specs"
)

// Escape only externally supplied fields. Never pass a whole styled line,
// a structured document or a raw credential through this function.
func plain(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch r {
		case '\\':
			b.WriteString("\\\\")
		case '\n':
			b.WriteString("\\n")
		case '\r':
			b.WriteString("\\r")
		case '\t':
			b.WriteString("\\t")
		default:
			if _, size := utf8.DecodeRuneInString(s[i:]); r == utf8.RuneError && size == 1 {
				fmt.Fprintf(&b, "\\x%02x", s[i])
			} else if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
				fmt.Fprintf(&b, "\\u%04x", r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func parserError(err error) error {
	if errors.Is(err, usage) {
		return err
	}
	var syntax *pflag.InvalidSyntaxError
	if errors.As(err, &syntax) {
		return invalid("invalid flag syntax, use --flag or --flag=value")
	}
	var bad *pflag.InvalidValueError
	if errors.As(err, &bad) {
		flag := bad.GetFlag()
		msg := "expected a single nonempty " + flag.Value.Type() + " value"
		if bad.GetValue() == "" {
			msg = "value cannot be empty"
		} else if flag.Changed {
			msg = "flag cannot be repeated"
		}
		return invalid("--" + flag.Name + ": " + msg)
	}
	return invalid(err.Error())
}

var markdownLink = regexp.MustCompile(`\[([^]]+)\]\([^)]*\)`)
var codePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*\.[a-z][a-z0-9-]*$`)

func prose(s string) string {
	return strings.ReplaceAll(markdownLink.ReplaceAllString(s, "$1"), "\x60", "")
}

var messages = map[string]string{
	"access.denied":              "Controller access was denied.",
	"controller.not-installed":   "The controller is not installed for this build.",
	"cli.not-confirmed":          "The change was not confirmed.",
	"cli.no-context":             "No current context is selected.",
	"cli.unknown-context":        "The requested context does not exist.",
	"cli.unknown-object":         "The requested object was not found.",
	"cli.empty-selection":        "The selection matched no objects.",
	"state.unknown-context":      "The requested context does not exist.",
	"state.context-exists":       "A context with this name already exists.",
	"state.local-required":       "Updating a GitOps repository requires --local.",
	"state.recovery-required":    "The restored context must be verified before changes.",
	"state.backup-due":           "The context needs a new backup.",
	"safety.acceptance-required": "The plan requires a matching acceptance ID.",
	"safety.unknown-state":       "The current state could not be verified.",
	"apply.interrupted":          "The operation was interrupted.",
}

func (c *command) guidance(d *diagnostic) {
	d.Message = strings.TrimSpace(strings.TrimPrefix(d.Message, d.Code+":"))
	if d.Message == d.Code || d.Message == "" {
		d.Message = messages[d.Code]
		if d.Message == "" {
			_, reason, _ := strings.Cut(d.Code, ".")
			d.Message = strings.ReplaceAll(reason, "-", " ") + "."
			if row, _ := specs.Explain(d.Code); row.Action != "" {
				d.Message += " " + prose(row.Action)
			}
		}
	}
	if d.Code == "cli.no-context" && d.Next == "" {
		d.Next = "bootwright context list"
	}
	if d.Next != "" || d.Class == "note" {
		return
	}
	if d.Code != "cli.usage" && codePattern.MatchString(d.Code) {
		if row, _ := specs.Explain(d.Code); row.Code != "" {
			d.Next = "bootwright explain --code " + d.Code
			return
		}
	}
	path := "bootwright"
	if c.current != nil && c.current.Name() != "help" {
		path = c.current.CommandPath()
	}
	d.Next = path + " --help"
}

func (c *command) printDiagnostics(ds []diagnostic) {
	for _, d := range ds {
		style := "1;31"
		if d.Class == "note" || d.Class == "waiting" {
			style = "1;33"
		}
		fmt.Fprintf(c.Err, "%s  %s\n", c.style(c.Err, style, d.Class+" ["+plain(d.Code)+"]"), plain(d.Message))
		if d.Code == "cli.usage" && c.current != nil {
			cmd := c.current
			if cmd.Name() == "help" {
				cmd = cmd.Root()
			}
			fmt.Fprintf(c.Err, "%s\n  %s\n", c.style(c.Err, "1", "Usage:"), synopsis(cmd, lineWidth(c.Err)))
		}
		if choices, ok := d.Details["alternatives"].([]string); ok {
			fmt.Fprintln(c.Err, c.style(c.Err, "1", "Choose one:"))
			for _, choice := range choices {
				fmt.Fprintf(c.Err, "  %s\n", plain(choice))
			}
		}
		if d.Next != "" {
			fmt.Fprintf(c.Err, "%s  %s\n", c.style(c.Err, "1", "Next:"), plain(d.Next))
		}
	}
}
