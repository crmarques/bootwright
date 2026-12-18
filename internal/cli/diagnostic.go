package cli

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/pflag"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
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

func listed(code string) bool {
	row, err := specs.Explain(code)
	return err == nil && row.Code == code && code != ""
}

// OUTPUT-22, OUTPUT-35. The error chain names the code, outermost first and
// joined members in order. A text prefix is the last resort for each member
// and counts only when a Diagnostics row lists it. The failed proof of
// absence wins over the failures joined with it.
func errorCode(err error) (string, bool) {
	if errors.Is(err, diagnostics.ErrAbsenceNotProved) {
		return diagnostics.Carried(diagnostics.ErrAbsenceNotProved)
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		if code, ok := diagnostics.Carried(e); ok {
			return code, true
		}
		if joined, ok := e.(interface{ Unwrap() []error }); ok {
			for _, member := range joined.Unwrap() {
				if code, ok := errorCode(member); ok {
					return code, true
				}
			}
			break
		}
	}
	prefix, _, _ := strings.Cut(err.Error(), ":")
	return prefix, listed(prefix)
}

func prose(s string) string {
	return strings.ReplaceAll(markdownLink.ReplaceAllString(s, "$1"), "\x60", "")
}

var messages = map[string]string{
	"access.denied":              "Controller access was denied.",
	"controller.not-installed":   "The controller is not installed for this build.",
	"cli.not-confirmed":          "The change was not confirmed.",
	"cli.no-context":             "No current context is selected.",
	"cli.unknown-object":         "The requested object was not found.",
	"cli.empty-selection":        "The selection matched no objects.",
	"state.context-exists":       "A context with this name already exists.",
	"state.local-required":       "Updating a GitOps repository requires --local.",
	"state.recovery-required":    "The restored context must be verified before changes.",
	"state.backup-due":           "The context needs a new backup.",
	"safety.acceptance-required": "The plan requires a matching acceptance ID.",
	"safety.unknown-state":       "The current state could not be verified.",
	"apply.interrupted":          "The operation was interrupted.",
}

// The same access code covers SSH sessions and Kubernetes clients.
// Preserve a specific failure from the provider whenever one is available.
func (c *command) accessGuidance(d *diagnostic) {
	var message string
	switch c.path {
	case "cluster oc", "cluster kubectl":
		if d.Code == "access.not-applicable" {
			message = "Ceph clusters support SSH through cluster rsh or cluster exec."
			if d.Next == "" {
				d.Next = "bootwright cluster rsh --help"
			}
		} else {
			message = "Check the cluster API endpoint and the administrator kubeconfig in this context."
		}
	case "machine enroll":
		if d.Code == "access.not-applicable" {
			message = "Enrollment requires a provided Machine with SSH access."
		} else {
			message = "Check the Machine's SSH address and lifecycle key pair before enrollment."
		}
	case "machine trust":
		message = "Check the Machine's SSH address and port before verifying the host key."
	case "machine exec", "machine rsh", "machine cp", "cluster rsh", "cluster exec":
		message = "Check the target Machine's SSH address, login and private key."
	default:
		return
	}
	if d.Message == d.Code || d.Message == "" {
		d.Message = message
	}
	if d.Next != "" {
		return
	}
	if c.context != "" && c.name != "" && c.sshID == "" && c.delegate == nil && d.Code == "access.not-ready" {
		switch c.path {
		case "machine enroll", "machine trust", "machine exec", "machine rsh", "machine cp":
			d.Next = "bootwright get --context " + c.context + " --kind Machine --name " + c.name + " -o yaml"
			return
		case "cluster oc", "cluster kubectl":
			d.Next = "bootwright get --context " + c.context + " --kind OpenShiftCluster --name " + c.name + " -o yaml"
			return
		}
	}
	d.Next = "bootwright " + c.path + " --help"
}

func (c *command) guidance(d *diagnostic) {
	d.Message = strings.TrimSpace(strings.TrimPrefix(d.Message, d.Code+":"))
	if d.Code == "access.not-ready" || d.Code == "access.not-applicable" {
		c.accessGuidance(d)
	}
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
	if check, ok := c.result.(copyCheck); ok && check.initial && check.Checks.Readiness.Live == "unknown" && d.Code == "compatibility.not-compatible" {
		d.Message = "This context has no installation evidence yet. Review the findings and repeat the Git check after provisioning and publication."
		d.Next = "bootwright preflight --offline --context " + c.context
	}
	if d.Code == "cli.no-context" && d.Next == "" {
		d.Next = "bootwright context list"
		if c.path == "git update" && c.context == "" && c.repo != "blueprint" {
			d.Message += ". The --name flag selects a repository. Use --context to select the context."
			d.Next = "bootwright git update --context <context> --from-dir <dir> --dry-run"
		}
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
	for i, d := range ds {
		if i > 0 {
			fmt.Fprintln(c.Err)
		}
		mark, style := "!", failure
		if d.Class == "note" || d.Class == "waiting" {
			mark, style = "○", attention
		}
		fmt.Fprintf(c.Err, "  %s\n\n    %s\n", c.style(c.Err, style, mark+" "+d.Class+" ["+plain(d.Code)+"]"), wrap(plain(d.Message), lineWidth(c.Err)-4, 4))
		if d.Code == "cli.usage" && c.current != nil {
			cmd := c.current
			if cmd.Name() == "help" {
				cmd = cmd.Root()
			}
			fmt.Fprintf(c.Err, "\n  %s\n\n    %s\n", c.style(c.Err, accent, "Usage:"), synopsis(cmd, lineWidth(c.Err)))
		}
		if choices, ok := d.Details["alternatives"].([]string); ok {
			fmt.Fprintln(c.Err, "\n  "+c.style(c.Err, accent, "Choose one:")+"\n")
			for _, choice := range choices {
				fmt.Fprintf(c.Err, "    %s\n", plain(choice))
			}
		}
		if d.Next != "" {
			fmt.Fprintf(c.Err, "    %s  %s\n", c.style(c.Err, muted, "Next:"), c.style(c.Err, "1", plain(d.Next)))
		}
	}
}

type diagnosticBatch []diagnostic

func (b diagnosticBatch) Error() string { return fmt.Sprintf("%s: %s", b[0].Code, b[0].Message) }

func (c *command) stalledCheck(p engine.CheckProgress, fallback string) diagnostic {
	d := diagnostic{
		Code: p.Code, Class: c.classify(p.Code, fallback), Message: p.Error(), Next: p.Next,
		Details: map[string]any{"step": p.Step, "target": p.Target, "check": p.Check, "lastObservation": p.Last},
	}
	if p.Cause != "" {
		d.Details["cause"] = p.Cause
		if !p.Remedied {
			if raw := c.hints.raw[p.Step]; raw != "" {
				d.Next = raw
			} else if c.hints.events != "" {
				d.Next = c.hints.events
			}
		}
	}
	d.Next = strings.ReplaceAll(d.Next, "<context>", c.context)
	return d
}

// Explain the shared disk policy once, including in dry runs and observed
// preflight. An interrupted install can still be pinned to an older commit.
func explainRootPolicy(decisions []engine.Decision, commit string, continuing bool) {
	for i, d := range decisions {
		if d.Decision != "blocked" || d.Reason != "safety.isolation-required" || !strings.Contains(d.Note, "/etc/bootwright/inventory/") {
			continue
		}
		note := ". Blueprint " + commit + " requires a blank OS disk for these inspections (spec.hardware.rootDisk.onInstall defaults to requireBlank). "
		if continuing {
			note += "This operation pins its original commit. Review operation list before replanning."
		} else {
			note += "For OS disk reuse, declare onInstall: overwrite, sizeBytes and WWN or serialNumber per machine. Data disk policy is separate. Check the counts in bootwright validate --from-dir <rendered-dir>, then preview bootwright git update --from-dir <rendered-dir> --dry-run."
		}
		decisions[i].Note += note
		return
	}
}

// Group consecutive identical failures without changing plan order. Keep
// target-specific progress separate and never copy a decision's approval pin.
func (c *command) blockedPreview(decisions []engine.Decision) error {
	var blocked diagnosticBatch
	for len(decisions) > 0 {
		d := decisions[0]
		decisions = decisions[1:]
		if d.Decision != "blocked" {
			continue
		}
		code, note := d.Reason, d.Note
		if !listed(code) {
			code, note = "safety.unknown-state", strings.TrimSpace(d.Reason+" "+note)
		}
		if p := d.Progress; p.Step != "" {
			p.Code = code
			entry := c.stalledCheck(p, "blocked")
			if note != "" {
				entry.Message += ". " + note
			}
			blocked = append(blocked, entry)
			continue
		}
		steps := []string{d.Step}
		for len(decisions) > 0 {
			next := decisions[0]
			if next.Decision != "blocked" || next.Progress.Step != "" || next.Reason != d.Reason || next.Note != d.Note || next.Next != d.Next {
				break
			}
			steps = append(steps, next.Step)
			decisions = decisions[1:]
		}
		message := strings.Join(steps, ", ")
		if note != "" {
			message += " — " + note
		}
		entry := diagnostic{Code: code, Class: c.classify(code, "blocked"), Message: message, Details: map[string]any{"steps": steps}}
		machine, single := strings.CutPrefix(d.Step, "Machine/")
		single = single && !strings.Contains(machine, "/") && len(steps) == 1
		if code == "access.not-ready" && single && c.context != "" {
			entry.Next = "bootwright machine enroll --context " + c.context + " --name " + machine + " --dry-run"
		}
		if code == "safety.isolation-required" && strings.Contains(note, "/etc/bootwright/inventory/") {
			if c.context != "" {
				entry.Next = "bootwright get --context " + c.context + " --kind Machine"
				if single {
					entry.Next += " --name " + machine
				}
				entry.Next += " -o yaml"
			}
		}
		if code == "safety.unknown-state" && c.context != "" {
			entry.Next = "bootwright preflight --observe --context " + c.context
		}
		if d.Next != "" {
			entry.Next = strings.ReplaceAll(d.Next, "<context>", c.context)
		}
		blocked = append(blocked, entry)
	}
	if len(blocked) == 0 {
		return nil
	}
	return blocked
}
