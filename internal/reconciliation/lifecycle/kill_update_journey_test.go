package lifecycle

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/secrets"
)

// killUpdater is the kill host placing a held Secret's current version in
// every block in place. Update is idempotent and forward: it records the
// placement between two log records, so a kill falls on either side of it,
// and ObserveUpdate reads it back from the host alone.
type killUpdater struct{ *killHost }

func (u killUpdater) Contract() capability.Contract {
	contract := u.killHost.Contract()
	contract.Faces = append(contract.Faces, capability.SecretUpdate)
	return contract
}

func (killUpdater) SecretLeaves(reconciliation.Block) ([]string, error) {
	return []string{"artifact-server-tls"}, nil
}

func (killUpdater) SecretClasses(reconciliation.Block) (secrets.Classes, error) {
	classes := secrets.Classes{}
	classes.Add(secrets.EffectMaterial, "artifact-server-tls")
	return classes, nil
}

func (killUpdater) RemovalLeaves(reconciliation.Block) ([]string, error) { return nil, nil }

func (u killUpdater) Update(ctx context.Context, execution Execution) (Result, error) {
	killLog(ctx, execution, "updating")
	attempt := killEffectAttempt{operation: execution.Operation, block: execution.Block.ID, number: execution.Attempt}
	recorded := u.provesAttempt(recordingContext(ctx), attempt, reconciliation.Update)
	u.mutex.Lock()
	effect := string(reconciliation.Update) + " " + execution.Block.ID
	u.effects[effect]++
	if recorded {
		u.attempts[attempt] = effect
	}
	u.mutex.Unlock()
	killLog(ctx, execution, "updated")
	return Result{Outcome: reconciliation.OutcomeChanged}, nil
}

func (u killUpdater) ObserveUpdate(_ context.Context, execution Execution) (Observation, error) {
	if u.effectCount(reconciliation.Update, execution.Block.ID) == 0 {
		return Observation{Effect: reconciliation.EffectNoEffect, Outcome: reconciliation.OutcomeUnchanged}, nil
	}
	return Observation{Effect: reconciliation.EffectCompleted, Outcome: reconciliation.OutcomeUnchanged}, nil
}

// killUpdateJourneys is the apply that plans, registers and runs the update
// of a held Secret whose current version moved after the apply completed,
// killed at every write from its bindings' issuance to its member's
// finalization (K1-K7), and the apply that converges it.
func killUpdateJourneys() []killJourney {
	renewed := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		trackVersions(rig.harness)
		rig.wrap = func(host *killHost) Capability { return killUpdater{host} }
		rig.harness.reconfigure(func(c *TestConfig) { c.Capabilities = rig.resolver(rig.host) })
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err != nil {
			t.Fatalf("the apply an update starts from failed: %+v", diagnostics.Of(err))
		}
		rig.harness.binder.versions[updatedSecret] = "ver-2"
	}
	return []killJourney{
		{name: "secret-update", bound: killBoundFreshApply, start: renewed, run: reconciliation.Apply, retry: reconciliation.Apply},
	}
}
