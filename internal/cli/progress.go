package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// progressHeartbeat bounds how long an appended running row may stay silent
// before it is repeated with the time elapsed so far. A terminal row is
// redrawn in place every progressRefresh instead.
const (
	progressHeartbeat = 10 * time.Second
	progressRefresh   = time.Second
)

// progressWrapGuard keeps the last column empty, because a terminal
// that wraps as soon as a line is filled would start a second physical line
// the erase cannot reach.
const progressWrapGuard = 1

// progressElision is the shared renderer marker asserted by redraw tests.
const progressElision = "..."

// progressTokenWidth aligns streamed rows without knowing which tokens follow:
// every token a running step can stream is at most as wide as [RUNNING].
const progressTokenWidth = len("[RUNNING]")

// progressClock is the presenter's only source of time. Composition injects
// the wall clock; contract tests inject a manual one so goldens never wait.
type progressClock struct {
	now   func() time.Time
	after func(time.Duration, func()) func() bool
}

// progressColumns reports the width of the terminal the rows are redrawn on.
// The presenter reads it for every row so a resize takes effect on the next
// refresh; a nil reader means output is not a terminal and rows are appended.
type progressColumns func() int

func systemProgressClock() progressClock {
	return progressClock{
		now:   time.Now,
		after: func(delay time.Duration, fire func()) func() bool { return time.AfterFunc(delay, fire).Stop },
	}
}

// progressEvent is one event of the long-running progress stream. Nested marks
// Detail as a sub-step of the running step, which never settles as a row of its
// own; Completed of Declared is how much of the step its sub-steps have proved.
type progressEvent struct {
	Key       string
	Heading   string
	Label     string
	Identity  string
	Detail    string
	Status    string
	Position  int
	Total     int
	Completed int
	Declared  int
	Nested    bool
	Measure   string
}

// progressPresenter serializes adapter callbacks and heartbeat updates.
// A terminal retains ordered step rows until their section closes. A pipe
// receives an append-only transcript.
type progressPresenter struct {
	out      io.Writer
	clock    progressClock
	columns  progressColumns
	overview func() []string
	planned  func([]*progressStep) []*progressStep
	observe  func(progressEvent)

	mu             sync.Mutex
	heading        string
	prompting      bool
	pendingHeading string
	toolLogs       map[string]bool
	pendingLogs    []string
	steps          []*progressStep
	frame          progressFrame
	releaseEcho    func()
	generation     int
	interrupted    bool
	stop           func() bool
}

type progressStep struct {
	key       string
	label     string
	identity  string
	position  int
	total     int
	detail    string
	nested    bool
	completed int
	declared  int
	measure   string
	ctx       context.Context
	started   time.Time
	lastEvent time.Time
	// reported is when this step last wrote a row, which is what the silence
	// bound is measured from when rows are appended rather than redrawn.
	reported time.Time
	// note is the trailing text a redraw carries. A step that just reported
	// has none, because the row is news; one repeated by the heartbeat says
	// how long it has stood there, which is the one thing an unchanged row
	// cannot tell a reader.
	note    string
	settled string
}

func (p *progressPresenter) report(ctx context.Context, event progressEvent) {
	if p == nil || p.out == nil || event.Label == "" || presentationFor(p.out).Progress == "never" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil || p.interrupted {
		return
	}
	now := p.clock.now()
	if p.prompting {
		if event.Heading != "" {
			p.pendingHeading = event.Heading
		}
	} else {
		p.openHeading(event.Heading)
	}
	step := p.find(event)
	if step == nil {
		step = &progressStep{key: event.Key, label: event.Label, position: event.Position, total: event.Total, started: now}
		p.insert(step)
	} else if step.settled != "" && event.Status == "running" {
		step.started = now
		step.completed, step.declared = 0, 0
	}
	if p.observe != nil {
		p.observe(event)
	}
	step.ctx, step.lastEvent = ctx, now
	step.identity = event.Identity
	if event.Declared > 0 {
		step.completed, step.declared = event.Completed, event.Declared
	}
	// A settled sub-step proves part of its step; the step owns the only row,
	// so the completion it just advanced is shown by the next one.
	if event.Nested && event.Status != "running" {
		return
	}
	if event.Nested || event.Status == "running" {
		step.settled, step.label = "", event.Label
		step.nested = event.Nested
		step.detail, step.note, step.measure = event.Detail, "", event.Measure
		if !p.prompting {
			p.running(step, now)
			p.arm(now)
		}
		return
	}
	step.settled, step.detail, step.note = event.Status, event.Detail, formatElapsed(now.Sub(step.started))
	if !p.prompting {
		p.flushSettled(now)
		p.arm(now)
	}
}

// find answers with the step an event belongs to. A step is identified by what
// it is and where it sits in its total, so two steps running at the same time
// never share a line.
func (p *progressPresenter) find(event progressEvent) *progressStep {
	for _, step := range p.steps {
		if step.position != event.Position || step.total != event.Total {
			continue
		}
		if event.Key != "" && step.key == event.Key || event.Key == "" && step.label == event.Label {
			return step
		}
	}
	return nil
}

func (p *progressPresenter) insert(step *progressStep) {
	index := len(p.steps)
	if step.position > 0 {
		if later := slices.IndexFunc(p.steps, func(other *progressStep) bool { return other.position > step.position }); later >= 0 {
			index = later
		}
	}
	p.steps = slices.Insert(p.steps, index, step)
}

func (step *progressStep) active() bool {
	return step.settled == "" && (step.ctx == nil || step.ctx.Err() == nil)
}

func (p *progressPresenter) release() []*progressStep {
	var released []*progressStep
	for _, step := range p.steps {
		if step.settled != "" && !p.heldBack(step) {
			released = append(released, step)
		}
	}
	p.steps = slices.DeleteFunc(p.steps, func(step *progressStep) bool { return slices.Contains(released, step) })
	return released
}

func (p *progressPresenter) heldBack(step *progressStep) bool {
	if step.position <= 0 {
		return false
	}
	return slices.ContainsFunc(p.steps, func(other *progressStep) bool {
		return other.active() && other.position > 0 && other.position < step.position && other.total == step.total
	})
}

// finish terminates the block a terminal is still rewriting and stops the
// heartbeat, so whatever follows the operation starts on its own line. A step
// that never settled keeps the running row it last wrote, because that is what
// it proved.
func (p *progressPresenter) finish() {
	if p == nil || p.out == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closeLine()
	if p.heading != "" {
		separatePresentation(p.out)
		p.heading = ""
	}
}

func (p *progressPresenter) interrupting(out io.Writer, escalates, relays bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.interrupted {
		return
	}
	p.interrupted = true
	p.pendingHeading, p.pendingLogs = "", nil
	running := 0
	for _, step := range p.steps {
		if step.settled == "" {
			running++
		}
	}
	p.closeLine()
	next := "Cancellation continues until the running work settles."
	switch {
	case escalates:
		next = "Press Ctrl-C again to exit now. The next apply or destroy checks what the steps did."
	case relays:
		next = "A second Ctrl-C is passed to sudo."
	}
	action := "Stopping active work and recording its outcome."
	if running != 0 {
		action = fmt.Sprintf("Stopping %d running %s and recording their outcome.", running, plural(running, "step", "steps"))
	}
	fmt.Fprintf(out, "  ! Interrupt received. %s %s\n", action, next)
}

// withPrompt suspends terminal writes while progress events continue.
func (p *progressPresenter) withPrompt(read func()) {
	p.mu.Lock()
	p.prompting = true
	p.stopHeartbeat()
	p.generation++
	var out strings.Builder
	p.frame.clear(&out)
	if out.Len() != 0 {
		io.WriteString(p.out, out.String())
	}
	p.holdEcho(false)
	p.mu.Unlock()
	defer p.resumeAfterPrompt()
	read()
}

func (p *progressPresenter) resumeAfterPrompt() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prompting = false
	if p.interrupted {
		return
	}
	if p.pendingHeading != "" && p.pendingHeading != p.heading {
		p.writeHeading(p.pendingHeading)
	}
	p.pendingHeading = ""
	for _, location := range p.pendingLogs {
		p.writeToolLog(location)
	}
	p.pendingLogs = nil
	if len(p.steps) == 0 {
		return
	}
	now := p.clock.now()
	p.flushSettled(now)
	if !p.terminal() {
		for _, step := range p.steps {
			if step.active() && step.reported.IsZero() {
				p.running(step, now)
			}
		}
	}
	p.arm(now)
}

// arm schedules the next moment any step needs a row: the next redraw on a
// terminal, and otherwise the earliest moment a step will have been silent for
// the whole bound. The generation lets a fired timer detect that newer rows
// already replaced the ones it would repeat.
func (p *progressPresenter) arm(now time.Time) {
	p.stopHeartbeat()
	// Only a step that can still report is worth waking for. A cancelled one
	// never writes another row, so counting it would schedule a wake-up that
	// changes nothing and immediately asks for the next.
	waiting := false
	delay := progressRefresh
	if !p.terminal() {
		delay = progressHeartbeat
	}
	for _, step := range p.steps {
		if !step.active() {
			continue
		}
		waiting = true
		if p.terminal() {
			continue
		}
		if remaining := progressHeartbeat - now.Sub(step.reported); remaining < delay {
			delay = max(remaining, 0)
		}
	}
	if !waiting {
		return
	}
	p.generation++
	generation := p.generation
	p.stop = p.clock.after(delay, func() { p.beat(generation) })
}

// beat repeats what is still running. A terminal redraws every row of the
// block with the time each step has taken; anywhere else only the steps that
// have gone quiet for the whole bound write a row.
func (p *progressPresenter) beat(generation int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.generation != generation || len(p.steps) == 0 {
		return
	}
	now := p.clock.now()
	if p.terminal() {
		redrawn := false
		for _, step := range p.steps {
			if !step.active() {
				continue
			}
			if step.measure == "" {
				step.note = step.heartbeatNote(now)
			}
			redrawn = true
		}
		if redrawn {
			p.redraw()
		}
		p.arm(now)
		return
	}
	for _, step := range p.steps {
		if !step.active() {
			continue
		}
		if now.Sub(step.reported) >= progressHeartbeat {
			p.append(step, "running", step.detail, step.heartbeatNote(now), now)
		}
	}
	p.arm(now)
}

func (step *progressStep) heartbeatNote(now time.Time) string {
	running := "running"
	if elapsed := heartbeatElapsed(now.Sub(step.started)); elapsed != "" {
		running += " " + elapsed
	}
	silent := now.Sub(step.lastEvent)
	since := heartbeatElapsed(silent)
	if silent >= 5*time.Minute {
		return running + ", no update for " + since
	}
	if since == "" {
		return running + ", last update just now"
	}
	return running + ", last update " + since + " ago"
}

func heartbeatElapsed(duration time.Duration) string {
	elapsed := formatElapsed(duration)
	if strings.HasSuffix(elapsed, "m0s") {
		elapsed = strings.TrimSuffix(elapsed, "0s")
	}
	if strings.HasSuffix(elapsed, "h0m") {
		elapsed = strings.TrimSuffix(elapsed, "0m")
	}
	return elapsed
}

func (p *progressPresenter) stopHeartbeat() {
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
}

// toolLog places a complete location above the redrawn rows without ending
// concurrent steps or moving their elapsed-time origin.
func (p *progressPresenter) toolLog(location string) {
	if presentationFor(p.out).Progress == "never" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.interrupted || p.toolLogs[location] {
		return
	}
	if p.toolLogs == nil {
		p.toolLogs = make(map[string]bool)
	}
	p.toolLogs[location] = true
	if p.prompting {
		p.pendingLogs = append(p.pendingLogs, location)
		return
	}
	p.writeToolLog(location)
	if p.terminal() && len(p.steps) != 0 {
		p.redraw()
	}
}

func (p *progressPresenter) writeToolLog(location string) {
	var out strings.Builder
	p.frame.clear(&out)
	out.WriteString(displayIndent + "Tool log" + strings.Repeat(" ", displayGap) + escapeDisplayLine(location) + "\n")
	io.WriteString(p.out, out.String())
}

// fields writes one aligned field group, first ending the row a terminal is
// still rewriting so a redraw never overwrites it.
func (p *progressPresenter) fields(values ...field) {
	if len(values) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.interrupted {
		return
	}
	p.closeLine()
	width := 0
	for _, value := range values {
		width = max(width, displayCellWidth(escapeDisplayLine(value.Label)))
	}
	separatePresentation(p.out)
	var group strings.Builder
	options := presentationFor(p.out)
	if p.columns != nil {
		options.Columns = p.columns
	}
	columns := options.columns()
	for _, value := range values {
		label := escapeDisplayLine(value.Label)
		prefix := displayIndent + label + strings.Repeat(" ", width-displayCellWidth(label)+displayGap)
		body := escapeDisplayLine(value.Value)
		if value.keepsLine() {
			if columns-displayCellWidth(prefix) < 12 {
				prefix = displayIndent + label + strings.Repeat(" ", displayGap)
			}
			group.WriteString(prefix + body + "\n")
			continue
		}
		if columns-displayCellWidth(prefix) < 12 {
			prefix = displayIndent
			if label != "" {
				body = label + ": " + body
			}
		}
		for _, line := range wrapDisplayText(body, columns-displayCellWidth(prefix)) {
			group.WriteString(prefix + line + "\n")
			prefix = strings.Repeat(" ", displayCellWidth(prefix))
		}
	}
	io.WriteString(p.out, group.String())
}

// openHeading prints a heading the first time it is needed. The blank line
// separates it from the headline or plan that every progress stream follows.
// A heading owns its block: the steps under the previous one keep the rows
// they last wrote and are not redrawn again, so a new heading opens a block of
// its own rather than one carrying rows from above it.
func (p *progressPresenter) opened(heading string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.heading == heading || p.pendingHeading == heading
}

func (p *progressPresenter) openHeading(heading string) {
	if heading == "" || p.heading == heading {
		return
	}
	p.closeLine()
	p.writeHeading(heading)
}

func (p *progressPresenter) writeHeading(heading string) {
	p.heading = heading
	separatePresentation(p.out)
	io.WriteString(p.out, displayIndent+styleAccent(escapeDisplayLine(heading), presentationFor(p.out))+"\n")
}

// closeLine commits the terminal rows to the transcript before the next
// section can write. A pipe only needs the outcomes it has held back.
func (p *progressPresenter) closeLine() {
	var out strings.Builder
	p.frame.clear(&out)
	if len(p.steps) != 0 {
		if p.terminal() {
			steps, overview := p.terminalRows()
			for _, step := range steps {
				out.WriteString(p.stepRow(step, 0))
				out.WriteByte('\n')
			}
			for _, row := range overview {
				out.WriteString(row)
				out.WriteByte('\n')
			}
		} else {
			for _, step := range p.steps {
				if step.settled != "" {
					out.WriteString(p.stepRow(step, 0))
					out.WriteByte('\n')
				}
			}
		}
	}
	if out.Len() != 0 {
		io.WriteString(p.out, out.String())
	}
	p.holdEcho(false)
	p.stopHeartbeat()
	p.steps = nil
}

func (p *progressPresenter) running(step *progressStep, now time.Time) {
	if p.terminal() {
		p.redraw()
	} else {
		p.append(step, "running", step.detail, "", now)
	}
}

func (p *progressPresenter) flushSettled(now time.Time) {
	if p.terminal() {
		p.redraw()
		return
	}
	for _, settled := range p.release() {
		p.append(settled, settled.settled, settled.detail, settled.note, now)
	}
}

// append writes one row into a stream that scrolls, and records that this step
// has just spoken.
func (p *progressPresenter) append(step *progressStep, status, detail, suffix string, now time.Time) {
	step.reported = now
	io.WriteString(p.out, p.row(status, step, detail, suffix)+"\n")
}

// terminalRows uses the frozen plan when one was presented. The lifecycle
// overview supplies the meter first, followed by any dependency notes.
func (p *progressPresenter) terminalRows() ([]*progressStep, []string) {
	steps := p.steps
	if p.heading == "Progress" && p.overview != nil {
		if overview := p.overview(); len(overview) != 0 {
			steps = p.planned(steps)
			return steps, append(overview[1:], overview[0])
		}
	}
	return steps, p.countedMeter(steps)
}

// A numbered command can report settled steps when the phase declares one
// coherent total. Each reported outcome counts, including a failed check.
func (p *progressPresenter) countedMeter(steps []*progressStep) []string {
	if len(steps) == 0 || steps[0].total <= 1 {
		return nil
	}
	total, finished, last := steps[0].total, 0, 0
	for _, step := range steps {
		if step.total != total || step.position <= last || step.position > total {
			return nil
		}
		last = step.position
		if step.settled != "" {
			finished++
		}
	}
	label := "steps finished"
	if p.heading == "Checks" {
		label = "checks finished"
	}
	return []string{progressMeter(finished, total, label, presentationFor(p.out))}
}

func (p *progressPresenter) redraw() {
	columns := p.columns()
	height, capacity := 0, 0
	if rows := presentationFor(p.out).Rows; rows != nil {
		height = rows()
		capacity = max(1, height)
	}
	steps, overview := p.terminalRows()
	var rows []string
	fit := func(row string) string { return fitDisplayRow(row, max(1, columns-progressWrapGuard)) }
	if capacity > 0 && len(overview) != 0 {
		// Only the meter is required in the footer. Dependency notes use
		// any space left by the steps.
		overview = overview[max(0, len(overview)-max(1, capacity-len(steps))):]
	}
	room := capacity - len(overview)
	if capacity > 0 && len(steps) > room {
		var folded int
		steps, folded = visibleProgressSteps(steps, room)
		if room > 1 {
			rows = append(rows, fit(displayIndent+styleMuted(fmt.Sprintf("%d more steps", folded), presentationFor(p.out))))
		} else if len(overview) != 0 {
			overview = []string{overview[len(overview)-1] + fmt.Sprintf(" · %d more steps", folded)}
		}
	}
	for _, step := range steps {
		rows = append(rows, p.stepRow(step, columns))
	}
	for _, row := range overview {
		rows = append(rows, fit(row))
	}
	if update := p.frame.update(rows, columns, height); update != "" {
		p.holdEcho(len(rows) != 0)
		io.WriteString(p.out, update)
	}
}

// Reserve a row for the folded count when room permits. Choose running and
// problem rows first, then fill remaining slots in plan order.
func visibleProgressSteps(steps []*progressStep, room int) ([]*progressStep, int) {
	limit := max(0, room)
	if room > 1 {
		limit--
	}
	selected := make(map[*progressStep]bool, limit)
	for _, accepts := range []func(*progressStep) bool{
		(*progressStep).active,
		func(step *progressStep) bool {
			return step.settled == "failed" || step.settled == "unknown" || step.settled == "canceled"
		},
		func(*progressStep) bool { return true },
	} {
		for _, step := range steps {
			if len(selected) == limit {
				break
			}
			if accepts(step) {
				selected[step] = true
			}
		}
	}
	visible := make([]*progressStep, 0, len(selected))
	for _, step := range steps {
		if selected[step] {
			visible = append(visible, step)
		}
	}
	return visible, len(steps) - len(visible)
}

func (p *progressPresenter) stepRow(step *progressStep, columns int) string {
	status := step.settled
	if status == "" {
		status = "running"
	}
	return p.rowAt(status, step, step.detail, step.note, columns)
}

func (p *progressPresenter) holdEcho(live bool) {
	if hold := presentationFor(p.out).HoldInputEcho; live && hold != nil && p.releaseEcho == nil {
		p.releaseEcho = hold()
	} else if !live && p.releaseEcho != nil {
		p.releaseEcho()
		p.releaseEcho = nil
	}
}

// row renders one step's line. On a terminal it is bounded by the width the
// terminal reports, so the block's height is exactly one line per step.
func (p *progressPresenter) row(status string, step *progressStep, detail, suffix string) string {
	columns := 0
	if p.columns != nil {
		columns = p.columns()
	}
	return p.rowAt(status, step, detail, suffix, columns)
}

func (p *progressPresenter) rowAt(status string, step *progressStep, detail, suffix string, columns int) string {
	token := progressStatusToken(status)
	opts := presentationFor(p.out)
	lead := displayIndent + styleState(token, opts) + strings.Repeat(" ", max(progressTokenWidth-len(token), 0)+displayGap)
	subject := progressPosition(step.position, step.total) + lifecycleActionLabel(step.label, step.identity, opts)
	if detail != "" {
		subject += styleMuted(": "+escapeDisplayLine(detail), opts)
		if step.declared > 0 {
			subject += styleMuted(fmt.Sprintf(" - %d%%", step.completed*100/step.declared), opts)
		}
	}
	if status == "running" && suffix == "" {
		suffix = step.measure
	}
	tail := ""
	if suffix != "" {
		tail = styleMuted(strings.Repeat(" ", displayGap)+suffix, opts)
	}
	if columns <= 0 {
		return lead + subject + tail
	}
	if status == "running" && step.nested && detail != "" && displayCellWidth(lead+subject+tail) > columns-progressWrapGuard {
		subject = progressPosition(step.position, step.total)
		if step.identity != "" {
			subject += styleIdentity(escapeDisplayLine(step.identity), opts) + ": "
		}
		subject += escapeDisplayLine(detail)
		if step.identity == "" {
			subject += styleMuted(" ("+escapeDisplayLine(step.label)+")", opts)
		}
	}
	return fitTerminalRow(lead, subject, tail, columns)
}

// progressPosition opens the subject with the step's place in its known total.
// The position is padded to the total's width so every step's label starts at
// the same column, whatever the counter reaches.
func progressPosition(position, total int) string {
	if position <= 0 || total <= 0 {
		return ""
	}
	return fmt.Sprintf("[%*d/%d] ", len(strconv.Itoa(total)), position, total)
}

// fitTerminalRow bounds a redrawn row to the terminal it is rewritten on. A
// wider row wraps, and the erase sequence then clears only its last physical
// line, so every refresh would leave one more copy of the overflow behind. The
// subject is elided from the right and the trailing note kept, because the
// elapsed time is what an operator watches while a step runs.
func fitTerminalRow(lead, subject, tail string, columns int) string {
	row := lead + subject + tail
	columns -= progressWrapGuard
	if columns <= 0 {
		return ""
	}
	if displayCellWidth(row) <= columns {
		return row
	}
	room := columns - displayCellWidth(lead) - displayCellWidth(tail)
	if room <= 0 {
		return fitDisplayRow(row, columns)
	}
	return lead + fitDisplayRow(subject, room) + tail
}

// formatElapsed truncates to whole seconds and omits anything shorter than one
// second, so an instant step closes without a meaningless duration.
func formatElapsed(elapsed time.Duration) string {
	elapsed = elapsed.Truncate(time.Second)
	if elapsed < time.Second {
		return ""
	}
	return elapsed.String()
}

// progressStatusToken maps every status a step or sub-step reports onto the
// output contract's tokens: work in flight has no terminal outcome, and a
// finished step reports the outcome it proved.
func progressStatusToken(status string) string {
	switch status {
	case "running":
		return "[RUNNING]"
	case "ok", "unchanged":
		return "[OK]"
	case "changed", "done":
		return "[DONE]"
	case "skipped":
		return "[SKIPPED]"
	case "pending", "deferred":
		return "[PENDING]"
	case "failed":
		return "[FAIL]"
	case "canceled":
		return "[CANCELED]"
	}
	return "[UNKNOWN]"
}

func (p *progressPresenter) terminal() bool { return p.columns != nil && p.columns() > 0 }
