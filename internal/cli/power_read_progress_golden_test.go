package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/machine/inventory"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A power reading waits on every controller one host reaches, so each host is
// one check under Checks, its role's groups are sub-steps, the heartbeat
// repeats it while the controllers are silent, and it closes OK with how many
// Machines it read. A reading keeps no log, so no Logs field precedes it.
func TestPowerReadProgressPastTheHeartbeatGolden(t *testing.T) {
	clock := newManualClock()
	var out bytes.Buffer
	presenter := &LifecycleProgressPresenter{progress: progressPresenter{out: &out, clock: clock.clock()}}
	ctx := context.Background()
	event := func(group, detail, status string) lifecycle.ProgressEvent {
		return lifecycle.ProgressEvent{Phase: lifecycle.CheckPhase, Block: "power-read",
			Description: "Read the power state through Machine/hypervisor", Group: group, Detail: detail,
			Status: status, Position: 1, Total: 1}
	}
	presenter.ReportProgress(ctx, event("", "", "running"))
	presenter.ReportProgress(ctx, event("read-state", "read-state", "running"))
	clock.advance(25 * time.Second)
	presenter.ReportProgress(ctx, event("read-state", "read-state", "ok"))
	presenter.ReportProgress(ctx, event("", "2 of 2 machines read", "ok"))
	presenter.Finish()
	text := out.String()
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if !strings.Contains(text, "Checks\n") || strings.Contains(text, "Progress\n") || strings.Contains(text, "Logs") ||
		!strings.Contains(text, "[RUNNING]  [1/1] Read the power state through Machine/hypervisor: read-state  running ") ||
		!strings.HasPrefix(lines[len(lines)-1], "  [OK]") {
		t.Fatalf("a reading past the heartbeat rendered\n%s", text)
	}
	matchesTextGolden(t, "progress-machine-list-power", out.Bytes())
}

func TestPowerReadSeparatesChecksFromTheMachineTable(t *testing.T) {
	ctx := context.Background()
	var stdout, stderr bytes.Buffer
	out := WithPresentation(&stdout, PresentationOptions{Color: "never"})
	progress := NewLifecycleProgressPresenter(out, nil)
	record := &dispatchRecord{result: commandResult{machines: &inventory.ListResult{
		Context: "example", PowerRead: true,
		Machines: []inventory.MachineRow{{Name: "sample", Declared: true, Lifecycle: "provided", Power: "on"}},
	}}}
	record.afterCall = func() {
		progress.ReportProgress(ctx, lifecycle.ProgressEvent{
			Phase: lifecycle.CheckPhase, Block: "power-read", Status: "ok",
			Description: "Read the power state", Position: 1, Total: 1,
		})
	}
	runner := New(Config{Out: out, ErrOut: &stderr, FinishProgress: progress.Finish, Services: dispatchSpies(record)})
	if code := runner.Run(ctx, []string{"machine", "list", "--context", "example", "--power-status"}); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	text := stdout.String()
	if !strings.HasPrefix(text, "  Checks\n") ||
		!strings.Contains(text, "Read the power state\n\n") ||
		strings.Contains(text, "\n\n\n") ||
		!strings.Contains(text, "POWER") {
		t.Fatalf("checks and the machine table are not separate sections: %q", text)
	}
}
