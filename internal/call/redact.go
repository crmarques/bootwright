package call

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode/utf16"
)

const (
	minimum      = 8  // characters that a value needs, unless it is a password or a token (SECRETS-12)
	minimumField = 16 // characters of a word inside a value: a shorter one is often an ordinary word
	wholeLimit   = 4 << 10
	marker       = "***"
)

// Parts of a value with several fields, such as a kubeconfig, that everybody knows: a host name with or without
// `https://` and port, an address, a key of YAML. The log needs them.
var ordinary = regexp.MustCompile(`^((https?://)?(([a-z0-9-]+\.)+[a-z]{2,12}|\d+\.\d+\.\d+\.\d+)(:\d+|/\d+)?/?|[A-Za-z][A-Za-z_./-]*:)$`)

// Redactor replaces secret values in everything that a call prints (SECRETS-12). It takes new values while it works,
// because a call also makes some. Several goroutines may use it.
type Redactor struct {
	mu     sync.RWMutex
	known  map[string]bool
	short  []string             // patterns below 4 bytes
	start  map[[4]byte][]string // the others, by their first bytes
	begins map[string]bool      // the first 1 to 3 bytes of each pattern that is longer
}

// Add takes a value. One that is Shown changes nothing.
func (r *Redactor) Add(value Private) {
	if value.Hide == Shown {
		return
	}
	floor := minimum
	if value.Hide == Always {
		floor = 1
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	whole := bytes.TrimSpace(value.Value)
	if len(whole) < floor {
		return
	}
	lines := bytes.Split(whole, []byte("\n"))
	// The lines of a long text are enough. It is never waited for its end, so the log stays alive.
	if len(lines) == 1 || len(whole) <= wholeLimit {
		r.forms(whole)
		r.add(url.QueryEscape(string(whole)))
		r.add(url.PathEscape(string(whole)))
	}
	for _, text := range [][]byte{whole, value.Value} {
		r.add(base64.StdEncoding.EncodeToString(text))
		r.add(base64.URLEncoding.EncodeToString(text))
	}
	// The same behind 0 to 2 other bytes, as in the header of a login. A character of base64 has 6 bits: those that
	// also hold bits of a neighbor are left out.
	for before := range 3 {
		text := append(make([]byte, before), whole...)
		for _, encoding := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
			if core := encoding.EncodeToString(text)[(before*8+5)/6 : len(text)*8/6]; len(core) >= minimum {
				r.add(core)
			}
		}
	}
	for _, line := range lines {
		if line = bytes.TrimSpace(line); len(line) >= minimum {
			r.forms(line)
		}
	}
	for _, field := range bytes.FieldsFunc(whole, func(c rune) bool { return c <= ' ' || strings.ContainsRune("\"'`,{}[]=", c) }) {
		if len(field) >= minimumField && !ordinary.Match(field) {
			r.forms(field)
		}
	}
}

// forms adds a value and how a JSON text writes it: with only what must be escaped, as Go does, and in pure ASCII.
func (r *Redactor) forms(value []byte) {
	r.add(string(value))
	for _, also := range []func(rune) bool{
		func(rune) bool { return false },
		func(c rune) bool { return strings.ContainsRune("<>&\u2028\u2029", c) },
		func(c rune) bool { return c > 0x7f },
	} {
		var b strings.Builder
		for _, c := range string(value) {
			switch {
			case c == '"' || c == '\\':
				b.WriteByte('\\')
				b.WriteRune(c)
			case c == '\n':
				b.WriteString(`\n`)
			case c == '\r':
				b.WriteString(`\r`)
			case c == '\t':
				b.WriteString(`\t`)
			case c > 0xffff && also(c):
				high, low := utf16.EncodeRune(c)
				fmt.Fprintf(&b, `\u%04x\u%04x`, high, low)
			case c < 0x20 || also(c):
				fmt.Fprintf(&b, `\u%04x`, c)
			default:
				b.WriteRune(c)
			}
		}
		r.add(b.String())
	}
}

func (r *Redactor) add(pattern string) {
	if pattern == "" || r.known[pattern] {
		return
	}
	if r.known == nil {
		r.known, r.start, r.begins = map[string]bool{}, map[[4]byte][]string{}, map[string]bool{}
	}
	r.known[pattern] = true
	for n := 1; n < 4 && n < len(pattern); n++ {
		r.begins[pattern[:n]] = true
	}
	if len(pattern) < 4 {
		r.short = append(r.short, pattern)
		return
	}
	key := [4]byte([]byte(pattern[:4]))
	r.start[key] = append(r.start[key], pattern)
}

// match gives the length of the longest value at the start of text, and whether a longer one could follow with the
// next bytes.
func (r *Redactor) match(text []byte) (length int, open bool) {
	for _, pattern := range r.short {
		if len(pattern) > length && len(pattern) <= len(text) && string(text[:len(pattern)]) == pattern {
			length = len(pattern)
		}
	}
	if len(text) < 4 {
		return length, r.begins[string(text)]
	}
	for _, pattern := range r.start[[4]byte(text)] {
		switch {
		case len(pattern) > len(text):
			open = open || pattern[:len(text)] == string(text)
		case len(pattern) > length && string(text[:len(pattern)]) == pattern:
			length = len(pattern)
		}
	}
	return length, open
}

// replace writes text without its values to out, and gives the rest that must wait for more text. The last call has no
// rest.
func (r *Redactor) replace(out *bytes.Buffer, text []byte, last bool) (rest []byte) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	done := 0 // before it, everything is written
	for i := 0; i < len(text); {
		length, open := r.match(text[i:])
		if open && !last {
			out.Write(text[done:i])
			return text[i:]
		}
		if length == 0 {
			i++
			continue
		}
		// Two values can overlap: go on to the end of the last one.
		end := i + length
		for at := i + 1; at < end; at++ {
			length, open := r.match(text[at:])
			if open && !last {
				out.Write(text[done:i])
				return text[i:]
			}
			end = max(end, at+length)
		}
		out.Write(text[done:i])
		out.WriteString(marker)
		i, done = end, end
	}
	out.Write(text[done:])
	return nil
}

// Text gives a whole text without the values.
func (r *Redactor) Text(text string) string {
	var out bytes.Buffer
	r.replace(&out, []byte(text), true)
	return out.String()
}

// Writer gives a writer for a stream that arrives in pieces. It holds back only what can be the beginning of a value.
// Close writes the rest. A fault of out is ignored: a lost log changes no outcome.
func (r *Redactor) Writer(out io.Writer) io.WriteCloser { return &stream{redactor: r, out: out} }

type stream struct {
	redactor *Redactor
	out      io.Writer
	rest     []byte
}

func (s *stream) Write(p []byte) (int, error) {
	s.take(p, false)
	return len(p), nil
}

func (s *stream) Close() error {
	s.take(nil, true)
	return nil
}

func (s *stream) take(p []byte, last bool) {
	var out bytes.Buffer
	text := append(s.rest, p...)
	s.rest = bytes.Clone(s.redactor.replace(&out, text, last))
	if out.Len() > 0 {
		_, _ = s.out.Write(out.Bytes())
	}
}
