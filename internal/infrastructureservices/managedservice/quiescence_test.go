package managedservice

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// TestAManagedServiceQuiescenceNamesItsOutlivingConsumers holds the
// consumer-edge rule (specs/state-reconciliation.md, Consumer edges): the
// answer names each declared consumer the engine found outliving the removal
// and never refuses on it.
func TestAManagedServiceQuiescenceNamesItsOutlivingConsumers(t *testing.T) {
	capability := NewCapability(testDefinition(), nil)
	state, err := capability.Quiescent(context.Background(), lifecycle.Probe{})
	if err != nil || state.State != lifecycle.Quiescent || state.Refused || state.Reason != "no declared consumer outlives this removal" {
		t.Fatalf("no consumer = %+v, %v", state, err)
	}
	outliving := lifecycle.SurvivingConsumer{Consumer: reconciliation.ObjectRef{Kind: "Installation", Object: "mirror"}, Provider: reconciliation.ObjectRef{Kind: "NTPServer", Object: "lab-ntp"}, Machine: "mirror"}
	state, err = capability.Quiescent(context.Background(), lifecycle.Probe{Consumers: []lifecycle.SurvivingConsumer{outliving}})
	if err != nil || state.State != lifecycle.Quiescent || state.Refused || state.Reason != "Installation/mirror on Machine/mirror keeps using it, outside this removal's guarantee" {
		t.Fatalf("a provided consumer = %+v, %v", state, err)
	}
}
