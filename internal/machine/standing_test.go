package machine

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

func TestPowerAndAccessRemediesFollowTheStanding(t *testing.T) {
	for _, test := range []struct {
		name        string
		standing    Standing
		realization OwnershipState
		kind        diagnostics.ExitKind
		verb, text  string
	}{
		{name: "fresh", kind: diagnostics.ExitRun, verb: VerbApply, text: "realizes Machine/node and proves its identity again"},
		{name: "destroy done", standing: Standing{Held: true, Verb: VerbDestroy, State: BlockDone},
			kind: diagnostics.ExitRun, verb: VerbApply, text: "realizes Machine/node and proves its identity again"},
		{name: "interrupted apply", standing: Standing{Held: true, Verb: VerbApply, State: BlockUnknown},
			kind: diagnostics.ExitRun, verb: VerbApply, text: "continues the apply that realizes Machine/node"},
		{name: "explicit preparation", standing: Standing{Held: true, Verb: VerbApply, State: BlockUnknown, ExplicitPreparation: true},
			kind: diagnostics.ExitObserve, verb: "status", text: "for the recorded preparation command"},
		{name: "apply done", standing: Standing{Held: true, Verb: VerbApply, State: BlockDone},
			realization: OwnershipState{Verb: VerbApply, State: BlockDone},
			kind:        diagnostics.ExitFixTarget, text: "correct the BMC or provider of Machine/node, or run bootwright destroy --context lab, then bootwright apply --context lab"},
		{name: "unfinished removal", standing: Standing{Held: true, Verb: VerbDestroy, State: BlockFailed},
			realization: OwnershipState{Verb: VerbDestroy, State: BlockFailed},
			kind:        diagnostics.ExitDestroy, verb: VerbDestroy, text: "continues the removal with any --authorize tokens it names"},
		{name: "removed Machine", standing: Standing{Held: true, Verb: VerbDestroy, State: BlockFailed},
			realization: OwnershipState{Verb: VerbDestroy, State: BlockDone},
			kind:        diagnostics.ExitDestroy, verb: VerbDestroy, text: "then bootwright apply --context lab realizes Machine/node again"},
		{name: "outside the staged removal", standing: Standing{Held: true, Verb: VerbDestroy, State: "paused", Staged: true},
			kind: diagnostics.ExitDestroy, verb: VerbDestroy, text: "finishes the staged removal first"},
		{name: "missing records", standing: Standing{Unavailable: true},
			kind: diagnostics.ExitObserve, verb: "status", text: "bootwright status --context lab"},
	} {
		t.Run(test.name, func(t *testing.T) {
			exit, remedy := NextStep(test.standing, test.realization, "lab", "Machine/node")
			if exit.Kind != test.kind || exit.Verb != test.verb || !strings.Contains(remedy, test.text) {
				t.Fatalf("next step = %+v, %q, want %s %s with %q", exit, remedy, test.kind, test.verb, test.text)
			}
		})
	}
}
