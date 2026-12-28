package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/crmarques/bootwright/internal/fail"
)

// display shows the work on units (OUTPUT-32). On a terminal the running ones are lines that change in place, below
// what has ended. Elsewhere each change is a line of its own. A nil one shows nothing.
type display struct {
	mu       sync.Mutex
	ctx      context.Context
	to       io.Writer
	terminal *os.File // nil elsewhere
	drawn    int      // lines on the terminal that change
	timer    *time.Timer
	closed   bool

	total, done, failed int
	running             []*work
	fetched             []*work // downloads, which are no units
}

type work struct {
	unit, step string
	since      time.Time
}

// display starts one for a number of units. The caller must close it, also after a failure.
func (s *session) display(total int) *display {
	d := &display{ctx: s.ctx, to: s.err, total: total}
	every := time.Minute
	if f, ok := s.Err.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		d.terminal, d.to, every = f, f, time.Second
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	context.AfterFunc(s.ctx, func() {
		d.locked(func() { d.stays("Interrupted. The running work ends now. This can take 30 seconds.") })
	})
	d.timer = time.AfterFunc(every, func() { d.locked(func() { d.tick(); d.timer.Reset(every) }) })
	return d
}

// locked does something, unless the display is closed.
func (d *display) locked(do func()) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.closed {
		do()
	}
}

func (d *display) started(unit string) {
	d.locked(func() {
		d.running = append(d.running, &work{unit: unit, since: time.Now()})
		d.change(unit, "started")
	})
}

func (d *display) stepped(unit, step string) {
	d.locked(func() {
		for _, w := range d.running {
			if w.unit == unit && w.step != step {
				w.step = step
				d.change(unit, step)
			}
		}
	})
}

func (d *display) ended(unit string, err error) {
	d.locked(func() {
		i := slices.IndexFunc(d.running, func(w *work) bool { return w.unit == unit })
		if i < 0 {
			return
		}
		how := " after " + since(d.running[i].since)
		d.running = slices.Delete(d.running, i, i+1)
		switch {
		case err == nil:
			d.done++
			how = "done" + how
		case interrupted(d.ctx, err):
			how = "stopped" + how
		default:
			d.failed++
			how = "FAILED" + how + ": " + fail.All(err)[0].Message
		}
		d.stays(short(unit) + ": " + how)
	})
}

// downloads shows a program that comes from its vendor, until the caller calls the function that it gives.
func (d *display) downloads(program string) func() {
	one := &work{unit: "downloads " + program, since: time.Now()}
	d.locked(func() {
		d.fetched = append(d.fetched, one)
		if d.terminal != nil {
			d.draw("")
		} else {
			d.stays(one.unit)
		}
	})
	return func() {
		d.locked(func() {
			d.fetched = slices.DeleteFunc(d.fetched, func(w *work) bool { return w == one })
		})
	}
}

// change shows what a running unit does now.
func (d *display) change(unit, what string) {
	if d.terminal != nil {
		d.draw("")
		return
	}
	d.stays(short(unit) + ": " + what)
}

// stays shows a line that nothing changes later.
func (d *display) stays(text string) {
	if d.terminal != nil {
		d.draw(line(text) + "\n")
		return
	}
	fmt.Fprintf(d.to, "%s %s\n", time.Now().Format(time.TimeOnly), line(text))
}

// tick shows that the work goes on.
func (d *display) tick() {
	if d.terminal != nil {
		d.draw("")
		return
	}
	d.stays("still working. " + strings.Join(d.lines(), "; "))
}

// lines gives the numbers, and then one line per download and running unit.
func (d *display) lines() []string {
	waiting := d.total - d.done - d.failed - len(d.running)
	all := []string{fmt.Sprintf("%d done, %d running, %d waiting, %d failed", d.done, len(d.running), waiting, d.failed)}
	for _, w := range d.fetched {
		all = append(all, w.unit+" "+since(w.since))
	}
	for _, w := range d.running {
		all = append(all, strings.TrimSuffix(short(w.unit)+" "+since(w.since)+": "+line(w.step), ": "))
	}
	return all
}

// draw replaces the lines that change. A text above them stays. All of it is one write. No line is longer than the
// terminal is wide, and there are never more than fit, because the cursor cannot go back above the first line.
func (d *display) draw(above string) {
	width, height, err := term.GetSize(int(d.terminal.Fd()))
	if err != nil || width < 20 || height < 4 {
		width, height = 80, 24
	}
	text := d.erase() + above
	shown := d.lines()
	shown = shown[:min(len(shown), height-1)]
	for _, one := range shown {
		if letters := []rune(one); len(letters) >= width {
			one = string(letters[:width-1])
		}
		text += one + "\n"
	}
	d.drawn = len(shown)
	io.WriteString(d.to, text)
}

// erase gives what takes the changing lines away.
func (d *display) erase() string {
	if d.drawn == 0 {
		return ""
	}
	return fmt.Sprintf("\x1b[%dA\r\x1b[J", d.drawn)
}

// close takes the changing lines away, and shows nothing more.
func (d *display) close() {
	d.locked(func() {
		d.timer.Stop()
		io.WriteString(d.to, d.erase())
		d.closed = true
	})
}

func since(t time.Time) string { return time.Since(t).Round(time.Second).String() }
