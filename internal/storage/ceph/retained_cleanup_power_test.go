package ceph

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A kept-root host cleanup that fails or answers unknown after it powered its Machine on powers that Machine off again, under a
// context an interrupt does not cancel, but only when it proved the Machine off before; a Machine it found running or whose
// power it could not read stays as it was.
func TestAFailedKeptRootCleanupStopsOnlyTheMachineItFoundOff(t *testing.T) {
	t.Parallel()
	failures := map[string]func(*lifecycle.Execution, *recordingRunner, context.CancelFunc){
		"power-on lost": func(e *lifecycle.Execution, _ *recordingRunner, _ context.CancelFunc) {
			power := e.PowerMachine
			e.PowerMachine = func(ctx context.Context, machine string, on bool) error {
				err := power(ctx, machine, on)
				if on {
					return errors.New("the power-on lost its answer")
				}
				return err
			}
		},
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
		for _, found := range []string{"off", "running", "unread"} {
			t.Run(name+"/"+found, func(t *testing.T) {
				t.Parallel()
				e, r, runner, capability := waivedHostExecution(t)
				host, _ := r.target()
				e.Relaxations = map[string][]string{host.Machine: {lifecycle.EraseRetain}}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var power []bool
				live := true
				e.PowerMachine = func(ctx context.Context, machine string, on bool) error {
					if machine != host.Machine {
						t.Fatalf("the cleanup powered Machine/%s", machine)
					}
					if !on {
						_, bounded := ctx.Deadline()
						live = ctx.Err() == nil && bounded
					}
					power = append(power, on)
					return nil
				}
				e.PrepareRemoval = func(_ context.Context, data json.RawMessage) error {
					e.RemovalPreparations = append(e.RemovalPreparations, data)
					return nil
				}
				e.MachineStopped = func(context.Context, string) (bool, error) {
					switch found {
					case "off":
						return len(power) == 0 || !power[len(power)-1], nil
					case "running":
						return false, nil
					}
					return false, errors.New("the power reading failed")
				}
				fail(&e, runner, cancel)
				result, err := capability.Destroy(ctx, e)
				if err == nil || result.Outcome == reconciliation.OutcomeChanged {
					t.Fatalf("the failing cleanup ended %+v (%v)", result, err)
				}
				want := []bool{true}
				if found == "off" {
					want = []bool{true, false}
				}
				if !slices.Equal(power, want) {
					t.Fatalf("the cleanup that found its Machine %s powered %v, want %v", found, power, want)
				}
				if found == "off" && !live {
					t.Fatal("the corrective power-off ran under a cancelled or unbounded context")
				}
			})
		}
	}
}
