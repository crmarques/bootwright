package diskdiscovery

import (
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// No corpus example plans a disk discovery, so no plan golden holds its
// facts: its removal runs before the stop, it is bound to the Machine it
// boots, and it prepares that Machine, with or without an agent preflight;
// a request that does not decode keeps the answers that need no request.
func TestADiscoveryIsRemovedBeforeTheStopOfTheMachineItPrepares(t *testing.T) {
	t.Parallel()
	want := lifecycle.Facts{Hosts: []lifecycle.HostLink{{Machine: unresolvedMachine, Relation: lifecycle.Prepares}, {Machine: unresolvedMachine, Relation: lifecycle.RunsOn}},
		Bound: true, PreStopRemoval: true, OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}
	for _, agent := range []bool{false, true} {
		facts, err := Capability{}.Facts(unresolvedBlock(t, agent))
		if err != nil || !reflect.DeepEqual(facts, want) {
			t.Fatalf("agent %t: facts = %+v (%v), want %+v", agent, facts, err, want)
		}
	}
	damaged := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: "Machine", Object: unresolvedMachine, Implementation: DiscoveryImplementation}}
	facts, err := Capability{}.Facts(damaged)
	if err == nil || !facts.PreStopRemoval || !facts.Bound || len(facts.Hosts) == 0 || facts.Hosts[0] != (lifecycle.HostLink{Machine: unresolvedMachine, Relation: lifecycle.Prepares}) {
		t.Fatalf("a damaged discovery answered %+v (%v)", facts, err)
	}
}
