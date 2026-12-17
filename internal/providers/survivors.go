package providers

import (
	"context"
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

var lostEvidence = diagnostics.ErrRecoveryIncomplete

// A surviving installation can be reattached only after the complete
// recorded graph checks out. No provider write is available in this mode.
type survivor struct{ source engine.Driver }

func (d survivor) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	observed, err := d.source.Observe(ctx, s, r)
	if err != nil {
		return engine.Observation{}, err
	}
	if !observed.Verified || observed.State != "present" || observed.LiveDrift ||
		observed.Identity != r.Identity || !d.sameInventory(s, r.Receipts, observed.Receipts) {
		return engine.Observation{}, lostEvidence
	}
	return observed, nil
}

// The first successful promotion leaves an immutable staging receipt.
// A later observation can see the identical commit on the watched branch.
// The separate publication record still verifies that branch and project.
func (d survivor) sameInventory(s plan.Step, old, live []engine.Receipt) bool {
	if slices.Equal(old, live) {
		return true
	}
	p, ok := d.source.(publication)
	if !ok || p.repo == nil || s.Action != "stage" || len(old) != 1 || len(live) != 1 {
		return false
	}
	a, b := old[0], live[0]
	url, branch, ok := workspace.SplitPublicationReceiptName(a.Name)
	if !ok || url == "" || a.Kind != "GitStage" || a.UID == "" || a.Basis == "" || branch != workspace.StagingBranch(a.Basis) {
		return false
	}
	a.Name = workspace.PublicationReceiptName(url, p.repo.Branch)
	return a == b
}

func (survivor) Act(context.Context, plan.Step, engine.Record) error { return lostEvidence }

// RecoveredClaims contains only local reservations. A missing controller
// ledger is never evidence that an installed machine is blank.
type RecoveredClaims struct{ machines []*physical }

func VerifySurvivors(run *engine.Execution) (RecoveredClaims, error) {
	var claims RecoveredClaims
	op := run.Operation
	if len(run.State.Records) != len(op.Plan.Steps) || len(op.Plan.Steps) == 0 {
		return claims, lostEvidence
	}
	verified := workspace.VerifiedCheckpoint(run.State, op)
	pinsMatch := func(pins map[string]string) bool {
		if !verified {
			return maps.Equal(pins, op.SecretVersions)
		}
		// Scoped records may have used a strict subset of the full pins.
		for key, id := range pins {
			if id == "" || op.SecretVersions[key] != id {
				return false
			}
		}
		return true
	}
	sources := maps.Clone(run.Drivers)
	for _, s := range op.Plan.Steps {
		r := run.State.Records[s.ID]
		if sources[s.ID] == nil || r.Outcome != "done" || r.Identity == "" || r.Request != s.Request || r.Immutable != s.Immutable ||
			!verified && r.Commit != op.Commit || r.Action != s.Action || r.Object != s.Object || !slices.Equal(r.Needs, s.Needs) || !pinsMatch(r.Pins) {
			return claims, lostEvidence
		}
	}
	for id, source := range sources {
		var hardware *physical
		switch d := source.(type) {
		case *physical:
			hardware = d
		case osInstall:
			hardware = d.hardware
		}
		if hardware != nil {
			hardware.recoverIdentity = run.State.Records[id].Identity
			claims.machines = append(claims.machines, hardware)
		}
		sources[id] = survivor{source}
	}
	run.Drivers = sources
	return claims, nil
}

// Restore runs after consent and an under-lock recheck of every survivor.
// A partial local reservation is safe to repeat under the same owner.
func (c RecoveredClaims) Restore(ctx context.Context) error {
	for _, d := range c.machines {
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.proof.UUID == "" || d.proof.Identity() != d.recoverIdentity {
			return lostEvidence
		}
		if err := d.store.TakeClaim(d.proof); err != nil {
			return err
		}
	}
	return nil
}
