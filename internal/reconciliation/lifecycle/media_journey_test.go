package lifecycle_test

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A removal froze the installer media of an apply cut short as possibly left
// on the BMC; once the records hold that apply as completed, which proves the
// media gone, its continuation refuses before any effect.
func TestARecordedMediaAnswerThatMovedRefuses(t *testing.T) {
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
	block, _ := journey.FrozenPlan(t).Block(installation.BlockID("rhel-01"))
	kept := 0
	for _, effect := range block.Inverse.Effects {
		if strings.Contains(effect.Object, "installer image of Machine/rhel-01") && effect.Disposition.Kind != reconciliation.DispositionAbsent {
			kept++
		}
	}
	if kept == 0 || block.Inverse.Recorded == nil || len(block.Inverse.Recorded.Absent) != 1 {
		t.Fatalf("the removal froze %+v and %v, want the media possibly left", block.Inverse.Recorded, block.Inverse.Effects)
	}
	registered := journey.Operation(t)
	runner.took()
	runner.lose = false
	journey.Settled(t, applied.ID, installation.BlockID("rhel-01"))
	holdInstallationSecrets(journey, runner.request)
	_, err := journey.Service.Destroy(context.Background(), destroy)
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != "destroy.inverse-moved" || !strings.Contains(reported[0].Message, installation.BlockID("rhel-01")) ||
		!strings.Contains(reported[0].Message, "installer image of Machine/rhel-01") || !strings.Contains(reported[0].Remediation, registered.ID) {
		t.Fatalf("the continuation over moved media = %+v (%v)", reported, err)
	}
	if runs := runner.took(); len(runs) != 0 || len(machines.removed) != 0 {
		t.Fatalf("the refused continuation ran %v and removed %v", runs, machines.removed)
	}
	if after := journey.Operation(t); after.ID != registered.ID || after.State != registered.State {
		t.Fatalf("the refusal changed the removal from %+v to %+v", registered, after)
	}
}
