package cli

import (
	"io"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// PresentationOptions holds choices and injected capabilities; it discovers nothing.
type PresentationOptions struct {
	Format, Color, Detail, Progress, Command string
	ASCII                                    bool
	Width                                    int
	Columns, Rows                            func() int
	HoldInputEcho                            func() (release func())
	NoColor, Dumb                            bool
}

// StructuredSecretInputDiagnostic refuses a structured command's terminal input.
func StructuredSecretInputDiagnostic() diagnostics.Diagnostic {
	return diagnostics.Diagnostic{
		Severity: "error", Code: "cli.usage",
		Message:     "structured output requires secret input from a pipe or file",
		Remediation: "pipe the secret into this command, or use --value-file or --password-file",
	}
}

type presentationWriter struct {
	writer  io.Writer
	options PresentationOptions
	flow    *presentationFlow
}

// A section boundary is written only when both neighbouring sections produce
// output. Presentation options can be rebound without losing the boundary.
type presentationFlow struct {
	mu      sync.Mutex
	wrote   bool
	pending bool
}

func (w *presentationWriter) Write(data []byte) (int, error) {
	w.flow.mu.Lock()
	defer w.flow.mu.Unlock()
	if len(data) == 0 {
		return 0, nil
	}
	if w.flow.pending && data[0] != '\n' {
		if _, err := io.WriteString(w.writer, "\n"); err != nil {
			return 0, err
		}
		w.flow.pending = false
	}
	n, err := w.writer.Write(data)
	if n > 0 {
		w.flow.wrote, w.flow.pending = true, false
	}
	return n, err
}

// WithPresentation attaches rendering choices to a stream.
func WithPresentation(out io.Writer, options PresentationOptions) io.Writer {
	if out == nil {
		out = io.Discard
	}
	if wrapped, ok := out.(*presentationWriter); ok {
		return &presentationWriter{writer: wrapped.writer, options: normalizePresentation(options), flow: wrapped.flow}
	}
	return &presentationWriter{writer: out, options: normalizePresentation(options), flow: &presentationFlow{}}
}

func sectionPresentation(out io.Writer) io.Writer {
	if out == nil {
		return nil
	}
	if _, ok := out.(*presentationWriter); ok {
		return out
	}
	return WithPresentation(out, PresentationOptions{})
}

func separatePresentation(out io.Writer) {
	if w, ok := out.(*presentationWriter); ok {
		w.flow.mu.Lock()
		defer w.flow.mu.Unlock()
		w.flow.pending = w.flow.wrote
	}
}

func normalizePresentation(options PresentationOptions) PresentationOptions {
	if options.Format == "" {
		options.Format = "text"
	}
	if options.Color == "" {
		options.Color = "auto"
	}
	if options.Detail == "" {
		options.Detail = "compact"
	}
	if options.Progress == "" {
		options.Progress = "auto"
	}
	return options
}

func presentationFor(out io.Writer) PresentationOptions {
	if configured, ok := out.(*presentationWriter); ok {
		return configured.options
	}
	return normalizePresentation(PresentationOptions{})
}

func (o PresentationOptions) columns() int {
	width, terminal := 96, 0
	if o.Columns != nil {
		terminal = o.Columns()
		if terminal > 0 {
			width = terminal
		}
	}
	if o.Width > 0 {
		width = o.Width
		if terminal > 0 {
			width = min(width, terminal)
		}
	}
	return max(1, width-1)
}

func (o PresentationOptions) colored() bool {
	if o.Format == "json" || o.Format == "yaml" || o.Color == "never" {
		return false
	}
	if o.Color == "always" {
		return true
	}
	return !o.NoColor && !o.Dumb && o.Columns != nil && o.Columns() > 0
}

func presentationStyle(value, code string, options PresentationOptions) string {
	if value == "" || !options.colored() {
		return value
	}
	return "\x1b[" + code + "m" + value + "\x1b[0m"
}

func styleIdentity(value string, options PresentationOptions) string {
	return presentationStyle(value, "1;97", options)
}

func styleMuted(value string, options PresentationOptions) string {
	return presentationStyle(value, "38;5;245", options)
}

func styleCommand(value string, options PresentationOptions) string {
	return presentationStyle(value, "1", options)
}

func styleAccent(value string, options PresentationOptions) string {
	return presentationStyle(value, "1;38;5;69", options)
}

func styleState(value string, options PresentationOptions) string {
	return presentationStyle(value, stateStyleCode(value), options)
}

func styleStatusSymbol(symbol, state string, options PresentationOptions) string {
	return presentationStyle(symbol, stateStyleCode(state), options)
}

func stateStyleCode(value string) string {
	code := "38;5;245"
	state := strings.ToLower(strings.Trim(value, "[]"))
	if word, _, found := strings.Cut(state, " "); found {
		state = word
	}
	const updating = "update"
	switch state {
	case "ok", "done", "ready", "passed", "success", "complete", "completed", "verified", "available", "on", "current", "unchanged", "reused", "trusted", "applied", "changed", "copied", "stored":
		code = "38;5;35"
	case "running", "active", "working", "create", updating, "observe", "preview", "planned", "add":
		code = "38;5;69"
	case "warn", "warning", "pending", "queued", "waiting", "deferred", "unknown", "unproved", "unsupported", "retained", "data-loss", "unchecked", "off", "paused", "skipped", "not-applied", "stale", "orphaned", "not-applicable", "initializing", "deleting", "replace", "remove":
		code = "38;5;214"
	case "fail", "failed", "error", "blocked", "unavailable", "missing", "mismatch", "canceled", "invalid", "not-implemented", "unreadable":
		code = "38;5;160"
	}
	return code
}

func displayCellWidth(value string) int { return ansi.StringWidth(value) }

func fitDisplayRow(value string, width int) string {
	return ansi.Truncate(value, max(1, width), "...")
}

func presentationASCII(value string) string {
	return strings.NewReplacer("·", "/", "→", "->", "←", "<-", "—", "-", "–", "-", "✓", "+", "○", "o", "…", "...").Replace(value)
}

func InternalErrorDiagnostic(reference string) diagnostics.Diagnostic {
	return diagnostics.Diagnostic{Severity: "error", Code: "runtime.internal",
		Message:     "an internal failure stopped this command; reference " + reference,
		Remediation: "repeat the command; report a repeated failure with this reference"}
}
