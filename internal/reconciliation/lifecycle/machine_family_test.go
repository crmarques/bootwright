package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// A binding that reads machine power and the managed machine family agree, or
// the Service refuses every operation before any effect: the entry power proof
// selects machines by that family, so a machine outside it would be applied
// and destroyed unproved.
func TestAMachineBindingAndItsFamilyAgreeWhenTheServiceStarts(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name      string
		reads     bool
		family    string
		wantStops bool
	}{
		{"a machine reader bound with no family", true, "", true},
		{"a machine reader bound in another family", true, "os-install", true},
		{"a managed family binding that reads no power", false, reconciliation.ManagedMachineFamily, true},
		{"a machine reader bound in the managed family", true, reconciliation.ManagedMachineFamily, false},
		{"a binding that reads no power, in no family", false, "", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, "machine-node-a")
			var capability Capability = h.capability
			if row.reads {
				capability = machineCapability{h.capability}
			}
			binding := CapabilityBinding{Kind: "Machine", Implementation: "machine-v1", Family: row.family}
			h.reconfigure(func(c *TestConfig) { c.Capabilities = keptResolver{binding: capability} })
			err := h.service.available(context.Background())
			if !row.wantStops {
				if err != nil {
					t.Fatalf("a consistent binding was refused: %v", diagnostics.Of(err))
				}
				return
			}
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "engine.wiring-missing" || !strings.Contains(reported[0].Message, "Machine binding machine-v1") {
				t.Fatalf("refusal = %+v, want engine.wiring-missing naming the binding", reported)
			}
			_, err = h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
			if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "engine.wiring-missing" || len(h.capability.applies) != 0 {
				t.Fatalf("apply = %+v with %v applied, want the same refusal before any effect", reported, h.capability.applies)
			}
		})
	}
}
