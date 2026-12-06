//go:build linux && amd64

package main

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// previewOrderCorpus are the walked inputs whose destroy has stop steps and
// removal phases.
var previewOrderCorpus = []string{"lab-kubevirt-nested", "physical-tiebreaker-signon", "lab-rhel+firewall"}

// walkStartsInPreviewOrder names each step a destroy started before every step
// its preview shows it after was done, adding each step it saw done to done.
func walkStartsInPreviewOrder(planned *lifecycle.PlanResult, log []walkEntry, done map[string]bool) []string {
	steps := map[string]lifecycle.PlanStep{}
	for _, step := range planned.Steps {
		steps[step.ID] = step
	}
	var failures []string
	for _, entry := range log {
		event := entry.progress
		if event == nil || event.Phase == lifecycle.CheckPhase {
			continue
		}
		step, shown := steps[event.Block]
		switch {
		case !shown:
		case event.Status == string(reconciliation.BlockDone):
			done[step.ID] = true
		case event.Status == "running" && event.Group == "":
			for _, after := range step.After {
				if before := planned.Steps[after-1].ID; !done[before] {
					failures = append(failures, step.ID+" started before "+before+", which its preview shows it after, was done")
				}
			}
		}
	}
	return failures
}

// The order a destroy runs its steps in is the order its preview shows, on a
// whole run and on the continuations of a removal whose reply is lost, an
// unknown outcome, at the first step after a stop step and again at half its steps:
// no step starts before every step the preview of that run shows it after is
// done, and every step ends done.
func TestThePreviewOrderIsTheRunOrder(t *testing.T) {
	t.Parallel()
	for _, input := range previewOrderCorpus {
		t.Run(input, func(t *testing.T) {
			t.Parallel()
			walkSkip(t, input)
			engine := walkOf(t, input)
			engine.applyWhole()
			planned, _ := engine.previewDestroy()
			engine.stopMachines(planned.PowerOff)
			afterGate := slices.IndexFunc(planned.Steps, func(step lifecycle.PlanStep) bool {
				return slices.ContainsFunc(step.After, func(at int) bool { return planned.Steps[at-1].Kind == reconciliation.StopGateKind })
			})
			if afterGate < 0 {
				t.Fatalf("%s: the destroy preview shows no step after a stop step", input)
			}
			done, finished := map[string]bool{}, false
			for _, interrupt := range []string{planned.Steps[afterGate].ID, planned.Steps[len(planned.Steps)/2].ID, ""} {
				if finished {
					break
				}
				pending := interrupt
				engine.runner.mutex.Lock()
				engine.runner.fault = func(request lifecycle.RunRequest) (lifecycle.RunResult, error, bool) {
					if pending == "" || request.Block != pending || request.Operation != "destroy" {
						return lifecycle.RunResult{}, nil, false
					}
					pending = ""
					if _, err := engine.runner.respond(request); err != nil {
						return lifecycle.RunResult{}, err, true
					}
					return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnknown}, nil, true
				}
				engine.runner.mutex.Unlock()
				current := planned
				if len(done) != 0 {
					current, _ = engine.previewDestroy()
				}
				result, log, err := engine.destroyOnce(current)
				for _, failure := range walkStartsInPreviewOrder(current, log, done) {
					t.Errorf("%s: %s", input, failure)
				}
				finished = err == nil && result != nil && result.Receipt.State == string(reconciliation.OperationDone)
				if interrupt == "" && !finished {
					t.Fatalf("%s: the last continuation ends %+v: %+v", input, result, diagnostics.Of(err))
				}
				for _, step := range current.Steps {
					if finished && !done[step.ID] {
						t.Errorf("%s: the destroy never showed %s done", input, step.ID)
					}
				}
			}
		})
	}
}
