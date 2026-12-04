package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type credentialedPower struct{ *powerMachine }

func (credentialedPower) StartPowerSecrets(reconciliation.Block) ([]string, error) {
	return []string{"management-login"}, nil
}

// A dry run binds no credential (OD26): it reads the start power of a Machine
// whose reading binds no Secret, shows the initial-power row deferred and
// naming each Machine whose reading would bind one, and reads that Machine
// neither through the binder nor its reader. The apply itself still proves
// every Machine before its first effect.
func TestADryRunDefersTheStartPowerAMachineReadsWithACredential(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	remote := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Quiescent}
	local := &powerMachine{testCapability: claimingCapability("machine-second-v1", "node-b"), state: Quiescent}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: credentialedPower{remote}, bindings[1]: local, bindings[2]: claimingCapability("os-install-v1")}
	})
	plan, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: "lab", Readiness: true})
	if err != nil {
		t.Fatalf("the dry run refused: %+v", diagnostics.Of(err))
	}
	if len(remote.readings) != 0 || len(h.binder.reads()) != 0 {
		t.Fatalf("the dry run read a credentialed Machine's power: %d readings, binder reads %v", len(remote.readings), h.binder.reads())
	}
	if len(local.readings) != 1 {
		t.Fatalf("the dry run read the credential-free Machine %d times", len(local.readings))
	}
	index := slices.IndexFunc(plan.Checks, func(check PlanCheck) bool { return check.ID == "initial-power" })
	if index < 0 || plan.Checks[index].Status != CheckDeferred || plan.Checks[index].Summary != "The power of Machine/node-a is proved when apply starts, since reading it binds a credential" {
		t.Fatalf("the dry run's power row is %+v", plan.Checks)
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(remote.readings) != 1 || !slices.ContainsFunc(h.binder.reads(), func(names []string) bool { return slices.Contains(names, "management-login") }) {
		t.Fatalf("the apply read the credentialed Machine %d times, binder reads %v", len(remote.readings), h.binder.reads())
	}
}
