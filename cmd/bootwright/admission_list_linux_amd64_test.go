//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type recordedRow struct {
	id      string
	calls   *[]string
	plan    *reconciliation.Plan
	started *[]reconciliation.Block
}

func (r recordedRow) Admit(_ context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	if !request.DryRun {
		*r.calls = append(*r.calls, r.id+" outside a dry run")
	}
	*r.calls = append(*r.calls, r.id)
	*r.plan, *r.started = request.Plan, request.Starting
	return nil, nil
}

// For every example, the dry run of a fresh apply runs the production list's
// invocation rows in order, each one whose guard names a starting block, and
// lists exactly the attempt rows whose guard names one as deferred, after the
// invocation rows before them. Apply runs the same function before
// registration (TestTheDryRunRunsTheInvocationRowsApplyRunsBeforeRegistration).
func TestEveryExampleDryRunRunsTheProductionAdmissionListInOrder(t *testing.T) {
	t.Parallel()
	for name := range exampleDirectories(t) {
		if name == refusedExample {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, deps := productionSourcesWiring(t, name, name, exampleDirectory(t, name))
			compiler := wireCompiler()
			secrets := wireSecrets(deps, compiler)
			capabilities, options := lifecycleComposition(deps.Lifecycle, deps.Controller, secrets.binder)
			production := lifecycleAdmissions(deps.Controller, deps.Lifecycle.Capacity, deps.Lifecycle.ControllerCheck, deps.Lifecycle.VIPProbe)
			var calls []string
			var plan reconciliation.Plan
			var starting []reconciliation.Block
			options.Admissions = nil
			for _, admission := range production {
				admission.Check = recordedRow{id: admission.ID, calls: &calls, plan: &plan, started: &starting}
				options.Admissions = append(options.Admissions, admission)
			}
			service := lifecycle.New(deps.Lifecycle.Workspace, compiler, secrets.binder, deps.Lifecycle.Host, automationDigest{}, deps.Lifecycle.Guard, capabilities, options)
			result, err := service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: name, Verb: reconciliation.Apply})
			if err != nil || len(plan.Blocks) == 0 {
				t.Fatalf("the preview refuses before its checks: %v", refusalCodes(err))
			}
			var want, rows []string
			for _, admission := range production {
				guarded := admission.Guard == nil || slices.ContainsFunc(starting, func(block reconciliation.Block) bool { return admission.Guard(plan, block) })
				if !guarded {
					continue
				}
				if admission.Point == lifecycle.AdmitAttempt {
					want = append(want, admission.ID+"=deferred")
					continue
				}
				want = append(want, admission.ID)
			}
			for _, check := range result.Checks {
				if check.Status == lifecycle.CheckDeferred {
					rows = append(rows, check.ID+"=deferred")
				}
			}
			got := slices.DeleteFunc(slices.Clone(want), func(id string) bool { return strings.HasSuffix(id, "=deferred") })
			if !slices.Equal(calls, got) {
				t.Fatalf("the dry run ran %v, want %v", calls, got)
			}
			deferred := slices.DeleteFunc(slices.Clone(want), func(id string) bool { return !strings.HasSuffix(id, "=deferred") })
			if !slices.Equal(rows, deferred) {
				t.Fatalf("the dry run lists %v deferred, want %v", rows, deferred)
			}
			t.Logf("rows %v", want)
		})
	}
}
