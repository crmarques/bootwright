package cli

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// manualClock fires heartbeats only when a test advances it, so the rows a
// silent step produces are asserted exactly rather than waited for.
type manualClock struct {
	moment time.Time
	timers []*manualTimer
}

type manualTimer struct {
	at      time.Time
	fire    func()
	stopped bool
}

func newManualClock() *manualClock {
	return &manualClock{moment: time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC)}
}

func (c *manualClock) clock() progressClock {
	return progressClock{
		now: func() time.Time { return c.moment },
		after: func(delay time.Duration, fire func()) func() bool {
			timer := &manualTimer{at: c.moment.Add(delay), fire: fire}
			c.timers = append(c.timers, timer)
			return func() bool {
				active := !timer.stopped
				timer.stopped = true
				return active
			}
		},
	}
}

// advance moves one second at a time and fires every due timer, so a
// heartbeat that re-arms itself keeps firing at its interval.
func (c *manualClock) advance(duration time.Duration) {
	end := c.moment.Add(duration)
	for c.moment.Before(end) {
		c.moment = c.moment.Add(time.Second)
		for index := 0; index < len(c.timers); index++ {
			timer := c.timers[index]
			if timer.stopped || timer.at.After(c.moment) {
				continue
			}
			timer.stopped = true
			timer.fire()
		}
	}
}

func newTestProgress() (*progressPresenter, *manualClock, *bytes.Buffer) {
	clock := newManualClock()
	var out bytes.Buffer
	return &progressPresenter{out: sectionPresentation(&out), clock: clock.clock()}, clock, &out
}

// fixedColumns stands in for a terminal of a known width, so a test asserts
// the rows it draws rather than the size of the window it happens to run in.
func fixedColumns(width int) progressColumns { return func() int { return width } }

func newTestTerminalProgress(width int) (*progressPresenter, *manualClock, *bytes.Buffer) {
	clock := newManualClock()
	var out bytes.Buffer
	return &progressPresenter{out: sectionPresentation(&out), clock: clock.clock(), columns: fixedColumns(width)}, clock, &out
}

func TestTerminalProgressKeepsDiscoveryPhaseVisibleBesideALongBlockLabel(t *testing.T) {
	presenter, clock, out := newTestTerminalProgress(80)
	ctx := context.Background()
	label := "inventory Linux-visible disks of node-a in RAM, then power off"
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: label, Identity: "node-a", Status: "running", Position: 6, Total: 8})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: label, Identity: "node-a", Detail: "wait for RAM boot and inventory", Status: "running", Position: 6, Total: 8, Nested: true})
	clock.advance(5 * time.Minute)
	screen := terminalScreen(out.String())
	line := screen[len(screen)-2]
	if !strings.Contains(line, "node-a") || !strings.Contains(line, "wait for RAM") || !strings.Contains(line, "no update for 5m") || utf8.RuneCountInString(line) >= 80 {
		t.Fatalf("current phase or machine disappeared from the progress row: %q", line)
	}
	presenter.finish()
}

const pipedObservationGolden = "cli-diff-observe-progress-piped"

func TestAPipedObservationCheckNamesEachBlockOnce(t *testing.T) {
	clock := newManualClock()
	var out bytes.Buffer
	presenter := &LifecycleProgressPresenter{progress: progressPresenter{out: &out, clock: clock.clock()}}
	const summary = "read what this context's apply realized, changing nothing"
	event := lifecycle.ProgressEvent{Phase: lifecycle.CheckPhase, Block: "observation", Description: summary, Status: "running", Declared: 2}
	for i, block := range []struct{ id, description string }{{"alpha", "serve the alpha artifacts"}, {"bravo", "serve the bravo artifacts"}} {
		event.Group, event.Detail, event.Completed = block.id, block.description, i+1
		presenter.ReportProgress(t.Context(), event)
	}
	event.Group, event.Detail, event.Status = "", "", "ok"
	presenter.ReportProgress(t.Context(), event)
	presenter.Finish()
	for _, description := range []string{"serve the alpha artifacts", "serve the bravo artifacts"} {
		if strings.Count(out.String(), description) != 1 {
			t.Fatalf("progress must name %q once, got:\n%s", description, out.String())
		}
	}
	matchesTextGolden(t, pipedObservationGolden, out.Bytes())
}

func TestProgressRowsAlignAndCloseWithElapsedTime(t *testing.T) {
	presenter, clock, out := newTestProgress()
	ctx := context.Background()
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Controller setup", Status: "running", Position: 1, Total: 2})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Controller setup", Detail: "downloading 3 of 11 wheels", Status: "running", Position: 1, Total: 2, Nested: true})
	clock.advance(3 * time.Second)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Controller setup", Status: "changed", Position: 1, Total: 2})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Controller binding", Status: "changed", Position: 2, Total: 2})
	want := "  Progress\n" +
		"  [RUNNING]  [1/2] Controller setup\n" +
		"  [RUNNING]  [1/2] Controller setup: downloading 3 of 11 wheels\n" +
		"  [DONE]     [1/2] Controller setup  3s\n" +
		"  [DONE]     [2/2] Controller binding\n"
	if out.String() != want {
		t.Fatalf("progress = %q, want %q", out.String(), want)
	}
}

// A step that stays silent is repeated on the heartbeat with the time since
// the step started, which a new sub-step does not restart: the step owns the
// row, so the row first appeared when the step did.
func TestProgressHeartbeatRepeatsASilentStep(t *testing.T) {
	presenter, clock, out := newTestProgress()
	ctx := context.Background()
	presenter.report(ctx, progressEvent{Heading: "Resolving", Label: "Native packages", Status: "running", Position: 2, Total: 3})
	clock.advance(progressHeartbeat)
	clock.advance(progressHeartbeat)
	presenter.report(ctx, progressEvent{Heading: "Resolving", Label: "Native packages", Detail: "refreshing 3 repositories", Status: "running", Position: 2, Total: 3})
	clock.advance(progressHeartbeat - time.Second)
	if strings.Count(out.String(), "last update") != 2 {
		t.Fatalf("heartbeat fired before its interval: %q", out.String())
	}
	clock.advance(time.Second)
	presenter.report(ctx, progressEvent{Heading: "Resolving", Label: "Native packages", Detail: "14 changes", Status: "ok", Position: 2, Total: 3})
	afterOutcome := out.Len()
	clock.advance(3 * progressHeartbeat)
	want := "  Resolving\n" +
		"  [RUNNING]  [2/3] Native packages\n" +
		"  [RUNNING]  [2/3] Native packages  running 10s, last update 10s ago\n" +
		"  [RUNNING]  [2/3] Native packages  running 20s, last update 20s ago\n" +
		"  [RUNNING]  [2/3] Native packages: refreshing 3 repositories\n" +
		"  [RUNNING]  [2/3] Native packages: refreshing 3 repositories  running 30s, last update 10s ago\n" +
		"  [OK]       [2/3] Native packages: 14 changes  30s\n"
	if out.String() != want {
		t.Fatalf("progress = %q, want %q", out.String(), want)
	}
	if out.Len() != afterOutcome {
		t.Fatal("a closed step kept its heartbeat")
	}
}

// A settled sub-step writes no row of its own: it advances the completion its
// step reports, and the step keeps its row, its heartbeat and its own duration.
func TestProgressSettledSubStepAdvancesCompletionWithoutARow(t *testing.T) {
	presenter, clock, out := newTestProgress()
	ctx := context.Background()
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "running", Position: 1, Total: 1})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Detail: "acquire the pinned server image", Status: "running", Position: 1, Total: 1, Declared: 2, Nested: true})
	clock.advance(4 * time.Second)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Detail: "acquire the pinned server image", Status: "ok", Position: 1, Total: 1, Completed: 1, Declared: 2, Nested: true})
	clock.advance(progressHeartbeat)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "done", Position: 1, Total: 1})
	want := "  Progress\n" +
		"  [RUNNING]  [1/1] Serve artifacts\n" +
		"  [RUNNING]  [1/1] Serve artifacts: acquire the pinned server image - 0%\n" +
		"  [RUNNING]  [1/1] Serve artifacts: acquire the pinned server image - 50%  running 10s, last update 6s ago\n" +
		"  [DONE]     [1/1] Serve artifacts  14s\n"
	if out.String() != want {
		t.Fatalf("progress = %q, want %q", out.String(), want)
	}
}

// A counter that reaches two digits still starts every label at one column, so
// a long plan's steps read as a list rather than as a ragged edge.
func TestProgressPadsThePositionToItsTotal(t *testing.T) {
	presenter, _, out := newTestProgress()
	ctx := context.Background()
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "install the operating system", Status: "done", Position: 9, Total: 12})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "verify the installation", Status: "done", Position: 10, Total: 12})
	want := "  Progress\n" +
		"  [DONE]     [ 9/12] install the operating system\n" +
		"  [DONE]     [10/12] verify the installation\n"
	if out.String() != want {
		t.Fatalf("progress = %q, want %q", out.String(), want)
	}
}

// Each heading opens once, in the order the phases run.
func TestProgressOpensEachHeadingOnce(t *testing.T) {
	presenter, _, out := newTestProgress()
	ctx := context.Background()
	presenter.report(ctx, progressEvent{Heading: "Resolving", Label: "Python and Ansible", Status: "running", Position: 1, Total: 2})
	presenter.report(ctx, progressEvent{Heading: "Resolving", Label: "Python and Ansible", Detail: "Python 3.14.7, Ansible 2.21.4", Status: "ok", Position: 1, Total: 2})
	presenter.report(ctx, progressEvent{Heading: "Resolving", Label: "Native packages", Status: "ok", Detail: "no changes", Position: 2, Total: 2})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Controller setup", Status: "running", Position: 1, Total: 1})
	want := "  Resolving\n" +
		"  [RUNNING]  [1/2] Python and Ansible\n" +
		"  [OK]       [1/2] Python and Ansible: Python 3.14.7, Ansible 2.21.4\n" +
		"  [OK]       [2/2] Native packages: no changes\n" +
		"\n  Progress\n" +
		"  [RUNNING]  [1/1] Controller setup\n"
	if out.String() != want {
		t.Fatalf("progress = %q, want %q", out.String(), want)
	}
}

// Reporting stops at cancellation: neither the heartbeat nor a late outcome
// may claim a step whose result is no longer observable.
func TestProgressStopsAtCancellation(t *testing.T) {
	presenter, clock, out := newTestProgress()
	ctx, cancel := context.WithCancel(context.Background())
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Container runtime", Status: "running", Position: 2, Total: 2})
	written := out.Len()
	cancel()
	clock.advance(3 * progressHeartbeat)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Container runtime", Status: "failed", Position: 2, Total: 2})
	if out.Len() != written {
		t.Fatalf("progress continued after cancellation: %q", out.String())
	}
}

// A terminal shows each step as one line: the running row is redrawn in place
// every second and its outcome overwrites it.
func TestTerminalProgressRewritesTheRunningRowInPlace(t *testing.T) {
	presenter, clock, out := newTestTerminalProgress(120)
	ctx := context.Background()
	presenter.report(ctx, progressEvent{Heading: "Resolving", Label: "Native packages", Status: "running", Position: 2, Total: 2})
	clock.advance(2 * time.Second)
	presenter.report(ctx, progressEvent{Heading: "Resolving", Label: "Native packages", Detail: "no changes", Status: "ok", Position: 2, Total: 2})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Controller setup", Status: "running", Position: 1, Total: 1})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Controller setup", Detail: "downloading 3 of 11 wheels", Status: "running", Position: 1, Total: 1, Nested: true})
	presenter.finish()
	want := []string{"  Resolving",
		"  [OK]       [2/2] Native packages: no changes  2s",
		"  ■■■■■□□□□□ 50% · 1/2 steps finished",
		"", "  Progress",
		"  [RUNNING]  [1/1] Controller setup: downloading 3 of 11 wheels",
		"",
	}
	if screen := terminalScreen(out.String()); !slices.Equal(screen, want) {
		t.Fatalf("screen = %q, want %q", screen, want)
	}
}

func TestLifecycleProgressYieldsToPasswordPrompt(t *testing.T) {
	ctx := context.Background()
	var out bytes.Buffer
	clock := newManualClock()
	echoHeld := false
	options := PresentationOptions{Rows: func() int { return 7 }, HoldInputEcho: func() func() {
		echoHeld = true
		return func() { echoHeld = false }
	}}
	_, reporter := NewLifecyclePresenters(WithPresentation(&out, options), fixedColumns(120), false)
	reporter.(*LifecycleProgressPresenter).progress.clock = clock.clock()

	event := lifecycle.ProgressEvent{Block: "claim", Description: "Claim a provided host", Status: "running"}
	reporter.ReportProgress(ctx, event)
	if !echoHeld {
		t.Fatal("progress did not acquire its terminal")
	}
	const prompt = "SSH password for operator on Machine/fixture: "
	reported := make(chan struct{})
	read := func() {
		if echoHeld {
			t.Error("progress held terminal echo during the prompt")
		}
		out.WriteString(prompt)
		before := out.String()
		go func() {
			defer close(reported)
			other := lifecycle.ProgressEvent{Block: "independent", Description: "Independent step", Status: "running"}
			reporter.ReportProgress(ctx, other)
			other.Status = "ok"
			reporter.ReportProgress(ctx, other)
		}()
		select {
		case <-reported:
		case <-time.After(5 * time.Second):
			t.Error("progress for another block waited for the password")
			out.WriteByte('\n')
			return
		}
		clock.advance(2 * time.Second)
		if out.String() != before {
			t.Error("progress overwrote the prompt while it was waiting for input")
		}
		if !strings.HasSuffix(before, clearProgressArea+prompt) {
			t.Error("progress did not clear its row before the prompt")
		}
		out.WriteByte('\n')
	}
	reporter.WithPrompt(read)
	<-reported

	clock.advance(time.Second)
	event.Status = "ok"
	reporter.ReportProgress(ctx, event)
	reporter.Finish()
	if echoHeld || !strings.Contains(out.String(), prompt+"\n") || !strings.Contains(out.String(), "[OK]") ||
		!strings.Contains(out.String(), "Independent step") {
		t.Fatalf("the prompt or the progress outcome was lost: %q", out.String())
	}
}

// A step that starts while another is still running takes a line of its own,
// so the block grows rather than one step overwriting another's row. A heading
// owns its block: the steps under the previous one keep the rows they last
// wrote and the new heading starts a block carrying none of them.
func TestTerminalProgressGivesEveryRunningStepItsOwnLine(t *testing.T) {
	presenter, clock, out := newTestTerminalProgress(120)
	ctx := context.Background()
	presenter.report(ctx, progressEvent{Heading: "Checks", Label: "Installed host", Detail: "verifying local identity", Status: "running"})
	presenter.report(ctx, progressEvent{Heading: "Checks", Label: "Controller setup", Detail: "verifying the controller runtime", Status: "running"})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "running", Position: 1, Total: 1})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Detail: "acquire the pinned server image", Status: "ok", Position: 1, Total: 1, Nested: true})
	clock.advance(time.Second)
	want := []string{"  Checks",
		"  [RUNNING]  Installed host: verifying local identity",
		"  [RUNNING]  Controller setup: verifying the controller runtime",
		"", "  Progress",
		"  [RUNNING]  [1/1] Serve artifacts  running 1s, last update 1s ago",
	}
	if screen := terminalScreen(out.String()); !slices.Equal(screen, want) {
		t.Fatalf("screen = %q, want %q", screen, want)
	}
}

// Settling a step updates its row and leaves the other rows alone.
func TestTerminalProgressUpdatesOnlyTheSettledStep(t *testing.T) {
	presenter, clock, out := newTestTerminalProgress(120)
	ctx := context.Background()
	for index, label := range []string{"Serve artifacts", "Resolve names", "Realize rhel-01"} {
		presenter.report(ctx, progressEvent{Heading: "Progress", Label: label, Status: "running", Position: index + 1, Total: 3})
	}
	clock.advance(time.Second)
	before := out.Len()
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "done", Position: 1, Total: 3})
	update := out.String()[before:]
	if !strings.Contains(update, "[DONE]     [1/3] Serve artifacts  1s") ||
		strings.Contains(update, clearProgressArea) || strings.Contains(update, "Resolve names") || strings.Contains(update, "Realize rhel-01") {
		t.Fatalf("settling one step also rewrote other rows: %q", update)
	}
	presenter.finish()
}

// Concurrent steps keep their ordered rows while running and when they settle.
func TestTerminalProgressSettlesOutcomesInPositionOrder(t *testing.T) {
	presenter, clock, out := newTestTerminalProgress(120)
	ctx := context.Background()
	for _, step := range []struct {
		label    string
		position int
	}{{"Serve artifacts", 1}, {"Resolve names", 2}, {"Realize rhel-01", 3}} {
		presenter.report(ctx, progressEvent{Heading: "Progress", Label: step.label, Status: "running", Position: step.position, Total: 3})
	}
	clock.advance(time.Second)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Realize rhel-01", Status: "done", Position: 3, Total: 3})
	want := []string{"  Progress",
		"  [RUNNING]  [1/3] Serve artifacts  running 1s, last update 1s ago",
		"  [RUNNING]  [2/3] Resolve names  running 1s, last update 1s ago",
		"  [DONE]     [3/3] Realize rhel-01  1s",
		"  ■■■□□□□□□□ 33% · 1/3 steps finished",
	}
	if screen := terminalScreen(out.String()); !slices.Equal(screen, want) {
		t.Fatalf("screen = %q, want %q", screen, want)
	}
	clock.advance(time.Second)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Resolve names", Status: "done", Position: 2, Total: 3})
	clock.advance(time.Second)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "done", Position: 1, Total: 3})
	presenter.finish()
	want = []string{"  Progress",
		"  [DONE]     [1/3] Serve artifacts  3s",
		"  [DONE]     [2/3] Resolve names  2s",
		"  [DONE]     [3/3] Realize rhel-01  1s",
		"  ■■■■■■■■■■ 100% · 3/3 steps finished",
		"",
	}
	if screen := terminalScreen(out.String()); !slices.Equal(screen, want) {
		t.Fatalf("screen = %q, want %q", screen, want)
	}
}

// terminalScreen replays the cursor controls the presenter may use and answers
// with the lines left on screen.
func terminalScreen(stream string) []string {
	screen := terminalPlayback{lines: []string{""}}
	screen.write(stream)
	return screen.lines
}

type terminalPlayback struct {
	lines, history []string
	row, saved     int
	column         int
	height         int
}

func (screen *terminalPlayback) resize(height int) {
	if len(screen.lines) > height {
		first := len(screen.lines) - height
		screen.history = append(screen.history, screen.lines[:first]...)
		screen.lines = screen.lines[first:]
		screen.row = max(0, screen.row-first)
	}
	for len(screen.lines) < height {
		screen.lines = append(screen.lines, "")
	}
	screen.height = height
}

func (screen *terminalPlayback) move(row int) {
	if screen.height > 0 {
		row = min(row, screen.height-1)
	}
	screen.row = max(0, row)
	for len(screen.lines) <= screen.row {
		screen.lines = append(screen.lines, "")
	}
}

func (screen *terminalPlayback) write(stream string) {
	for len(stream) != 0 {
		switch {
		case strings.HasPrefix(stream, saveProgressCursor):
			screen.saved, stream = screen.row, stream[2:]
		case strings.HasPrefix(stream, restoreProgressCursor):
			screen.move(screen.saved)
			screen.column, stream = 0, stream[2:]
		case strings.HasPrefix(stream, clearProgressArea):
			clear(screen.lines[screen.row:])
			stream = stream[len(clearProgressArea):]
		case strings.HasPrefix(stream, clearProgressLineTail):
			line := []rune(screen.lines[screen.row])
			screen.lines[screen.row] = string(line[:screen.column])
			stream = stream[len(clearProgressLineTail):]
		case strings.HasPrefix(stream, "\x1b["):
			end := strings.IndexAny(stream[2:], "ABHm") + 2
			arg, _, _ := strings.Cut(stream[2:end], ";")
			count, _ := strconv.Atoi(arg)
			switch stream[end] {
			case 'A':
				screen.move(screen.row - count)
			case 'B':
				screen.move(screen.row + count)
			case 'H':
				screen.move(count - 1)
				screen.column = 0
			}
			stream = stream[end+1:]
		case stream[0] == '\r':
			screen.column, stream = 0, stream[1:]
		case stream[0] == '\n':
			if screen.height > 0 && screen.row == screen.height-1 {
				screen.history = append(screen.history, screen.lines[0])
				copy(screen.lines, screen.lines[1:])
				screen.lines[screen.row] = ""
			} else {
				screen.move(screen.row + 1)
			}
			screen.column, stream = 0, stream[1:]
		default:
			value, size := utf8.DecodeRuneInString(stream)
			line := []rune(screen.lines[screen.row])
			if screen.column < len(line) {
				line[screen.column] = value
			} else {
				line = append(line, value)
			}
			screen.lines[screen.row] = string(line)
			screen.column++
			stream = stream[size:]
		}
	}
}

// A row wider than the terminal wraps, and the erase sequence then clears only
// its last physical line, so an unbounded row leaves one more copy of its
// overflow on screen at every refresh instead of settling as one line.
func TestTerminalProgressFitsEveryRowInTheTerminalWidth(t *testing.T) {
	const columns = 60
	presenter, clock, out := newTestTerminalProgress(columns)
	ctx := context.Background()
	step := progressEvent{
		Heading: "Progress", Label: "controller prerequisites for lab-rhel on controller",
		Detail: "resolve the exact client releases this context selects", Status: "running", Position: 1, Total: 8,
	}
	presenter.report(ctx, step)
	clock.advance(time.Second)
	step.Status = "done"
	presenter.report(ctx, step)
	for _, line := range terminalScreen(out.String()) {
		if width := displayCellWidth(line); width >= columns {
			t.Fatalf("row %q occupies %d of %d columns", line, width, columns)
		}
	}
	if !strings.Contains(out.String(), progressElision+"  running 1s, last update 1s ago") {
		t.Fatalf("the elided row dropped its elapsed note: %q", out.String())
	}
}

// Only a redraw is bounded by a width: a pipe, a file and the privilege
// supervisor's relay receive every row whole.
func TestAppendedProgressRowsAreNeverElided(t *testing.T) {
	presenter, _, out := newTestProgress()
	label := strings.Repeat("wide-", 60)
	presenter.report(context.Background(), progressEvent{Heading: "Progress", Label: label, Status: "running"})
	if !strings.Contains(out.String(), label) {
		t.Fatalf("progress = %q, want the whole row", out.String())
	}
}

// Presentation must never carry an attacker-chosen control sequence into the
// operator's terminal, whichever field it arrives in.
func TestProgressEscapesUntrustedText(t *testing.T) {
	presenter, _, out := newTestProgress()
	presenter.report(context.Background(), progressEvent{Heading: "Progress", Label: "serve\x1b[31m", Detail: "pull\r\nimage", Status: "running"})
	rendered := out.String()
	if strings.ContainsAny(rendered, "\x1b\r") || !strings.Contains(rendered, "serve\\u001b[31m: pull\\r\\nimage") {
		t.Fatalf("progress = %q", rendered)
	}
}

// Where rows are appended rather than redrawn — a pipe, a file and the
// privilege supervisor's relay — steps running at the same time interleave in
// the order they report, and each keeps its own silence bound.
func TestAppendedProgressInterleavesConcurrentStepsAndBeatsEachOne(t *testing.T) {
	presenter, clock, out := newTestProgress()
	ctx := context.Background()
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "running", Position: 1, Total: 2})
	clock.advance(4 * time.Second)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Resolve names", Status: "running", Position: 2, Total: 2})
	// Ten seconds after its own last row, each step repeats it once.
	clock.advance(progressHeartbeat)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "done", Position: 1, Total: 2})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Resolve names", Status: "done", Position: 2, Total: 2})
	want := "  Progress\n" +
		"  [RUNNING]  [1/2] Serve artifacts\n" +
		"  [RUNNING]  [2/2] Resolve names\n" +
		"  [RUNNING]  [1/2] Serve artifacts  running 10s, last update 10s ago\n" +
		"  [RUNNING]  [2/2] Resolve names  running 10s, last update 10s ago\n" +
		"  [DONE]     [1/2] Serve artifacts  14s\n" +
		"  [DONE]     [2/2] Resolve names  10s\n"
	if out.String() != want {
		t.Fatalf("progress = %q, want %q", out.String(), want)
	}
}

// An appended stream holds an outcome back until every earlier step settled,
// and never repeats a held step on the heartbeat. Closing the stream writes the
// outcomes still held behind a step that never settled, in position order.
func TestAppendedProgressSettlesOutcomesInPositionOrder(t *testing.T) {
	presenter, clock, out := newTestProgress()
	ctx := context.Background()
	for _, step := range []struct {
		label    string
		position int
	}{{"Serve artifacts", 1}, {"Resolve names", 2}, {"Realize rhel-01", 3}, {"Realize rhel-02", 4}} {
		presenter.report(ctx, progressEvent{Heading: "Progress", Label: step.label, Status: "running", Position: step.position, Total: 4})
	}
	clock.advance(2 * time.Second)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Realize rhel-01", Status: "done", Position: 3, Total: 4})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Resolve names", Status: "failed", Detail: "no answer", Position: 2, Total: 4})
	clock.advance(progressHeartbeat)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "done", Position: 1, Total: 4})
	clock.advance(time.Second)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Realize rhel-02", Status: "done", Position: 4, Total: 4})
	want := "  Progress\n" +
		"  [RUNNING]  [1/4] Serve artifacts\n" +
		"  [RUNNING]  [2/4] Resolve names\n" +
		"  [RUNNING]  [3/4] Realize rhel-01\n" +
		"  [RUNNING]  [4/4] Realize rhel-02\n" +
		"  [RUNNING]  [1/4] Serve artifacts  running 10s, last update 10s ago\n" +
		"  [RUNNING]  [4/4] Realize rhel-02  running 10s, last update 10s ago\n" +
		"  [DONE]     [1/4] Serve artifacts  12s\n" +
		"  [FAIL]     [2/4] Resolve names: no answer  2s\n" +
		"  [DONE]     [3/4] Realize rhel-01  2s\n" +
		"  [DONE]     [4/4] Realize rhel-02  13s\n"
	if out.String() != want {
		t.Fatalf("progress = %q, want %q", out.String(), want)
	}

	presenter, _, out = newTestProgress()
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "running", Position: 1, Total: 2})
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Resolve names", Status: "done", Position: 2, Total: 2})
	if strings.Contains(out.String(), "[DONE]") {
		t.Fatalf("an outcome was written ahead of a step still running before it: %q", out.String())
	}
	presenter.finish()
	if !strings.HasSuffix(out.String(), "  [DONE]     [2/2] Resolve names\n") {
		t.Fatalf("closing the stream dropped a held outcome: %q", out.String())
	}
}

// JSON mode writes exactly one document, so nothing an invocation reports
// while its work runs reaches standard output there: no row, no log location
// and no finishing line. Text mode names the log location as its own field.
func TestJSONModeProgressWritesNothing(t *testing.T) {
	ctx := context.Background()
	const location = "/var/log/bootwright/contexts/lab/runs/run-000003.output"
	var out bytes.Buffer
	silent := NewInvocationProgress(&out, func() int { return 80 }, true)
	silent.ReportLogLocation(ctx, lifecycle.LogLocation{Path: location})
	silent.ReportProgress(ctx, lifecycle.ProgressEvent{Block: "artifact-server-lab", Description: "serve artifacts", Status: "running", Position: 1, Total: 1})
	silent.Finish()
	if out.Len() != 0 {
		t.Fatalf("JSON-mode progress wrote %q", out.String())
	}
	text := NewInvocationProgress(&out, nil, false)
	text.ReportLogLocation(ctx, lifecycle.LogLocation{Path: location})
	text.Finish()
	if want := "  Logs  " + location + "\n"; out.String() != want {
		t.Fatalf("text-mode progress = %q, want %q", out.String(), want)
	}
}

func TestDeferredWidthDeclinesTerminalRedraw(t *testing.T) {
	presenter, clock, out := newTestProgress()
	presenter.columns = func() int { return 0 }
	ctx := context.Background()
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Controller setup", Status: "running"})
	clock.advance(2 * progressHeartbeat)
	if strings.Count(out.String(), "last update") != 2 {
		t.Fatalf("heartbeat rows = %q", out.String())
	}
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Controller setup", Detail: "one step", Status: "running", Nested: true})
	clock.advance(progressHeartbeat)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Controller setup", Status: "changed"})
	presenter.finish()
	if strings.ContainsAny(out.String(), "\r\x1b") || !strings.HasSuffix(out.String(), "\n") {
		t.Fatalf("non-terminal got cursor controls: %q", out.String())
	}
}

// An echoed key moves the cursor below the drawn block, so the next redraw
// stops one row short and leaves the block's first line behind.
func TestTerminalProgressHoldsInputEchoWhileRowsAreDrawn(t *testing.T) {
	holds, releases := 0, 0
	hold := func() func() {
		holds++
		return func() { releases++ }
	}
	clock := newManualClock()
	var out bytes.Buffer
	presenter := &progressPresenter{out: WithPresentation(&out, PresentationOptions{Color: "never", HoldInputEcho: hold}), clock: clock.clock(), columns: fixedColumns(80)}
	ctx := context.Background()
	assertHeld := func(wantHolds, wantReleases int) {
		t.Helper()
		if holds != wantHolds || releases != wantReleases {
			t.Fatalf("holds = %d, releases = %d, want %d and %d", holds, releases, wantHolds, wantReleases)
		}
	}
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "running", Position: 1, Total: 2})
	clock.advance(3 * time.Second)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Resolve names", Status: "running", Position: 2, Total: 2})
	assertHeld(1, 0)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Resolve names", Status: "done", Position: 2, Total: 2})
	assertHeld(1, 0)
	presenter.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "done", Position: 1, Total: 2})
	assertHeld(1, 0)
	presenter.report(ctx, progressEvent{Heading: "Checks", Label: "Read power", Status: "running"})
	assertHeld(2, 1)
	presenter.finish()
	assertHeld(2, 2)

	appended := &progressPresenter{out: WithPresentation(&out, PresentationOptions{Color: "never", HoldInputEcho: hold}), clock: clock.clock()}
	appended.report(ctx, progressEvent{Heading: "Progress", Label: "Serve artifacts", Status: "running"})
	appended.finish()
	assertHeld(2, 2)
}

func TestOperationProgressRetainsFullNativeToolLocation(t *testing.T) {
	progress, clock, out := newTestTerminalProgress(48)
	ctx := context.Background()
	progress.report(ctx, progressEvent{Heading: "Progress", Label: "Build agent image", Status: "running"})
	const location = "OpenShift installer log on the controller: /var/lib/bootwright-hosted/lab/clusters/demo/.openshift_install.log"
	progress.toolLog(location)
	progress.toolLog(location)
	progress.withPrompt(func() {
		progress.toolLog("another tool log on the controller")
		if strings.Contains(out.String(), "another tool") {
			t.Fatal("the notice interrupted a prompt")
		}
	})
	clock.advance(11 * time.Second)
	progress.report(ctx, progressEvent{Heading: "Progress", Label: "Build agent image", Status: "done"})
	if strings.Count(out.String(), location) != 1 ||
		!strings.Contains(out.String(), "another tool log on the controller") ||
		!strings.Contains(out.String(), "[DONE]") {
		t.Fatalf("locations or progress were lost: %q", out.String())
	}
}

func TestToolLogNoticeDoesNotHideTheRunningInstallerPhase(t *testing.T) {
	var out bytes.Buffer
	p := NewLifecycleProgressPresenter(&out, nil)
	defer p.Finish()
	p.ReportProgress(context.Background(), lifecycle.ProgressEvent{
		Block: "install", Description: "install the cluster", Group: "wait-install", Detail: "wait for cluster installation",
		Status: "running", Declared: 4, Bytes: lifecycle.ByteProgress{ToolLog: "/private/.openshift_install.log"},
	})
	if got := out.String(); !strings.Contains(got, "Tool log  /private/.openshift_install.log") ||
		!strings.Contains(got, "wait for cluster installation") {
		t.Fatalf("tool log or running phase missing: %q", got)
	}
}

func TestTerminalProgressKeepsTheMeterAtTheBottomThroughResize(t *testing.T) {
	ctx := context.Background()
	var out bytes.Buffer
	clock := newManualClock()
	screen := terminalPlayback{}
	height := 6
	screen.resize(height)
	output := WithPresentation(&out, PresentationOptions{Color: "never", Rows: func() int { return height }})
	plan, reporter := NewLifecyclePresenters(output, fixedColumns(80), false)
	presenter := reporter.(*LifecycleProgressPresenter)
	presenter.progress.clock = clock.clock()
	if err := plan.PresentLifecyclePlan(ctx, lifecycle.PlanResult{Verb: "destroy", Steps: []lifecycle.PlanStep{
		{ID: "one", Description: "First", State: "pending"},
		{ID: "two", Description: "Second", State: "pending"},
		{ID: "three", Description: "Third", State: "done"},
		{ID: "four", Description: "Fourth", State: "pending"},
		{ID: "five", Description: "Fifth", State: "pending"},
		{ID: "six", Description: "Sixth", State: "pending"},
		{ID: "seven", Description: "Seventh", State: "pending"},
		{ID: "eight", Description: "Eighth", State: "pending"},
	}}); err != nil {
		t.Fatal(err)
	}
	render := func() string {
		update := out.String()
		screen.write(update)
		out.Reset()
		return update
	}
	report := func(id, status string, position int) {
		reporter.ReportProgress(ctx, lifecycle.ProgressEvent{Block: id, Status: status, Position: position, Total: 8})
	}
	assertFooter := func() {
		t.Helper()
		if footer := screen.lines[height-1]; !strings.Contains(footer, "1/8 steps done") {
			t.Fatalf("meter is missing from bottom row %d: %q", height, screen.lines)
		}
	}
	report("eight", "running", 8)
	report("four", "failed", 4)
	render()
	assertFooter()
	visible := strings.Join(screen.lines, "\n")
	if failed, active := strings.Index(visible, "[4/8] Fourth"), strings.Index(visible, "[8/8] Eighth"); failed < 0 || active <= failed || !strings.Contains(visible, "4 more steps") {
		t.Fatalf("short terminal hid or reordered relevant steps: %q", screen.lines)
	}
	report("eight", "running", 8)
	if out.Len() != 0 {
		t.Fatalf("an identical event repainted the frame: %q", out.String())
	}
	clock.advance(time.Second)
	if update := render(); strings.Contains(update, clearProgressArea) || strings.Contains(update, "Fourth") || strings.Contains(update, "steps done") {
		t.Fatalf("an elapsed update repainted stable rows: %q", update)
	}
	for _, rows := range []int{3, 12} {
		height = rows
		screen.resize(height)
		clock.advance(time.Second)
		render()
		assertFooter()
	}
	reporter.Finish()
	if err := (&display{}).writeTo(output); err != nil {
		t.Fatal(err)
	}
	var result display
	result.headline("", "Destroy result")
	if err := result.writeTo(output); err != nil {
		t.Fatal(err)
	}
	render()
	transcript := strings.Join(append(screen.history, screen.lines...), "\n")
	if !strings.Contains(transcript, "Third") || !strings.Contains(transcript, "Seventh") ||
		!strings.Contains(transcript, "steps done\n\n  Destroy result") {
		t.Fatalf("terminal finish lost the transcript or its separator: %q", transcript)
	}
}

func TestARunningStepShowsTimeSinceItsLastUpdate(t *testing.T) {
	for _, test := range []struct {
		name  string
		build func() (*progressPresenter, *manualClock, *bytes.Buffer)
	}{
		{"append", newTestProgress},
		{"redraw", func() (*progressPresenter, *manualClock, *bytes.Buffer) { return newTestTerminalProgress(140) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			presenter, clock, out := test.build()
			update := progressEvent{Label: "Reconcile", Status: "running", Position: 1, Total: 1}
			presenter.report(t.Context(), update)
			clock.moment = clock.moment.Add(38 * time.Minute)
			update.Detail, update.Nested = "reading the stored result", true
			presenter.report(t.Context(), update)
			clock.advance(2 * time.Minute)
			if !strings.Contains(out.String(), "running 40m, last update 2m ago") {
				t.Fatal("the heartbeat did not measure from the nested update")
			}
			clock.advance(10 * time.Minute)
			if !strings.Contains(out.String(), "running 50m, no update for 12m") {
				t.Fatal("the heartbeat did not identify a prolonged silence")
			}
			presenter.finish()
		})
	}
}

func TestTheFirstInterruptWritesOneNotice(t *testing.T) {
	for _, ownTerminal := range []bool{true, false} {
		var out, notices bytes.Buffer
		reporter := NewInvocationProgress(&out, fixedColumns(100), false)
		ctx, cancel := context.WithCancel(t.Context())
		reporter.ReportProgress(ctx, lifecycle.ProgressEvent{Block: "one", Description: "First", Status: "running", Position: 1, Total: 2})
		reporter.ReportProgress(ctx, lifecycle.ProgressEvent{Block: "two", Description: "Second", Status: "running", Position: 2, Total: 2})
		cancel()
		reporter.Interrupting(&notices, ownTerminal, !ownTerminal)
		reporter.Interrupting(&notices, ownTerminal, !ownTerminal)
		reporter.Finish()
		want := "A second Ctrl-C is passed to sudo."
		if ownTerminal {
			want = "Press Ctrl-C again to exit now."
		}
		if strings.Count(notices.String(), "\n") != 1 || !strings.Contains(notices.String(), "Stopping 2 running steps") ||
			!strings.Contains(notices.String(), want) {
			t.Fatalf("interrupt notice = %q", notices.String())
		}
	}
	var quiet, quietNotice bytes.Buffer
	quietProgress := NewInvocationProgress(WithPresentation(&quiet, PresentationOptions{Progress: "never"}), nil, false)
	quietProgress.ReportProgress(t.Context(), lifecycle.ProgressEvent{Block: "one", Description: "First", Status: "running"})
	quietProgress.Interrupting(&quietNotice, false, false)
	if quiet.Len() != 0 || !strings.Contains(quietNotice.String(), "Stopping active work") || strings.Contains(quietNotice.String(), "0 running steps") {
		t.Fatalf("quiet interrupt printed progress %q or a misleading notice %q", quiet.String(), quietNotice.String())
	}
	var notices bytes.Buffer
	NewInvocationProgress(&notices, nil, true).Interrupting(&notices, true, false)
	if notices.Len() != 0 {
		t.Fatalf("structured output had a notice: %q", notices.String())
	}
}

func TestInterruptedProgressDiscardsQueuedAndLateOutput(t *testing.T) {
	presenter, _, out := newTestProgress()
	presenter.prompting = true
	presenter.report(t.Context(), progressEvent{Heading: "Delayed checks", Label: "Delayed row", Status: "running"})
	presenter.toolLog("pending-tool-output")
	var notice bytes.Buffer
	presenter.interrupting(&notice, false, false)
	before := out.String()
	presenter.resumeAfterPrompt()
	presenter.toolLog("late-tool-output")
	presenter.fields(field{Label: "Logs", Value: "late-log-output"})
	if out.String() != before || !strings.Contains(notice.String(), "Cancellation continues") {
		t.Fatalf("notice %q was followed by progress %q", notice.String(), strings.TrimPrefix(out.String(), before))
	}
}

func TestProgressFieldsWrapAtTheirValueColumn(t *testing.T) {
	presenter, _, out := newTestTerminalProgress(36)
	presenter.fields(
		field{Label: "Message", Value: "one two three four five six seven"},
		field{Label: "Follow", Value: "bootwright logs --context sample --follow", Tone: "command"},
		field{Label: "Logs", Value: "/example of a long local location/logs", Tone: "path"},
	)
	want := "  Message  one two three four five\n" +
		"           six seven\n" +
		"  Follow   bootwright logs --context sample --follow\n" +
		"  Logs     /example of a long local location/logs\n"
	if !strings.HasSuffix(out.String(), want) {
		t.Fatalf("progress fields = %q, want suffix %q", out.String(), want)
	}
}
