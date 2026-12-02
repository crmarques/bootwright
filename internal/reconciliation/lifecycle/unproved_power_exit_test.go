package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const purgeExit = "bootwright context delete --name lab --purge --allow-orphans, which abandons every effect this context owns"

// A refused entry check repeats the command it refused with the tokens its
// plan requires, and tells a live Machine's operator to stop it, never an
// unproved one's: that remedy names the access to restore and the deletion
// left if the Machine never answers again.
func TestTheStartPowerRemedyRepeatsTheRefusedCommandAndNamesTheDeletionExit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	machine := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Quiescent}
	h.service.capabilities = claimResolver{bindings[0]: machine, bindings[1]: claimingCapability("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	completeApply(t, h)
	machine.consumes = map[string][]string{"machine-first-v1-node-a": {reconciliation.AuthorizationDataLoss}}
	destroy := func() diagnostics.Diagnostic {
		t.Helper()
		_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab", Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true})
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Code != startPowerRefused.Code {
			t.Fatalf("the destroy returned %v %+v", err, reported)
		}
		return reported[0]
	}
	machine.state = Unproved
	unproved := destroy()
	if !strings.Contains(unproved.Remediation, "repeat bootwright destroy --context lab --authorize data-loss=") || !strings.HasSuffix(unproved.Remediation, purgeExit) ||
		strings.Contains(unproved.Remediation, "machine stop") {
		t.Fatalf("the unproved Machine's remedy is %q", unproved.Remediation)
	}
	machine.state = Live
	if live := destroy(); !strings.Contains(live.Remediation, "repeat bootwright destroy --context lab --authorize data-loss=") || strings.Contains(live.Remediation, "context delete") {
		t.Fatalf("the live Machine's remedy is %q", live.Remediation)
	}
	if len(machine.destroys) != 0 {
		t.Fatalf("a refused destroy removed %v", machine.destroys)
	}
	machine.state = Quiescent
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab", Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true}); err != nil {
		t.Fatalf("the repeated destroy, once the Machine reads off: %+v", diagnostics.Of(err))
	}
}

// The selection a refused apply ran under is part of the command its remedy
// repeats.
func TestTheStartPowerRemedyCarriesTheSelection(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	machine := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Live}
	h.service.capabilities = claimResolver{bindings[0]: machine, bindings[1]: claimingCapability("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", Machines: []string{"node-a"}, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != startPowerRefused.Code || !strings.Contains(reported[0].Remediation, "repeat bootwright apply --context lab --machines node-a") {
		t.Fatalf("the selected apply returned %v %+v", err, reported)
	}
}

// The last exit is the orphan-acknowledged deletion, which the context guard
// admits over a context that still owns objects
// (TestOrphanAcknowledgementIsRequiredToDeleteAContextThatStillOwnsObjects).
func TestTheUnprovedPowerExitIsTheOrphanAcknowledgedDeletion(t *testing.T) {
	t.Parallel()
	if got := unprovedPowerExit("lab"); got != "a Machine that can never answer again leaves only "+purgeExit {
		t.Fatalf("unprovedPowerExit = %q", got)
	}
}

// unreadStopping reports the machine block unproved, with the stop command a
// capability composes for a live one, and leaves every other block to the
// harness's capability.
type unreadStopping struct {
	*testCapability
	machine string
}

func (c unreadStopping) Quiescent(ctx context.Context, probe Probe) (Quiescence, error) {
	if probe.Block.ID != c.machine {
		return c.testCapability.Quiescent(ctx, probe)
	}
	return Quiescence{State: Unproved, Reason: "its hypervisor did not answer", Stop: "bootwright machine stop --context " + probe.Context + " --name " + probe.Block.Object}, nil
}

// The removal gate never tells the operator to stop a Machine it could not
// read: it names the access to restore, the destroy to repeat with its tokens,
// and the deletion left if the Machine never answers again.
func TestTheRemovalGateNeverAsksToStopAnUnprovedMachine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "artifact-server-lab", "rhel-01")
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.consumes = map[string][]string{"rhel-01": {reconciliation.AuthorizationDataLoss}}
	h.service.capabilities = testResolver{capability: unreadStopping{testCapability: h.capability, machine: "rhel-01"}}
	_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab", Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	want := "restore native access to what could not be read, then repeat bootwright destroy --context lab --authorize " + unfixed + "; a Machine that can never answer again leaves only " + purgeExit
	if len(reported) != 1 || reported[0].Code != "destroy.in-use" || reported[0].Remediation != want {
		t.Fatalf("the removal over an unread machine reported %+v, want the remedy %q", reported, want)
	}
	if len(h.capability.destroys) != 0 {
		t.Fatalf("the refused removal destroyed %v", h.capability.destroys)
	}
}

// A destroy over a destroy proves its Machines stopped in a stop group; one
// whose power cannot be read is not stopped and not told to stop: the remedy
// names the access to restore, the destroy to repeat and the deletion left.
func TestAStopGroupNeverAsksToStopAnUnprovedMachine(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	m := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Quiescent}
	h.service.capabilities = claimResolver{bindings[0]: m, bindings[1]: claimingCapability("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	completeApply(t, h)
	m.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if err := destroyWith(h); err == nil {
		t.Fatal("destroy should have been interrupted")
	}
	m.state = Unproved
	h.service.options.DriveMachine = func(context.Context, Execution, BlockEvidence, bool) error {
		t.Fatal("the stop group drove a Machine whose power it could not read")
		return nil
	}
	err := destroyWith(h)
	reported := diagnostics.Of(err)
	refused := 0
	for _, diagnostic := range reported {
		if diagnostic.Code != "destroy.in-use" {
			continue
		}
		refused++
		if !strings.HasPrefix(diagnostic.Remediation, "restore native power access to Machine/node-a, then repeat bootwright destroy --context lab") ||
			!strings.HasSuffix(diagnostic.Remediation, purgeExit) || strings.Contains(diagnostic.Remediation, "machine stop") {
			t.Fatalf("the stop group over an unread Machine reported %+v", reported)
		}
	}
	if refused != 1 {
		t.Fatalf("the stop group over an unread Machine reported %+v", reported)
	}
}
