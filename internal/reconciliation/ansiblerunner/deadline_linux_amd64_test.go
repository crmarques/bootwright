//go:build linux && amd64

package ansiblerunner

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A run is bounded by the deadline its request states, which its capability
// derived from the waits that request froze. A deadline shorter than the
// default ends a run that is still going. One longer than the default holds,
// past six hours too, since no ceiling is shared by every request, and a
// request that states none keeps the default. A fixed two-hour deadline killed
// an installation whose budgets alone outlast it, and a six-hour ceiling one
// whose nodes need more rounds (B926).
func TestARunIsBoundedByItsRequestsDeadline(t *testing.T) {
	t.Parallel()
	t.Run("a shorter deadline ends the run", func(t *testing.T) {
		t.Parallel()
		runner := Runner{
			stager: newDirStager(t),
			drain:  200 * time.Millisecond,
			command: func(string, ...string) *exec.Cmd {
				return exec.Command(os.Args[0], "-test.run=^TestLifecycleAdapterChild$", "--", "lifecycle-child-running")
			},
		}
		request := lifecycle.RunRequest{
			Context: "lab", Launch: testLaunch,
			Output:   io.Discard,
			Deadline: 300 * time.Millisecond,
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		started := time.Now()
		_, err := runner.execute(ctx, t.TempDir(), t.TempDir(), nil, stagedAutomation{path: t.TempDir()}, "apply.yml", request)
		if elapsed := time.Since(started); ctx.Err() != nil || elapsed > 5*time.Second || !strings.Contains(firstMessage(err), "reached its deadline of 300ms") {
			t.Fatalf("a run whose request states %s ended after %s with %v", request.Deadline, elapsed, err)
		}
	})
	for _, test := range []struct {
		name            string
		requested, want time.Duration
	}{
		{"none keeps the default", 0, invocationTimeout},
		{"a longer deadline holds", invocationTimeout + time.Hour, invocationTimeout + time.Hour},
		{"an eight-hour deadline holds", 8 * time.Hour, 8 * time.Hour},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			// The adapter reports one group and then waits on its authorization
			// channel, so the run is going when its deadline is read and ends
			// only when the test cancels it.
			runner := Runner{
				stager: newDirStager(t),
				drain:  200 * time.Millisecond,
				command: func(string, ...string) *exec.Cmd {
					return exec.Command("/bin/sh", "-c", provenOnStop+`printf '{"ack":"0123456789abcdef","phase":"loaded"}\n' >&3; read -r reply <&4; `+
						`printf '{"group":"wait","phase":"group","status":"running"}\n' >&3; read -r reply <&4`)
				},
			}
			// A deadline of the test's own would be the earlier one the run
			// inherits, so a timer stands in for it.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			defer time.AfterFunc(10*time.Second, cancel).Stop()
			var observed time.Time
			var bounded bool
			request := lifecycle.RunRequest{
				Context: "lab", Launch: testLaunch,
				Output:   io.Discard,
				Deadline: test.requested,
				Progress: func(run context.Context, _, _ string, _ lifecycle.ByteProgress) {
					observed, bounded = run.Deadline()
					cancel()
				},
			}
			started := time.Now()
			_, err := runner.execute(ctx, t.TempDir(), t.TempDir(), nil, stagedAutomation{path: t.TempDir()}, "apply.yml", request)
			if !errors.Is(err, context.Canceled) || !bounded {
				t.Fatalf("the run ended with %v before its deadline was read (bounded %v)", err, bounded)
			}
			// The runner set the deadline after the test started and before it
			// ended, so it lies exactly want after some moment in between.
			if observed.Sub(started) < test.want || time.Until(observed) > test.want {
				t.Fatalf("a request stating %s ran under a deadline %s away, want %s",
					test.requested, observed.Sub(started).Round(time.Second), test.want)
			}
		})
	}
}

func firstMessage(err error) string {
	if reported := diagnostics.Of(err); len(reported) != 0 {
		return reported[0].Message
	}
	return ""
}
