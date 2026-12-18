package runner

import (
	"fmt"
	"os"
	"sync"
)

// MaxOutputBytes bounds the retained output of one effect attempt (OUTPUT-34).
const MaxOutputBytes = 4 << 20

// Output is the bounded retained output of one effect attempt. It creates its
// file at the first write, so an effect that runs no play keeps none. Every
// write lands in the file at once, so a running attempt can be followed. A
// fault or the bound latches it closed and never fails the play (STATE-33).
type Output struct {
	mu      sync.Mutex
	open    func() (*os.File, error)
	file    *os.File
	limit   int64
	written int64
	cut     bool
	closed  bool
}

func NewOutput(open func() (*os.File, error), limit int64) *Output {
	return &Output{open: open, limit: limit}
}

func (o *Output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cut || o.closed || len(p) == 0 {
		return len(p), nil
	}
	if o.file == nil {
		file, err := o.open()
		if err != nil {
			o.cut = true
			return len(p), nil
		}
		o.file = file
	}
	kept := p
	if room := o.limit - o.written; int64(len(p)) > room {
		kept, o.cut = p[:max(room, 0)], true
	}
	n, err := o.file.Write(kept)
	o.written += int64(n)
	if err != nil {
		o.cut = true
		return len(p), nil
	}
	if o.cut {
		_, _ = fmt.Fprintf(o.file, "\n# output truncated: the limit of %d bytes was reached\n", o.limit)
	}
	return len(p), nil
}

// Note appends a whole line and reports whether the file kept all of it.
func (o *Output) Note(line string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cut || o.closed || line == "" || o.written+int64(len(line)) > o.limit {
		return false
	}
	if o.file == nil {
		file, err := o.open()
		if err != nil {
			o.cut = true
			return false
		}
		o.file = file
	}
	n, err := o.file.WriteString(line)
	o.written += int64(n)
	if err != nil {
		o.cut = true
		return false
	}
	return true
}

// Truncated reports whether the bound or a fault cut the output short.
func (o *Output) Truncated() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.cut
}

// Finish ends the output and reports whether a file was kept.
func (o *Output) Finish() (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	if o.file == nil {
		return false, nil
	}
	err := o.file.Close()
	o.file = nil
	return true, err
}
