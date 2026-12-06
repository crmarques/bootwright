package lifecycle

import (
	"context"
	"slices"
	"sync/atomic"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

type EffectReading struct {
	Presence, Absence, Partial, Unremoved, Unfinished func([]byte) error
}

func ReadEffect(r EffectReading, verb reconciliation.Verb, evidence []byte) (reconciliation.EffectState, error) {
	if verb == reconciliation.Destroy {
		switch {
		case accepts(r.Absence, evidence):
			return reconciliation.EffectCompleted, nil
		case accepts(r.Unremoved, evidence):
			return reconciliation.EffectNoEffect, nil
		case r.Unfinished == nil:
			return reconciliation.EffectUnknown, nil
		}
		if err := r.Unfinished(evidence); err != nil {
			return reconciliation.EffectUnknown, err
		}
		return reconciliation.EffectPartial, nil
	}
	var presence error
	if r.Presence != nil {
		if presence = r.Presence(evidence); presence == nil {
			return reconciliation.EffectCompleted, nil
		}
	}
	switch {
	case accepts(r.Absence, evidence):
		return reconciliation.EffectNoEffect, nil
	case accepts(r.Partial, evidence):
		return reconciliation.EffectPartial, nil
	}
	return reconciliation.EffectUnknown, presence
}

func accepts(check func([]byte) error, evidence []byte) bool {
	return check != nil && check(evidence) == nil
}

type Mutation[R any] struct {
	Prepare  func(context.Context, Execution) (R, error)
	Run      func(context.Context, Execution, string, R) (RunResult, error)
	Reading  func(R, string) EffectReading
	Unusable error
	Proved   func(Execution, R, RunResult) error
}

func MutateBlock[R any](ctx context.Context, m Mutation[R], execution Execution, operation string) (Result, error) {
	unknown := Result{Outcome: reconciliation.OutcomeUnknown}
	request, err := m.Prepare(ctx, execution)
	if err != nil {
		return Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	result, err := m.Run(ctx, execution, operation, request)
	defer ClearProduced(result.Produced)
	if err != nil {
		return Result{Outcome: AttemptOutcome(err)}, err
	}
	if !result.Outcome.Settled() {
		return unknown, m.Unusable
	}
	reading := m.Reading(request, execution.Block.RequestDigest)
	proof := reading.Absence
	if operation == string(reconciliation.Apply) {
		proof = reading.Presence
	}
	if proof == nil {
		return unknown, engineRecordsDamaged.Fail("the "+operation+" evidence has no check", "")
	}
	if err := proof(result.Evidence); err != nil {
		return Result{Outcome: ProofOutcome(err)}, err
	}
	if m.Proved != nil {
		if err := m.Proved(execution, request, result); err != nil {
			return Result{Outcome: ProofOutcome(err)}, err
		}
	}
	return Result{Outcome: result.Outcome, Evidence: result.Evidence}, nil
}

func ProofOutcome(err error) reconciliation.Outcome {
	if diagnostics.OnlyRetryBoundaries(err) {
		return reconciliation.OutcomeFailed
	}
	return reconciliation.OutcomeUnknown
}

func ObserveBlock[R any](ctx context.Context, m Mutation[R], execution Execution, verb reconciliation.Verb) (Observation, error) {
	unknown := Observation{Effect: reconciliation.EffectUnknown}
	request, err := m.Prepare(ctx, execution)
	if err != nil {
		return unknown, err
	}
	result, err := m.Run(ctx, execution, "observe", request)
	defer ClearProduced(result.Produced)
	if err != nil {
		return unknown, err
	}
	reading := m.Reading(request, execution.Block.RequestDigest)
	effect, refused := ReadEffect(reading, verb, result.Evidence)
	observation := Observation{Effect: effect, Evidence: result.Evidence}
	if execution.Projecting && verb == reconciliation.Apply {
		if len(result.Produced) != 0 {
			observation.withheldProjection = len(result.Projected) != 0
		} else {
			observation.Projected = result.Projected
		}
	}
	if effect == reconciliation.EffectPartial && reading.Presence != nil {
		if found := diagnostics.Of(reading.Presence(result.Evidence)); len(found) != 0 {
			observation.Shortfall = found[0].Message
		}
	}
	if effect == reconciliation.EffectUnknown && refused != nil {
		observation.Unknown = &UnknownCause{Kind: UnknownContradictory, Subject: execution.Block.Description}
		if found := diagnostics.Of(refused); len(found) != 0 {
			observation.Unknown.Detail = found[0].Message
		}
	}
	return observation, nil
}

func (s Service) observeForReport(ctx context.Context, store recordReader, head operationstore.Operation, capability Capability, execution Execution,
	verb reconciliation.Verb, observe func(context.Context, Execution) (Observation, error),
) (Observation, Unresolved, error) {
	var borrowed atomic.Bool
	if lend := execution.LendProduced; lend != nil {
		execution.LendProduced = func(inner context.Context, input ProducedInput) (secrets.Material, error) {
			value, err := lend(inner, input)
			if err == nil {
				borrowed.Store(true)
			}
			return value, err
		}
	}
	observation, err := observe(ctx, execution)
	produced := len(observation.Produced) != 0
	observation = acceptedObservation(capability, execution.Block, verb, observation, err)
	// A diagnostic may carry a copy of material already cleared by the
	// capability or evidence validation.
	if !execution.Projecting {
		observation.Projected = nil
	}
	if borrowed.Load() || produced {
		observation.Shortfall, observation.Unknown = "", nil
		observation.withheldProjection = observation.withheldProjection || len(observation.Projected) != 0
		observation.Projected = nil
	}
	if observation.Shortfall != "" && carriesLent([][]byte{[]byte(observation.Shortfall)}, execution.Material) {
		observation.Shortfall = ""
	}
	switch observedEffect(observation, err) {
	case reconciliation.EffectCompleted, reconciliation.EffectNoEffect, reconciliation.EffectPartial:
		return observation, unexplained, err
	}
	summary := s.explainObservation(ctx, store, head, verb, execution.Block, observation)
	if carriesLent([][]byte{[]byte(summary.Reason), []byte(summary.Remedy)}, execution.Material) {
		summary = unexplained
	}
	return observation, summary, err
}

func StepGroups(steps [][2]string, machines []string) []reconciliation.Group {
	machines = slices.Compact(slices.Sorted(slices.Values(machines)))
	out := make([]reconciliation.Group, 0, len(steps))
	for _, step := range steps {
		out = append(out, reconciliation.Group{ID: step[0], Description: step[1], Machines: slices.Clone(machines)})
	}
	return out
}
