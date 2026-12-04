package lifecycle_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// laterProbe is a later build of the installation whose probe waits another
// time: the frozen wait, never this one, is what a continuation runs on.
type laterProbe struct {
	installation.Capability
	wait *int
}

func (c laterProbe) RecordedShape(block reconciliation.Block, records lifecycle.RemovalRecords) (reconciliation.Recorded, error) {
	shape, err := c.Capability.RecordedShape(block, records)
	if shape.Answer == reconciliation.RecordedProbe {
		shape.WaitSeconds = *c.wait
	}
	return shape, err
}

func frozenShapeOf(t *testing.T, journey *lifecycle.CapabilityJourney) reconciliation.Recorded {
	t.Helper()
	block, found := journey.FrozenPlan(t).Block(installation.BlockID("rhel-01"))
	if !found || block.Inverse == nil || block.Inverse.Recorded == nil {
		t.Fatalf("the removal froze no registration shape: %+v", block.Inverse)
	}
	return *block.Inverse.Recorded
}

// A removal froze skip because its apply recorded no marker proof; once the
// records hold that proof, its continuation refuses before any effect.
func TestARecordedRegistrationShapeThatMovedRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	journey, runner, machines := boundInstallation(t, "request-lab-rhel-registered.golden", true, "rhel-01")
	if _, err := journey.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}); err == nil {
		t.Fatal("an apply that failed before its marker proof completed")
	}
	applied := journey.Operation(t)
	setRunning(machines, false)
	holdInstallationSecrets(journey, runner.request)
	runner.took()
	runner.lose = true
	destroy := lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}
	if _, err := journey.Service.Destroy(context.Background(), destroy); err == nil {
		t.Fatal("a removal whose run was lost completed")
	}
	if shape := frozenShapeOf(t, journey); shape.Answer != reconciliation.RecordedSkip || len(shape.Absent) != 1 {
		t.Fatalf("the removal froze %+v, want skip with its consumer absent", shape)
	}
	registered := journey.Operation(t)
	runner.took()
	runner.lose = false
	marker, err := installation.MarkerFor(runner.request, journey.FrozenPlan(t).Blocks[slices.IndexFunc(journey.FrozenPlan(t).Blocks, func(block reconciliation.Block) bool {
		return block.ID == installation.BlockID("rhel-01")
	})].RequestDigest)
	if err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal(string(marker))
	journey.Prepared(t, applied.ID, installation.BlockID("rhel-01"), json.RawMessage(`{"marker":`+string(quoted)+`}`))
	holdInstallationSecrets(journey, runner.request)
	_, err = journey.Service.Destroy(context.Background(), destroy)
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != "destroy.inverse-moved" || !strings.Contains(reported[0].Message, installation.BlockID("rhel-01")) ||
		!strings.Contains(reported[0].Message, "answer skip") || !strings.Contains(reported[0].Message, "now answer guest") {
		t.Fatalf("the continuation over a moved shape = %+v (%v)", reported, err)
	}
	if runs := runner.took(); len(runs) != 0 || len(machines.removed) != 0 {
		t.Fatalf("the refused continuation ran %v and removed %v", runs, machines.removed)
	}
	if after := journey.Operation(t); after.ID != registered.ID || after.State != registered.State {
		t.Fatalf("the refusal changed the removal from %+v to %+v", registered, after)
	}
}

// A probe frozen with one wait keeps it when a later build waits another: the
// continuation rebuilds from the frozen answer, so it is not another build's
// removal, and its run is told the frozen wait.
func TestAFrozenProbeBudgetSurvivesAChangedConstant(t *testing.T) {
	t.Parallel()
	wait := 600
	journey, runner, machines := boundInstallationAs(t, "request-lab-rhel-subscription-source.golden", true, func(installed installation.Capability) lifecycle.Capability {
		return laterProbe{Capability: installed, wait: &wait}
	}, "rhel-01")
	if _, err := journey.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}); err == nil {
		t.Fatal("an apply that failed before its marker proof completed")
	}
	setRunning(machines, false)
	holdInstallationSecrets(journey, runner.request)
	runner.took()
	runner.failStop = true
	destroy := lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}
	if _, err := journey.Service.Destroy(context.Background(), destroy); err == nil {
		t.Fatal("a removal whose shutdown failed completed")
	}
	if shape := frozenShapeOf(t, journey); shape.Answer != reconciliation.RecordedProbe || shape.WaitSeconds != 600 {
		t.Fatalf("the removal froze %+v, want probe within 600 seconds", shape)
	}
	if runs := runner.took(); !slices.Equal(runs, []string{"destroy:stopped:probe:600"}) {
		t.Fatalf("the probe ran %v", runs)
	}
	wait, runner.failStop, runner.lose = 900, false, false
	holdInstallationSecrets(journey, runner.request)
	result, err := journey.Service.Destroy(context.Background(), destroy)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the continuation under a later wait = %+v, %+v (%v)", result, diagnostics.Of(err), err)
	}
	if shape := frozenShapeOf(t, journey); shape.WaitSeconds != 600 || !slices.Equal(machines.removed, []string{"rhel-01"}) {
		t.Fatalf("the continuation froze %+v and removed %v", shape, machines.removed)
	}
	for _, run := range runner.took() {
		if strings.HasPrefix(run, "destroy:") && !strings.HasSuffix(run, ":probe:600") {
			t.Fatalf("the continuation ran %q, want the frozen wait", run)
		}
	}
}

// A probe the guest answers unregisters its consumer and stops the Machine it
// booted; one the guest never answers ends as skip, its consumer kept as the
// plan froze it, and still stops the Machine. A probe that never answered
// before its shutdown was lost resumes only the shutdown.
func TestAProbeUnregistersOnlyAnAnsweringGuestAndStopsTheMachineItBooted(t *testing.T) {
	t.Parallel()
	for name, silent := range map[string]bool{"answers": false, "silent": true} {
		t.Run(name, func(t *testing.T) {
			journey, runner, machines := boundInstallation(t, "request-lab-rhel-subscription-source.golden", true, "rhel-01")
			if _, err := journey.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}); err == nil {
				t.Fatal("an apply that failed before its marker proof completed")
			}
			setRunning(machines, false)
			holdInstallationSecrets(journey, runner.request)
			runner.took()
			runner.silent, runner.failStop = silent, true
			destroy := lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}
			if _, err := journey.Service.Destroy(context.Background(), destroy); err == nil {
				t.Fatal("a probe whose shutdown failed completed")
			}
			plan := journey.FrozenPlan(t)
			block, _ := plan.Block(installation.BlockID("rhel-01"))
			kept := slices.ContainsFunc(block.Inverse.Effects, func(effect reconciliation.LocatedEffect) bool {
				return strings.HasPrefix(effect.Location, "external/") && effect.Disposition.Reason == reconciliation.RetainedUnprovedOwner
			})
			if !kept {
				t.Fatalf("the probe froze %v, want its consumer kept until the guest answers", block.Inverse.Effects)
			}
			runner.took()
			runner.failStop = false
			holdInstallationSecrets(journey, runner.request)
			result, err := journey.Service.Destroy(context.Background(), destroy)
			if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || !slices.Equal(machines.removed, []string{"rhel-01"}) {
				t.Fatalf("the resumed shutdown = %+v, %+v (%v), removed %v", result, diagnostics.Of(err), err, machines.removed)
			}
			if runs := runner.took(); len(runs) != 0 {
				t.Fatalf("the resumed shutdown ran %v, want only the stop of the receipt it saved", runs)
			}
		})
	}
}

// A probe that booted an Off Machine and whose unregistration the subscription
// service refused stops that Machine again before the destroy reports the
// refusal, so a failed removal leaves no guest it started running; the repeat
// probes it again and completes.
func TestAFailedProbeStopsTheMachineItBootedAndReportsTheFailure(t *testing.T) {
	t.Parallel()
	journey, runner, machines := boundInstallation(t, "request-lab-rhel-subscription-source.golden", true, "rhel-01")
	if _, err := journey.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}); err == nil {
		t.Fatal("an apply that failed before its marker proof completed")
	}
	setRunning(machines, false)
	holdInstallationSecrets(journey, runner.request)
	runner.took()
	runner.refuse = true
	destroy := lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}
	_, err := journey.Service.Destroy(context.Background(), destroy)
	if reported := diagnostics.Of(err); !slices.ContainsFunc(reported, func(reported diagnostics.Diagnostic) bool {
		return reported.Code == "install.service-unavailable" && strings.Contains(reported.Message, "did not complete the removal of the subscription consumer")
	}) {
		t.Fatalf("the refused probe = %+v (%v), want the unregistration refusal", reported, err)
	}
	if runs := runner.took(); !slices.Equal(runs, []string{"destroy:stopped:probe:600"}) {
		t.Fatalf("the probe ran %v", runs)
	}
	machines.mutex.Lock()
	running, removed := machines.running, slices.Clone(machines.removed)
	machines.mutex.Unlock()
	if running || len(removed) != 0 {
		t.Fatalf("the refused probe left the Machine running %v and removed %v", running, removed)
	}
	runner.refuse = false
	holdInstallationSecrets(journey, runner.request)
	result, err := journey.Service.Destroy(context.Background(), destroy)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || !slices.Equal(machines.removed, []string{"rhel-01"}) {
		t.Fatalf("the repeated probe = %+v, %+v (%v), removed %v", result, diagnostics.Of(err), err, machines.removed)
	}
	if runs := runner.took(); !slices.Contains(runs, "destroy:stopped:probe:600") {
		t.Fatalf("the repeated probe ran %v, want the probe again", runs)
	}
}
