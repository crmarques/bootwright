package ansiblerunner

import (
	"bytes"
	"io"
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/secrets"
)

const (
	minRedactedPart = 8
	redactionChunk  = 32 << 10
)

type redactedPart struct {
	secret string
	kind   secrets.Part
	value  []byte
	prefix []int32
	input  int
	output int
}

// advance tracks the longest possible match that ends at the latest byte.
// The prefix table also finds a suffix that starts inside a completed match.
func (p *redactedPart) advance(match int, chunk []byte, found func(int)) int {
	for offset := 0; offset < len(chunk); offset++ {
		if match == 0 {
			first := bytes.IndexByte(chunk[offset:], p.value[0])
			if first < 0 {
				break
			}
			offset += first
		}
		for match > 0 && chunk[offset] != p.value[match] {
			match = int(p.prefix[match-1])
		}
		if chunk[offset] == p.value[match] {
			match++
			if match == len(p.value) {
				if found != nil {
					found(offset + 1 - match)
				}
				match = int(p.prefix[match-1])
			}
		}
	}
	return match
}

func prefixLengths(value []byte) []int32 {
	prefix := make([]int32, len(value))
	match := 0
	for offset := 1; offset < len(value); offset++ {
		for match > 0 && value[offset] != value[match] {
			match = int(prefix[match-1])
		}
		if value[offset] == value[match] {
			match++
		}
		prefix[offset] = int32(match)
	}
	return prefix
}

// redactor keeps enough uncommitted output to match a lent value across writes.
// One subprocess output stream owns it until Wait returns.
type redactor struct {
	out     io.Writer
	parts   []redactedPart
	pending []byte
	// Each start holds the one-based index of its longest complete match.
	starts   []int32
	head     int
	covered  int
	reported string
	cut      bool
	failed   error
}

func newRedactor(out io.Writer, lent map[string]secrets.Material) *redactor {
	if out == nil {
		return nil
	}
	r := &redactor{out: out}
	lookahead := 0
	for _, name := range slices.Sorted(maps.Keys(lent)) {
		for _, kind := range []secrets.Part{secrets.ValuePart, secrets.PasswordPart, secrets.PrivateKeyPart} {
			value, _ := lent[name].Part(kind)
			if len(value) < minRedactedPart {
				clear(value)
				continue
			}
			r.parts = append(r.parts, redactedPart{secret: name, kind: kind, value: value, prefix: prefixLengths(value)})
			lookahead = max(lookahead, len(value)-1)
		}
	}
	if len(r.parts) == 0 {
		return nil
	}
	r.pending = make([]byte, 0, lookahead+redactionChunk)
	r.starts = make([]int32, 0, cap(r.pending))
	return r
}

func (r *redactor) Write(value []byte) (int, error) {
	if r.failed != nil {
		return 0, r.failed
	}
	written := 0
	for len(value) != 0 {
		size := min(len(value), redactionChunk)
		chunk := value[:size]
		if len(r.pending)+size > cap(r.pending) {
			r.compact()
		}
		base := len(r.pending)
		r.pending = append(r.pending, chunk...)
		r.starts = r.starts[:len(r.pending)]
		keep := 0
		for i := range r.parts {
			part := &r.parts[i]
			part.input = part.advance(part.input, chunk, func(start int) {
				index := base + start
				previous := r.starts[index]
				if previous == 0 || len(part.value) > len(r.parts[previous-1].value) {
					r.starts[index] = int32(i + 1)
				}
			})
			keep = max(keep, part.input)
		}
		written += size
		if err := r.flush(keep); err != nil {
			r.failed = err
			return written, err
		}
		value = value[size:]
	}
	return written, nil
}

func (r *redactor) Close() error {
	if r.failed == nil {
		r.failed = r.flush(0)
	}
	clear(r.pending)
	r.pending = nil
	r.starts = nil
	for _, part := range r.parts {
		clear(part.value)
		clear(part.prefix)
	}
	r.parts = nil
	return r.failed
}

// flush publishes the decided prefix. A match can cover bytes in the held tail.
// Each overlapping match extends the interval already masked.
func (r *redactor) flush(keep int) error {
	limit := len(r.pending) - keep
	covered := r.covered
	for start := r.head; start < limit; start++ {
		selected := r.starts[start]
		if selected == 0 {
			continue
		}
		part := r.parts[selected-1]
		if start >= covered {
			if err := r.writePlain(r.pending[covered:start]); err != nil {
				return err
			}
			if err := r.writeMarker(part); err != nil {
				return err
			}
			if r.reported == "" {
				r.reported = r.safeText("the adapter printed lent material from Secret/"+part.secret+" and the runner redacted it",
					"the runner redacted lent material from adapter output")
			}
		}
		covered = max(covered, start+len(part.value))
	}
	if covered < limit {
		if err := r.writePlain(r.pending[covered:limit]); err != nil {
			return err
		}
	}
	r.covered = max(covered, limit)
	clear(r.pending[r.head:limit])
	clear(r.starts[r.head:limit])
	r.head = limit
	if r.head == len(r.pending) {
		r.pending = r.pending[:0]
		r.starts = r.starts[:0]
		r.head, r.covered = 0, 0
	}
	return nil
}

// compact only moves the held suffix when the next chunk needs the space.
func (r *redactor) compact() {
	remaining := copy(r.pending, r.pending[r.head:])
	clear(r.pending[remaining:])
	r.pending = r.pending[:remaining]
	copy(r.starts, r.starts[r.head:])
	clear(r.starts[remaining:])
	r.starts = r.starts[:remaining]
	r.covered -= r.head
	r.head = 0
}

func (r *redactor) safeText(named, anonymous string) string {
	for _, candidate := range []string{named, anonymous} {
		if !slices.ContainsFunc(r.parts, func(part redactedPart) bool {
			return bytes.Contains([]byte(candidate), part.value)
		}) {
			return candidate
		}
	}
	// This is shorter than any part the filter admits.
	return "***"
}

func (r *redactor) writePlain(value []byte) error {
	if r.cut || len(value) == 0 {
		return nil
	}
	if err := r.write(value); err != nil {
		return err
	}
	for i := range r.parts {
		part := &r.parts[i]
		part.output = part.advance(part.output, value, nil)
	}
	return nil
}

// A marker must neither complete a lent value with preceding output nor
// leave a possible prefix that later output could complete.
func (r *redactor) markerFits(marker []byte) bool {
	for i := range r.parts {
		part := &r.parts[i]
		found := false
		if part.advance(part.output, marker, func(int) { found = true }) != 0 || found {
			return false
		}
	}
	return true
}

func (r *redactor) writeMarker(part redactedPart) error {
	if r.cut {
		return nil
	}
	for _, text := range []string{"[redacted:" + part.secret + "/" + string(part.kind) + "]", "[redacted]", "***"} {
		if marker := []byte(text); r.markerFits(marker) {
			for i := range r.parts {
				r.parts[i].output = 0
			}
			return r.write(marker)
		}
	}
	// Preserve the preceding safe output if none of the markers can follow it.
	r.cut = true
	return nil
}

func (r *redactor) write(value []byte) error {
	size, err := r.out.Write(value)
	if err == nil && size != len(value) {
		return io.ErrShortWrite
	}
	return err
}
