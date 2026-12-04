package installation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const correctiveStopDeadline = 10 * time.Minute

// The receipt is the validated, request-bound removal evidence. A recorded
// release leaves just an idempotent shutdown, even after a lost power response.
func releasedReceipt(e lifecycle.Execution, request Request, shape string) (json.RawMessage, error) {
	var saved json.RawMessage
	for _, proof := range e.RemovalPreparations {
		if err := ValidateAbsence(proof, e.Block.RequestDigest); err != nil {
			return nil, err
		}
		if err := ValidateReleased(proof, request, e.Block.RequestDigest, shape); err != nil {
			return nil, err
		}
		saved = proof
	}
	return saved, nil
}

func (c Capability) removeInstallation(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	failed := lifecycle.Result{Outcome: reconciliation.OutcomeFailed}
	r, _, err := c.prepare(ctx, e)
	if err != nil {
		return failed, err
	}
	shape, _, err := removalShape(e, r)
	if err != nil {
		return failed, err
	}
	receipt, err := releasedReceipt(e, r, shape)
	if err != nil {
		return failed, err
	}
	if !powersGuest(shape) && receipt == nil {
		return c.mutate(ctx, e, "destroy")
	}
	if r.Identity.Object != e.Block.Object {
		return failed, installRecordsMissing.Fail("the subscription removal names a different Machine from its recorded block", "")
	}
	if e.PowerMachine == nil || e.PrepareRemoval == nil || lifecycle.ReadOnlyRun(e) {
		return failed, installUnconfigured.Fail("this installation removal lacks registered power control or release receipt custody", "repeat the destroy with the qualified lifecycle runtime")
	}
	if receipt == nil {
		started := foundStopped(ctx, e, r.Identity.Object)
		stopStarted := func(result lifecycle.Result, err error) (lifecycle.Result, error) {
			if !started {
				return result, err
			}
			stopping, cancel := context.WithTimeout(context.WithoutCancel(ctx), correctiveStopDeadline)
			defer cancel()
			return result, errors.Join(err, e.PowerMachine(stopping, r.Identity.Object, false))
		}
		if shape == reconciliation.RecordedGuest {
			if err := e.PowerMachine(ctx, r.Identity.Object, true); err != nil {
				return stopStarted(lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, err)
			}
		}
		result, err := c.mutate(ctx, e, "destroy")
		if err != nil || !result.Outcome.Settled() {
			return stopStarted(result, err)
		}
		receipt = result.Evidence
		if err := e.PrepareRemoval(ctx, receipt); err != nil {
			return stopStarted(lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, err)
		}
	}
	if err := e.PowerMachine(ctx, r.Identity.Object, false); err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, err
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: receipt}, nil
}

func foundStopped(ctx context.Context, e lifecycle.Execution, machine string) bool {
	if e.MachineStopped == nil {
		return false
	}
	stopped, err := e.MachineStopped(ctx, machine)
	return err == nil && stopped
}
