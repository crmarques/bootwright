package ceph

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A kept-root host cleanup that fails or answers unknown returns that outcome with no receipt, and has no power call to make: the
// engine's session returns the Machine to its found power.
func TestAFailedKeptRootCleanupRecordsNoReceiptAndMakesNoPowerCall(t *testing.T) {
	t.Parallel()
	failures := map[string]func(*lifecycle.Execution, *recordingRunner, context.CancelFunc){
		"run refused": func(_ *lifecycle.Execution, runner *recordingRunner, _ context.CancelFunc) {
			runner.fail = func(context.Context) error { return errors.New("the cleanup refused") }
		},
		"interrupted": func(_ *lifecycle.Execution, runner *recordingRunner, cancel context.CancelFunc) {
			runner.fail = func(ctx context.Context) error {
				cancel()
				return ctx.Err()
			}
		},
		"unsettled": func(_ *lifecycle.Execution, runner *recordingRunner, _ context.CancelFunc) {
			runner.result.Outcome = reconciliation.OutcomeUnknown
		},
		"no native receipt": func(_ *lifecycle.Execution, runner *recordingRunner, _ context.CancelFunc) {
			runner.result.Evidence = json.RawMessage(`{}`)
		},
		"receipt custody lost": func(e *lifecycle.Execution, _ *recordingRunner, _ context.CancelFunc) {
			e.PrepareRemoval = func(context.Context, json.RawMessage) error { return errors.New("the receipt was not kept") }
		},
	}
	for name, fail := range failures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, r, runner, capability := waivedHostExecution(t)
			host, _ := r.target()
			e.Relaxations = map[string][]string{host.Machine: {lifecycle.EraseRetain}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e.PrepareRemoval = func(_ context.Context, data json.RawMessage) error {
				e.RemovalPreparations = append(e.RemovalPreparations, data)
				return nil
			}
			fail(&e, runner, cancel)
			result, err := capability.Destroy(ctx, e)
			if err == nil || result.Outcome == reconciliation.OutcomeChanged || len(result.Evidence) != 0 {
				t.Fatalf("the failing cleanup ended %+v (%v)", result, err)
			}
			if len(e.RemovalPreparations) != 0 {
				t.Fatalf("the failing cleanup recorded %d receipts", len(e.RemovalPreparations))
			}
		})
	}
}
