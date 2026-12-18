package cli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rivo/uniseg"
	"golang.org/x/term"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
)

// The transcript and the live area share a single cursor, even when the
// scheduler runs several independent steps at once.
type liveProgress struct {
	mu          sync.Mutex
	cmd         *command
	follow      string
	total       int
	size        func() (int, int)
	frame       progressFrame
	releaseEcho func()
	active      map[int]*progressRow
	checked     bool
	settled     map[int]bool
	stopped     int
	timer       *time.Timer
	paused      bool
	pending     strings.Builder
}

type progressRow struct {
	label, detail string
	start, last   time.Time
}

func (c *command) progress(total int) *liveProgress {
	if c.output != "text" || c.dry || c.Out == nil {
		return nil
	}
	p := &liveProgress{cmd: c, total: total, active: map[int]*progressRow{}, settled: map[int]bool{}}
	if isTTY(c.Out) && os.Getenv("TERM") != "dumb" {
		fd := int(c.Out.(*os.File).Fd())
		p.size = func() (int, int) {
			w, h, err := term.GetSize(fd)
			if err != nil || w < 1 || h < 1 {
				return 80, 1
			}
			return w, h
		}
	}
	return p
}

func (c *command) operationProgress(op *engine.Operation) *liveProgress {
	p := c.progress(len(op.Plan.Steps))
	if p != nil {
		p.follow = logCommand(c.context, op.ID) + " --follow"
	}
	return p
}

func (p *liveProgress) tracker() engine.StepTracker {
	if p == nil {
		return nil
	}
	action := fieldLabel(p.cmd.verb())
	return func(ctx context.Context, i int, id string, checking bool) (context.Context, func(bool)) {
		if checking {
			return p.begin(ctx, i, "Check", id, true)
		}
		return p.begin(ctx, i, action, id, false)
	}
}

func (p *liveProgress) begin(ctx context.Context, i int, action, id string, checking bool) (context.Context, func(bool)) {
	if p == nil || checking && p.size == nil {
		return ctx, func(bool) {}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var out io.Writer = p.cmd.Out
	if p.paused {
		out = &p.pending
	}
	if !checking && !p.cmd.progressShown {
		if p.cmd.shown != "" {
			fmt.Fprintln(out)
		}
		fmt.Fprintln(out, "  "+p.cmd.title("Progress")+"\n")
		// Both lifecycle engines save the initial event before starting actions.
		if p.follow != "" {
			fmt.Fprintf(out, "    %s  %s\n\n", p.cmd.style(p.cmd.Out, muted, "Follow"), p.cmd.style(p.cmd.Out, "1", p.follow))
		}
		p.cmd.progressShown = true
	}
	now := time.Now()
	// An observed plan may be checked again after confirmation. Never
	// credit those checks to the action or to a later review.
	if p.checked != checking || p.settled[i] {
		clear(p.settled)
		p.stopped = 0
		p.checked = checking
	}
	position := fmt.Sprintf("[%*d/%d] ", len(fmt.Sprint(p.total)), i+1, p.total)
	row := &progressRow{label: position + action + " " + plain(id), start: now, last: now}
	p.active[i] = row
	if p.size == nil {
		fmt.Fprintln(out, p.line(row, "[RUNNING]", now, 0))
	} else {
		p.draw(now)
	}
	if p.timer == nil {
		var timer *time.Timer
		timer = time.AfterFunc(time.Second, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.timer != timer {
				return
			}
			p.draw(time.Now())
			timer.Reset(time.Second)
		})
		p.timer = timer
	}
	ctx = runner.WithGroupObserver(ctx, func(group string) {
		if detail := groupDescription(group); detail != "" {
			p.mu.Lock()
			row.detail = detail
			p.mu.Unlock()
		}
	})
	return ctx, func(ok bool) {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.active, i)
		p.settled[i] = true
		if !ok {
			p.stopped++
		}
		if len(p.active) == 0 {
			p.timer.Stop()
			p.timer = nil
			if p.releaseEcho != nil {
				p.releaseEcho()
			}
		}
		var out strings.Builder
		if !checking || len(p.active) == 0 {
			p.frame.clear(&out)
		}
		now := time.Now()
		if !checking {
			status := "[DONE]"
			if !ok {
				status = "[STOPPED]"
			}
			row.detail = ""
			fmt.Fprintln(&out, p.line(row, status, now, 0))
			if p.size != nil && len(p.settled) == p.total && p.total > 1 {
				width, _ := p.size()
				if meter := p.meter(width - 1); meter != "" {
					fmt.Fprintln(&out, meter)
				}
			}
		}
		if p.paused {
			p.pending.WriteString(out.String())
			return
		}
		io.WriteString(p.cmd.Out, out.String())
		if len(p.active) > 0 {
			p.draw(now)
		}
	}
}

// Keep the terminal free for a hidden prompt without stalling other workers.
func (p *liveProgress) pause() func() {
	if p == nil {
		return func() {}
	}
	p.mu.Lock()
	p.paused = true
	if p.releaseEcho != nil {
		p.releaseEcho()
	}
	var out strings.Builder
	p.frame.clear(&out)
	io.WriteString(p.cmd.Out, out.String())
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.paused = false
		io.WriteString(p.cmd.Out, p.pending.String())
		p.pending.Reset()
		if len(p.active) > 0 {
			p.draw(time.Now())
		}
	}
}

func (p *liveProgress) draw(now time.Time) {
	if p.paused {
		return
	}
	keys := slices.Sorted(maps.Keys(p.active))
	if p.size == nil {
		for _, key := range keys {
			row := p.active[key]
			if now.Sub(row.last) >= 10*time.Second {
				fmt.Fprintln(p.cmd.Out, p.line(row, "[RUNNING]", now, 0))
				row.last = now
			}
		}
		return
	}
	p.holdEcho()
	width, height := p.size()
	// Keep the transcript boundary and some history visible. One live
	// line always belongs to the meter, even on a one-row terminal.
	room := max(0, height-1-min(3, height/3))
	rows := make([]string, 0, min(len(keys)+1, room+1))
	folded := 0
	if len(keys) > room && room > 0 {
		room--
		folded = len(keys) - room
	}
	for _, key := range keys[:min(len(keys), room)] {
		rows = append(rows, p.line(p.active[key], "[RUNNING]", now, width))
	}
	if folded > 0 {
		summary := fmt.Sprintf("  … %d more running", folded)
		if room == 0 {
			summary = fmt.Sprintf("  %d running", folded)
		}
		hidden := fitProgress(summary, width-1)
		rows = append(rows, p.cmd.style(p.cmd.Out, muted, hidden))
	}
	rows = append(rows, p.meter(width-1))
	io.WriteString(p.cmd.Out, p.frame.update(rows, width, height))
}

// The bar measures observed outcomes, never elapsed time or success.
// Decide what fits before adding color so clipping cannot split an escape.
func (p *liveProgress) meter(limit int) string {
	if p.total <= 0 || limit <= 0 {
		return ""
	}
	finished := len(p.settled)
	percent := fmt.Sprintf("%d%%", 100*finished/p.total)
	count := fmt.Sprintf("%d/%d", finished, p.total)
	label := " steps finished"
	if p.checked {
		label = " checks finished"
	}
	detail := ""
	if len(p.active) > 0 {
		detail = fmt.Sprintf(" · %d active", len(p.active))
	}
	if p.stopped > 0 {
		detail = fmt.Sprintf(" · %d stopped", p.stopped) + detail
	}
	const cells = 10
	filled := cells * finished / p.total
	bar := strings.Repeat("■", filled)
	empty := strings.Repeat("□", cells-filled)
	room := limit - 2 - cells - 1 - len(percent)
	if room < 0 {
		if len(percent)+1+len(count) <= limit {
			return percent + " " + count
		}
		if len(percent) <= limit {
			return percent
		}
		return fitProgress(count, limit)
	}
	color := accent
	if p.stopped > 0 {
		color = failure
	} else if finished == p.total {
		color = success
	}
	line := "  " + p.cmd.style(p.cmd.Out, color, bar) + p.cmd.style(p.cmd.Out, muted, empty) + " " + p.cmd.style(p.cmd.Out, "1", percent)
	for _, suffix := range []string{" · " + count + label + detail, " · " + count + detail, " · " + count, " " + count} {
		if uniseg.StringWidth(suffix) <= room {
			return line + p.cmd.style(p.cmd.Out, muted, suffix)
		}
	}
	return line
}

func (p *liveProgress) line(row *progressRow, status string, now time.Time, width int) string {
	text := row.label
	if row.detail != "" {
		text += " — " + row.detail
	}
	elapsed := "  " + now.Sub(row.start).Truncate(time.Second).String()
	prefix := "  " + status + "  "
	if width > 0 {
		// Keep the last column free so a terminal cannot wrap a live row.
		room := width - 1 - len(prefix) - len(elapsed)
		if room < 10 {
			room = width - 1 - len(elapsed)
			if room < 1 {
				return fitProgress(strings.TrimSpace(elapsed), width-1)
			}
			return fitProgress(text, room) + elapsed
		}
		text = fitProgress(text, room)
	}
	return "  " + p.cmd.outcomeLabel(status) + strings.Repeat(" ", len("[RUNNING]")-len(status)+2) + text + p.cmd.style(p.cmd.Out, muted, elapsed)
}

func fitProgress(text string, limit int) string {
	if limit < 1 {
		return ""
	}
	if uniseg.StringWidth(text) <= limit {
		return text
	}
	g := uniseg.NewGraphemes(text)
	var out strings.Builder
	for g.Next() {
		limit -= g.Width()
		if limit < 1 {
			break
		}
		out.WriteString(g.Str())
	}
	return out.String() + "…"
}

// A provider may send arbitrary text. Only known stage identifiers have a
// display name. Never forward its raw messages or command arguments.
func groupDescription(group string) string {
	switch group {
	case "read-state":
		return "read power state"
	case "read-media":
		return "check virtual media"
	case "restart-controller":
		return "restart BMC"
	case "power-on", "power-off", "eject-media", "boot-installer", "build-image", "boot-machines",
		"await-installation", "await-machine", "create-machine", "remove-machine", "update-packages",
		"verify-installation", "verify-readiness", "verify-completion", "verify-absence", "verify-machine",
		"converge-network", "reach-controller", "reach-host", "publish-image", "pull-image", "release-media":
		return strings.ReplaceAll(group, "-", " ")
	case "wait-bootstrap":
		return "wait for bootstrap"
	case "wait-install":
		return "wait for installation"
	}
	return ""
}
