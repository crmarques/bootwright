package lifecycle

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func provedMachine(operation, object string, state reconciliation.BlockState) BlockEvidence {
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "machine-first-v1-" + object, Kind: "Machine", Object: object, Implementation: "machine-first-v1", Request: json.RawMessage(`{"credentialsRef":"bmc"}`)}}
	return BlockEvidence{Operation: operation, Block: block, Kind: "Machine", Object: object, Implementation: "machine-first-v1", State: state, Evidence: json.RawMessage(`{}`)}
}

// An engine path that asks to power on a Machine the step's frozen column
// does not need on refuses engine.power-undeclared before it reads, records
// or drives anything, and a step outside a power session refuses as a defect.
func TestAnUndeclaredPowerOnRefusesPowerUndeclared(t *testing.T) {
	h := newHarness(t)
	h.reconfigure(func(c *TestConfig) {
		c.Options.DriveMachine = func(context.Context, Execution, BlockEvidence, bool) error {
			t.Fatal("an undeclared power-on drove a Machine")
			return nil
		}
	})
	step := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "firewall-node-a",
		Inverse: &reconciliation.Inverse{Hosts: []reconciliation.HostNeed{{Machine: "node-a", Power: reconciliation.PowerOn}, {Machine: "node-b", Power: reconciliation.PowerOff}}}}}
	run := invocation{operation: operationstore.Operation{ID: "destroy-1", Verb: reconciliation.Destroy}}
	proof := provedMachine("apply-1", "node-b", reconciliation.BlockDone)
	for _, machine := range []string{"node-b", "node-c"} {
		reported := diagnostics.Of(h.service.acquire(t.Context(), run, step, onRows(step), machine, proof))
		if len(reported) != 1 || reported[0].Code != enginePowerUndeclared.Code {
			t.Fatalf("an undeclared %s returned %+v", machine, reported)
		}
	}
	reported := diagnostics.Of(h.service.acquire(t.Context(), run, step, onRows(step), "node-a", provedMachine("apply-1", "node-a", reconciliation.BlockDone)))
	if len(reported) != 1 || reported[0].Code != engineRequestDefect.Code {
		t.Fatalf("a power-on outside a session returned %+v", reported)
	}
	released := h.service.releaseHosts(run, step)(t.Context(), []string{"node-b"})
	if reported := diagnostics.Of(released); len(reported) != 1 || reported[0].Code != enginePowerUndeclared.Code {
		t.Fatalf("a release of an undeclared Machine returned %+v", reported)
	}
}
