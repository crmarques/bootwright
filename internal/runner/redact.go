package runner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"sync"
	"unicode/utf16"

	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
)

const (
	minRedactedValue = 8
	minRedactedField = 16
	redactedMarker   = "[redacted]"
)

// lent holds every value Lend gave a playbook until its release, so retained
// output can replace each one (SECRETS-1). Concurrent plays share it: a value
// another play holds is redacted as well.
var lent = struct {
	sync.Mutex
	next   int
	values map[int][][]byte
}{values: map[int][][]byte{}}

func register(values map[string][]byte, floor int) func() {
	var parts [][]byte
	for _, value := range values {
		parts = append(parts, redactedParts(value, floor)...)
	}
	lent.Lock()
	defer lent.Unlock()
	lent.next++
	id := lent.next
	lent.values[id] = parts
	return func() {
		lent.Lock()
		defer lent.Unlock()
		for _, part := range lent.values[id] {
			clear(part)
		}
		delete(lent.values, id)
	}
}

// redactedParts is the value itself and each longer field of it, so a play
// that prints one line of a lent file is redacted too, each also as a JSON
// result prints it.
func redactedParts(value []byte, floor int) [][]byte {
	var parts [][]byte
	if trimmed := bytes.TrimSpace(value); len(trimmed) >= max(floor, 1) {
		parts = append(parts, jsonForms(trimmed)...)
	}
	for _, field := range bytes.FieldsFunc(value, func(r rune) bool {
		return r <= ' ' || bytes.ContainsRune([]byte("\"'`,{}[]="), r)
	}) {
		if len(field) >= minRedactedField {
			parts = append(parts, jsonForms(field)...)
		}
	}
	return parts
}

// jsonForms is a value and its JSON string bodies, with and without the
// escapes of every non-ASCII character.
func jsonForms(value []byte) [][]byte {
	forms := [][]byte{bytes.Clone(value)}
	for _, ascii := range []bool{false, true} {
		var b bytes.Buffer
		for _, r := range string(value) {
			switch {
			case r == '"' || r == '\\':
				b.WriteByte('\\')
				b.WriteRune(r)
			case r == '\n':
				b.WriteString(`\n`)
			case r == '\r':
				b.WriteString(`\r`)
			case r == '\t':
				b.WriteString(`\t`)
			case r < 0x20 || ascii && r > 0x7f && r <= 0xffff:
				fmt.Fprintf(&b, `\u%04x`, r)
			case ascii && r > 0xffff:
				high, low := utf16.EncodeRune(r)
				fmt.Fprintf(&b, `\u%04x\u%04x`, high, low)
			default:
				b.WriteRune(r)
			}
		}
		if !slices.ContainsFunc(forms, func(f []byte) bool { return bytes.Equal(f, b.Bytes()) }) {
			forms = append(forms, b.Bytes())
		}
	}
	return forms
}

func lentSnapshot() [][]byte {
	lent.Lock()
	defer lent.Unlock()
	var parts [][]byte
	for _, values := range lent.values {
		for _, part := range values {
			parts = append(parts, bytes.Clone(part))
		}
	}
	slices.SortFunc(parts, func(a, b []byte) int { return len(b) - len(a) })
	return parts
}

// redactString replaces every lent value in a short text from a play.
func redactString(text string) string {
	var out bytes.Buffer
	r := newRedactor(&out, lentSnapshot())
	_, _ = io.WriteString(r, text)
	r.Close()
	return out.String()
}

func redactStop(s *protocol.Stop) *protocol.Stop {
	if s == nil || s.Message == "" {
		return s
	}
	kept := *s
	kept.Message = redactString(s.Message)
	return &kept
}

func redactNative(n *protocol.NativeError) *protocol.NativeError {
	if n == nil {
		return nil
	}
	return protocol.NewNativeError(redactString(n.Coordinate.Render()), redactString(n.Cause.Render()))
}

// redactor replaces lent values in a stream. It holds back the longest suffix
// that could still begin a value, so a value split across writes is caught.
// It never fails its writer: a lost retained output changes no outcome.
type redactor struct {
	out     io.Writer
	parts   [][]byte
	marker  []byte
	hold    int
	pending []byte
}

func newRedactor(out io.Writer, parts [][]byte) *redactor {
	r := &redactor{out: out, parts: parts, marker: []byte(redactedMarker)}
	for _, part := range parts {
		r.hold = max(r.hold, len(part)-1)
		if bytes.Contains(r.marker, part) {
			r.marker = []byte("***")
		}
	}
	return r
}

func (r *redactor) Write(p []byte) (int, error) {
	r.pending = append(r.pending, p...)
	r.emit(false)
	return len(p), nil
}

// Close publishes what the redactor held and clears its copies of the values.
func (r *redactor) Close() error {
	r.emit(true)
	for _, part := range r.parts {
		clear(part)
	}
	r.parts = nil
	return nil
}

func (r *redactor) emit(final bool) {
	for {
		start, end := -1, 0
		for _, part := range r.parts {
			if i := bytes.Index(r.pending, part); i >= 0 && (start < 0 || i < start || i == start && i+len(part) > end) {
				start, end = i, i+len(part)
			}
		}
		if start < 0 {
			break
		}
		for grown := true; grown; {
			grown = false
			for _, part := range r.parts {
				for at := start + 1; at < end; at++ {
					i := bytes.Index(r.pending[at:], part)
					if i < 0 || at+i >= end {
						break
					}
					at += i
					if at+len(part) > end {
						end, grown = at+len(part), true
					}
				}
			}
		}
		r.write(r.pending[:start])
		r.write(r.marker)
		clear(r.pending[start:end])
		r.pending = r.pending[end:]
	}
	keep := r.hold
	if final {
		keep = 0
	}
	if len(r.pending) > keep {
		cut := len(r.pending) - keep
		r.write(r.pending[:cut])
		clear(r.pending[:cut])
		r.pending = append(r.pending[:0], r.pending[cut:]...)
	}
}

func (r *redactor) write(p []byte) {
	if len(p) > 0 {
		_, _ = r.out.Write(p)
	}
}

type outputKey struct{}

// WithOutput gives each play started under ctx a writer for its output, after
// the censored callback and the redaction of lent values. The writer must be
// safe for concurrent use; its faults never reach the play.
func WithOutput(ctx context.Context, w io.Writer) context.Context {
	return context.WithValue(ctx, outputKey{}, w)
}

// OutputWriter returns the retained output that WithOutput gave ctx, or nil.
func OutputWriter(ctx context.Context) io.Writer { return outputOf(ctx) }

func outputOf(ctx context.Context) io.Writer {
	w, _ := ctx.Value(outputKey{}).(io.Writer)
	return w
}
