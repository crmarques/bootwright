package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/fail"
)

// cleaner takes every control character out of a text, so that no product and no file can change the terminal
// (OUTPUT-26). It remembers the first fault, and then writes nothing more.
type cleaner struct {
	to     io.Writer
	failed error
}

func (c *cleaner) Write(p []byte) (int, error) {
	c.raw([]byte(clean(string(p))))
	return len(p), nil
}

// raw writes bytes as they are.
func (c *cleaner) raw(p []byte) {
	if c.failed == nil {
		_, c.failed = c.to.Write(p)
	}
}

var escape = regexp.MustCompile("\x1b(\\[[0-?]*[ -/]*[@-~]|\\][^\x07\x1b]*(\x07|\x1b\\\\)?|[ -/]*[0-~])")

func clean(text string) string {
	text = escape.ReplaceAllString(strings.ToValidUTF8(text, string(utf8.RuneError)), "")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\r':
			return '\n'
		case unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, strings.ReplaceAll(text, "\r\n", "\n"))
}

// line makes one line of a text, for a table or the progress.
func line(text string) string { return strings.Join(strings.Fields(clean(text)), " ") }

// show gives the result of a command: a value for `-o json`, and a function that writes the text.
func (s *session) show(result any, text func(w io.Writer)) {
	s.result = result
	if !s.json {
		text(s.out)
	}
}

const (
	nothingLeft = "Nothing is left to do."
	allDone     = "Nothing is left to build, say the records. `bootwright capture --check` looks at the platform."
)

// done ends a command that changed something. It says what was done and what comes next (OUTPUT-10).
func (s *session) done(result map[string]any, said, next string) {
	result["next"] = next
	s.show(result, func(w io.Writer) { fmt.Fprintf(w, "%s\n\nNext: %s\n", said, next) })
}

// rows is a table. As text, its columns are the titles. With `-o json` each row is an object with the columns as names.
type rows struct {
	columns string // with spaces between them
	list    [][]any
}

func (r *rows) add(cells ...any) { r.list = append(r.list, cells) }

func (r rows) MarshalJSON() ([]byte, error) {
	objects := make([]map[string]any, len(r.list))
	for i, row := range r.list {
		objects[i] = map[string]any{}
		for k, name := range strings.Fields(r.columns) {
			objects[i][name] = row[k]
		}
	}
	return json.Marshal(objects)
}

// write shows a table that has rows, below a line of text.
func (r rows) write(w io.Writer, above string) {
	if len(r.list) == 0 {
		return
	}
	if above != "" {
		fmt.Fprintf(w, "\n%s\n", above)
	}
	lines, widths := [][]string{strings.Fields(strings.ToUpper(r.columns))}, map[int]int{}
	for _, row := range r.list {
		var cells []string
		for _, value := range row {
			cells = append(cells, cell(value))
		}
		lines = append(lines, cells)
	}
	for _, cells := range lines {
		for i, text := range cells {
			widths[i] = max(widths[i], utf8.RuneCountInString(text))
		}
	}
	for _, cells := range lines {
		text := ""
		for i, one := range cells {
			text += fmt.Sprintf("%-*s   ", widths[i], one)
		}
		fmt.Fprintln(w, strings.TrimRight(text, " "))
	}
}

func cell(value any) string {
	text := ""
	switch v := value.(type) {
	case nil:
	case time.Time:
		text = date(v)
	case []string:
		text = strings.Join(v, ", ")
	default:
		text = line(fmt.Sprint(v))
	}
	if text == "" {
		return "-"
	}
	return text
}

func date(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}

// writeProblems shows each error with code, object, cause and next command (OUTPUT-46). A next command that several
// errors share comes once, after the last of them.
func writeProblems(w io.Writer, word string, list fail.List) {
	for i, e := range list {
		where := line(e.Object + " " + e.Path)
		if where != "" {
			where += ": "
		}
		fmt.Fprintf(w, "%s %s: %s%s\n", word, e.Code, where, indent(e.Message, "  "))
		if e.File != "" {
			fmt.Fprintf(w, "  file: %s:%d\n", line(e.File), max(e.Line, 1))
		}
		for _, detail := range e.Detail {
			fmt.Fprintf(w, "  %s\n", indent(detail, "  "))
		}
		if e.Next != "" && (i == len(list)-1 || list[i+1].Next != e.Next) {
			fmt.Fprintf(w, "  next: %s\n", indent(e.Next, "  "))
		}
	}
}

// indent moves every line after the first one to the right. It cleans first, because that can make new lines.
func indent(text, by string) string {
	return strings.ReplaceAll(strings.TrimRight(clean(text), "\n"), "\n", "\n"+by)
}

// tell shows the notes before a question, because the answer can depend on them. JSON has them at the end too.
func (s *session) tell() {
	s.withNext(s.notes)
	writeProblems(s.err, "note", s.notes)
	if !s.json {
		s.notes = nil
	}
}

// writeJSON writes the one document of `-o json` (OUTPUT-2).
func (s *session) writeJSON(code int, problems fail.List) {
	type diagnostic struct {
		Severity string `json:"severity"`
		*fail.Error
	}
	diagnostics := []diagnostic{}
	for _, e := range problems {
		diagnostics = append(diagnostics, diagnostic{"error", e})
	}
	for _, e := range s.notes {
		diagnostics = append(diagnostics, diagnostic{"note", e})
	}
	command := ""
	if s.command != nil {
		command = s.name
	}
	text, err := json.MarshalIndent(map[string]any{"command": command, "exitCode": code, "result": s.result, "diagnostics": diagnostics}, "", "  ")
	if err != nil {
		panic(err) // a result that is no JSON is a defect
	}
	fmt.Fprintf(s.out, "%s\n", text)
}
