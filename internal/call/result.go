package call

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/fail"
)

var codeForm = regexp.MustCompile(`^[a-z][a-z0-9-]*\.[a-z][a-z0-9-]*$`)

// answers of `read`, with the code of a reason that has none.
var answers = map[string]string{"absent": "", "present": "", "partial": "build.failed", "foreign": "safety.foreign", "unknown": "safety.unknown"}

// result checks result.json against apis/core/interfaces/call.yaml and against the operation (CALLS-15).
func (r *running) result(data []byte) (*Result, error) {
	var given struct {
		OK       *bool          `json:"ok"`
		Answer   string         `json:"answer"`
		Outputs  map[string]any `json:"outputs"`
		Findings []struct {
			Object  string `json:"object"`
			Path    string `json:"path"`
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"findings"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Detail  string `json:"detail"`
		} `json:"error"`
	}
	operation := r.call.Operation
	if err := decode(data, &given); err != nil {
		return nil, r.defect("its result does not fit: " + err.Error())
	}
	code, known := answers[given.Answer]
	switch {
	case given.OK == nil:
		return nil, r.defect("its result does not say `ok`")
	case *given.OK != (given.Error == nil):
		return nil, r.defect("its result has an error only when it is not `ok`")
	case known != (operation.Name == "read"):
		return nil, r.defect(fmt.Sprintf("its result has the answer `%s`", given.Answer))
	case given.Findings != nil && operation.Name != "validate":
		return nil, r.defect("its result has findings, but it is no `validate`")
	}
	result := &Result{Answer: given.Answer}
	if given.Error != nil {
		if !codeForm.MatchString(given.Error.Code) || strings.TrimSpace(given.Error.Message) == "" {
			return nil, r.defect("its error has no code or no message")
		}
		result.Reason = r.reason(given.Error.Code, given.Error.Message, given.Error.Detail)
		if operation.Name != "read" {
			return nil, result.Reason
		}
	} else if code != "" {
		result.Reason = fail.New(code, "`read` gave no reason.")
	}
	if result.Reason != nil {
		result.Reason.Object = r.call.Unit
	}
	for _, f := range given.Findings {
		if f.Object == "" || f.Message == "" || f.Code != "" && !codeForm.MatchString(f.Code) {
			return nil, r.defect("a finding has no object, no message or no right code")
		}
		if f.Code == "" {
			f.Code = "input.invalid"
		}
		finding := fail.New(f.Code, "%s", cut(r.line(f.Message), messageSize))
		finding.Object, finding.Path = f.Object, f.Path
		result.Findings = append(result.Findings, finding)
	}
	var err error
	if result.Outputs, err = r.outputs(given.Outputs); err != nil {
		return nil, err
	}
	for name, value := range r.kept {
		if _, again := result.Outputs[name]; !again {
			result.Outputs[name] = value
		}
	}
	if operation.Name != "read" || given.Answer == "present" {
		for _, output := range operation.Outputs {
			if _, ok := result.Outputs[output.Name]; !ok && !output.Optional {
				return nil, r.defect(fmt.Sprintf("its output `%s` is missing", output.Name))
			}
		}
	}
	return result, nil
}

// What the operator sees of the texts of a module. The log has all of them.
const (
	stepSize    = 200  // characters of a step
	messageSize = 1000 // characters of any other text, and of one line of evidence
	evidenceMax = 20   // lines
)

// line gives a text of the module as one line without secret values. The order counts: a value that is joined or cut
// first is not found any more.
func (r *running) line(text string) string {
	return strings.Join(strings.Fields(r.hide.Text(text)), " ")
}

func cut(text string, most int) string {
	if utf8.RuneCountInString(text) <= most {
		return text
	}
	return string([]rune(text)[:most]) + " [...]"
}

// evidence gives the last lines, because there a program says why it ended.
func evidence(lines []string) []string {
	var shown []string
	if left := len(lines) - evidenceMax; left > 0 {
		shown, lines = []string{fmt.Sprintf("(%d more lines are in the log)", left)}, lines[left:]
	}
	for _, line := range lines {
		shown = append(shown, cut(line, messageSize))
	}
	return shown
}

// reason is an error of the module as the operator sees it. What is left out goes to the log.
func (r *running) reason(code, message, detail string) *fail.Error {
	message = r.line(message)
	var lines []string
	for line := range strings.Lines(r.hide.Text(detail)) {
		if line = strings.TrimRight(line, " \t\r\n"); line != "" {
			lines = append(lines, line)
		}
	}
	found := fail.New(code, "%s", cut(message, messageSize))
	found.Detail = evidence(lines)
	if found.Message != message {
		r.log.note("message: %s", message)
	}
	if !slices.Equal(found.Detail, lines) {
		for _, line := range lines {
			r.log.note("detail: %s", line)
		}
	}
	return found
}

// hideLogin takes the password out of the URL of a proxy.
func (r *running) hideLogin(address string) {
	if parsed, err := url.Parse(address); err == nil && parsed.User != nil {
		if password, ok := parsed.User.Password(); ok {
			r.hide.Add(Private{Value: []byte(password), Hide: Always})
			// It can be written there in another form than the library writes it.
			_, raw, _ := strings.Cut(address, "//")
			raw, _, _ = strings.Cut(raw[:strings.LastIndex(raw, "@")+1], "@")
			_, raw, _ = strings.Cut(raw, ":")
			r.hide.Add(Private{Value: []byte(raw), Hide: Always})
		}
	}
}

// decode reads exactly one JSON object into a struct. It refuses a member that the struct lacks and one that comes twice.
func decode(data []byte, into any) error {
	if err := noDouble(json.NewDecoder(bytes.NewReader(data))); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("something follows the object")
	}
	return nil
}

// plain gives a value as the core uses it: a whole number is an int64, any other one a float64.
func plain(value any) any {
	switch v := value.(type) {
	case json.Number:
		if whole, err := v.Int64(); err == nil {
			return whole
		}
		number, _ := v.Float64()
		return number
	case map[string]any:
		copied := map[string]any{}
		for name, inner := range v {
			copied[name] = plain(inner)
		}
		return copied
	case []any:
		copied := []any{}
		for _, inner := range v {
			copied = append(copied, plain(inner))
		}
		return copied
	}
	return value
}

func noDouble(decoder *json.Decoder) error {
	var open [][]string // the names of each object that is open; nil for a list
	name := false       // the next text is a name
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if text, ok := token.(string); ok && name {
			names := &open[len(open)-1]
			if slices.Contains(*names, text) {
				return fmt.Errorf("`%s` is there twice", text)
			}
			*names, name = append(*names, text), false
			continue
		}
		switch token {
		case json.Delim('{'):
			open = append(open, []string{})
		case json.Delim('['):
			open = append(open, nil)
		case json.Delim('}'), json.Delim(']'):
			open = open[:len(open)-1]
		}
		name = len(open) > 0 && open[len(open)-1] != nil
	}
}
