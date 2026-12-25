// Package fail holds the one form in which Bootwright reports what is wrong.
package fail

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Error is one finding for the operator. Every field but Code and Message is optional.
type Error struct {
	Code    string   `json:"code"`             // for example `input.invalid`
	Message string   `json:"message"`          // one sentence that names the cause
	Object  string   `json:"object,omitempty"` // `Kind/name` or the name of a unit
	Path    string   `json:"path,omitempty"`   // the field, for example `spec.nodes[0].role`
	File    string   `json:"file,omitempty"`   // relative to the input repository
	Line    int      `json:"line,omitempty"`
	Detail  []string `json:"detail,omitempty"` // more lines, for example each field that differs
	Next    string   `json:"next,omitempty"`   // the command or action that helps
}

func New(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func (e *Error) Error() string {
	var b strings.Builder
	if e.File != "" {
		b.WriteString(e.File)
		if e.Line > 0 {
			fmt.Fprintf(&b, ":%d", e.Line)
		}
		b.WriteString(": ")
	}
	if where := strings.TrimSpace(e.Object + " " + e.Path); where != "" {
		b.WriteString(where + ": ")
	}
	fmt.Fprintf(&b, "%s (%s)", e.Message, e.Code)
	return b.String()
}

// List is several findings. An empty list is no error: use Err.
type List []*Error

func (l List) Error() string {
	lines := make([]string, len(l))
	for i, e := range l {
		lines[i] = e.Error()
	}
	return strings.Join(lines, "\n")
}

// Err gives nil for an empty list, else the list in the order of files, lines and objects.
func (l List) Err() error {
	if len(l) == 0 {
		return nil
	}
	slices.SortStableFunc(l, func(a, b *Error) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Object, b.Object),
			cmp.Compare(a.Path, b.Path), cmp.Compare(a.Code, b.Code))
	})
	return l
}

// All gives every finding inside err. An error without a code becomes one with the code `internal`.
func All(err error) List {
	var list List
	var one *Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &list):
		return list
	case errors.As(err, &one):
		return List{one}
	}
	return List{New("internal", "%s", err)}
}

// Code gives the code of the first finding, or an empty text.
func Code(err error) string {
	if all := All(err); len(all) > 0 {
		return all[0].Code
	}
	return ""
}
