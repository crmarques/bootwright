package ceph

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type cephRemoval struct {
	retiring    func(reconciliation.Block) (cephRetiring, error)
	identity    func(context.Context, lifecycle.Execution) error
	retire      func(context.Context, lifecycle.Execution) (lifecycle.Result, error)
	observe     func(context.Context, lifecycle.Execution) (lifecycle.Observation, error)
	keptDestroy func(context.Context, lifecycle.Execution) (lifecycle.Result, error)
	keptObserve func(context.Context, lifecycle.Execution) (lifecycle.Observation, error)
	surviving   func(reconciliation.Block) (lifecycle.Quiescence, bool)
}

type cephRetiring struct {
	subject         string
	clusters        []string
	machines        []string
	class, object   string
	placed          []reconciliation.LocatedEffect
	actions         []string
	undoings        []lifecycle.Undoing
	pending         func(context.Context, lifecycle.Execution) (bool, error)
	access          string
	keptDescription string
	keptImpacts     []string
	keptEffects     []reconciliation.LocatedEffect
	reads           bool
	keptReads       bool
}

func identityOf[T any](identity func(context.Context, lifecycle.Execution) (T, error)) func(context.Context, lifecycle.Execution) error {
	return func(ctx context.Context, e lifecycle.Execution) error {
		_, err := identity(ctx, e)
		return err
	}
}

func recordedRetirement(evidence func(context.Context, lifecycle.Execution) (json.RawMessage, error)) (func(context.Context, lifecycle.Execution) (lifecycle.Result, error), func(context.Context, lifecycle.Execution) (lifecycle.Observation, error)) {
	return func(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
			data, err := evidence(ctx, e)
			if err != nil {
				return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
			}
			return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: data}, nil
		}, func(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
			data, err := evidence(ctx, e)
			if err != nil {
				return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
			}
			return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: data}, nil
		}
}

func retirementDescription(subject string, clusters []string) string {
	return "retire Ceph " + subject + " with the hosts of " + strings.Join(clusters, " and ")
}

func (c cephRemoval) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	r, err := c.retiring(block)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return retiringRemoval(r), nil
}

func retiringRemoval(r cephRetiring) lifecycle.Removal {
	description := retirementDescription(r.subject, r.clusters)
	effects := slices.Clone(r.placed)
	for _, cluster := range r.clusters {
		effects = append(effects, reconciliation.LeftEffect(r.class, reconciliation.ServiceOf("ceph", cluster), r.object))
	}
	effects = append(effects, lifecycle.UndoneEffects(r.undoings)...)
	slices.SortFunc(effects, reconciliation.CompareEffects)
	effects = slices.CompactFunc(effects, func(a, b reconciliation.LocatedEffect) bool { return reconciliation.CompareEffects(a, b) == 0 })
	impacts := append(append([]string{description}, r.actions...), lifecycle.UndoneImpacts(r.undoings, nil)...)
	return lifecycle.Removal{Description: description, Impacts: impacts, Effects: effects, Reads: r.reads}
}

func (c cephRemoval) KeptHostsRefusal(block reconciliation.Block, records lifecycle.RemovalRecords, _ lifecycle.HostFate) lifecycle.KeptHostAnswer {
	r, err := c.retiring(block)
	if err != nil {
		return lifecycle.RefusedOnKeptHosts("its frozen request cannot be read")
	}
	return lifecycle.RefusedOnKeptHosts(keptAccessRefusal(r.access, records))
}

func (c cephRemoval) KeptHostsRemoval(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	removal, err := c.Removal(ctx, block)
	if err != nil {
		return removal, err
	}
	r, err := c.retiring(block)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	removal.Description, removal.Impacts, removal.Reads = r.keptDescription, r.keptImpacts, r.keptReads
	removal.Effects = slices.DeleteFunc(removal.Effects, func(effect reconciliation.LocatedEffect) bool {
		return slices.ContainsFunc(r.keptEffects, func(kept reconciliation.LocatedEffect) bool { return kept.Key() == effect.Key() })
	})
	for index, effect := range removal.Effects {
		for _, cluster := range r.clusters {
			if effect.Equal(reconciliation.LeftEffect(r.class, reconciliation.ServiceOf("ceph", cluster), r.object)) {
				removal.Effects[index] = reconciliation.RemovedEffect(r.class, effect.Location, effect.Object)
			}
		}
	}
	removal.Effects = append(removal.Effects, r.keptEffects...)
	slices.SortFunc(removal.Effects, reconciliation.CompareEffects)
	return removal, nil
}

func (c cephRemoval) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	switch {
	case keptBlock(e.Block):
		if c.keptDestroy == nil {
			return destroyKeptWith(ctx, e)
		}
		return c.keptDestroy(ctx, e)
	case e.RetiredWithHosts:
		return c.retire(ctx, e)
	}
	if err := c.identity(ctx, e); err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, cephHostsSurvive.Fail(survivingReason, survivingRemedy)
}

func (c cephRemoval) ObserveRemoval(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return inFlight(e.Block, "")(c.observeRemoved(ctx, e))
}

func (c cephRemoval) observeRemoved(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	switch {
	case keptBlock(e.Block):
		if c.keptObserve == nil {
			return observeKeptWith(ctx, e)
		}
		return c.keptObserve(ctx, e)
	case e.RetiredWithHosts:
		return c.observe(ctx, e)
	}
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	if err := c.identity(ctx, e); err != nil {
		return unknown, err
	}
	return unknown, cephHostsSurvive.Fail(survivingReason, survivingRemedy)
}

func (c cephRemoval) Quiescent(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Quiescence{State: lifecycle.Unproved}, err
	}
	if keptBlock(probe.Block) {
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: keptReason}, nil
	}
	if probe.RetiredWithHosts {
		r, err := c.retiring(probe.Block)
		if err != nil {
			return lifecycle.Quiescence{State: lifecycle.Unproved}, err
		}
		if len(r.machines) != 0 {
			pending, err := r.pending(ctx, probe.Execution())
			if refused := (policyRefused{}); errors.As(err, &refused) {
				if reported := diagnostics.Of(refused.error); refused.waivable && len(reported) == 1 && reported[0].Code == cephRetirementRefused.Code {
					return lifecycle.Quiescence{State: lifecycle.Unproved, Reason: reported[0].Message, Remedy: reported[0].Remediation, Refused: true, Repeats: true, Refusal: cephRetirementRefused}, nil
				}
				return lifecycle.Quiescence{State: lifecycle.Unproved, Reason: survivingReason, Remedy: "physical retirement requires every host's original erase policy and a terminal verified erase receipt", Refused: true, Repeats: true, Refusal: cephHostsSurvive}, nil
			}
			if err != nil {
				return lifecycle.Quiescence{State: lifecycle.Unproved}, err
			}
			if pending {
				return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: pendingPhysicalReason}, nil
			}
			return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: retiredReason}, nil
		}
	}
	if c.surviving != nil {
		if q, named := c.surviving(probe.Block); named {
			return q, nil
		}
	}
	return lifecycle.Quiescence{State: lifecycle.Unproved, Reason: survivingReason, Remedy: survivingRemedy, Refused: true, Refusal: cephHostsSurvive}, nil
}

func pendingOf(clusters []string, machines []string) func(context.Context, lifecycle.Execution) (bool, error) {
	return func(_ context.Context, e lifecycle.Execution) (bool, error) {
		pending, err := pendingPhysicalClusters(e, clusters, machines)
		return len(pending) != 0, err
	}
}
