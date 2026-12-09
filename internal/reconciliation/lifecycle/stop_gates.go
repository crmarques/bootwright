package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type gateEntry struct {
	reproofs  []*removalMachineGroup
	provedOff map[string]bool
	held      map[string]bool
}

type gateEvidence struct {
	Machines []string `json:"machines"`
	Proof    string   `json:"proof"`
}

func (s Service) gateMembers(run invocation, gate reconciliation.Block, done func(string) bool) ([]reconciliation.Block, []reconciliation.Block, error) {
	request, err := reconciliation.StopGateMembers(gate.BlockDefinition)
	if err != nil {
		return nil, nil, engineRecordsDamaged.Fail("the stop step "+gate.ID+" does not name its Machine blocks", "")
	}
	var stops, probes []reconciliation.Block
	for _, id := range request.Blocks {
		block, found := run.plan.Block(id)
		if !found {
			return nil, nil, engineRecordsDamaged.Fail("the stop step "+gate.ID+" names "+id+", which its plan does not hold", "")
		}
		switch {
		case done(id), run.gates.held[id]:
		case s.realizes(block):
			stops = append(stops, block)
		default:
			probes = append(probes, block)
		}
	}
	return stops, probes, nil
}

func (c *scheduler) admitGate(ctx context.Context, block reconciliation.Block) bool {
	if c.operation.Verb != reconciliation.Destroy || !reconciliation.IsStopGate(block.BlockDefinition) || unproved(c.states.Of(block.ID)) || c.observeOnly {
		return true
	}
	_, probes, err := c.service.gateMembers(c.invocation, block, func(id string) bool { return c.states.Of(id) == reconciliation.BlockDone })
	if err == nil && len(probes) != 0 {
		err = c.service.probeMembers(ctx, c.invocation, c.phases, probes)
	}
	if err != nil {
		c.onlineBlocked = true
		c.causes[block.ID] = err
		return false
	}
	return true
}

func (s engine) probeMembers(ctx context.Context, run invocation, phases removalPhases, probes []reconciliation.Block) error {
	skip := map[string]bool{}
	for _, candidate := range run.plan.Blocks {
		skip[candidate.ID] = true
	}
	for _, probe := range probes {
		delete(skip, probe.ID)
	}
	held, err := appliedLineage(ctx, run.store, run.operation)
	if err != nil {
		return err
	}
	return s.proveQuiescent(ctx, run.store, run.tx.Identity().Name, run.floor, run.operation.Stage, run.approved, run.plan, phases, run.material, held, skip)
}

func (s engine) gateAttempt(ctx context.Context, run invocation, block reconciliation.Block, position, total int) (reconciliation.BlockState, bool, error) {
	tx, store, boundary, operation, plan := run.tx, run.store, run.boundary, run.operation, run.plan
	stops, _, err := s.gateMembers(run, block, func(id string) bool {
		record, err := store.Block(ctx, operation.ID, id)
		return err == nil && record.State == reconciliation.BlockDone
	})
	if err != nil {
		return "", false, err
	}
	release, err := admitAttempt(ctx, tx, store, operation, plan, block.ID, false)
	if err != nil {
		return "", false, err
	}
	defer release()
	number, err := s.startAttempt(ctx, run, block)
	if err != nil {
		return "", false, err
	}
	logPath, err := operationstore.AttemptLogPath(operation.ID, block.ID, number, 0)
	if err != nil {
		return reconciliation.BlockPending, true, err
	}
	recording := recordingContext(ctx)
	log, err := boundary.open(ctx, logPath)
	if err != nil {
		return reconciliation.BlockUnknown, true, store.CompleteAttempt(recording, operation.ID, block.ID, number,
			reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, reconciliation.BlockUnknown, nil)
	}
	defer boundary.close(ctx, log)
	s.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Status: "running", Position: position, Total: total})
	evidence := entryEvidence(run, block, stops)
	outcome, runErr := reconciliation.OutcomeUnchanged, error(nil)
	if evidence.Proof == "power" {
		outcome = reconciliation.OutcomeChanged
		runErr = s.withPython(ctx, run.approved, func(launch prerequisites.PythonLaunch) error {
			execution := s.gateExecution(ctx, run, block, number, 0, launch, log)
			return s.stopRemovalGroup(ctx, run, execution, &removalMachineGroup{machines: stops})
		})
	}
	encoded, _ := json.Marshal(evidence)
	if runErr != nil {
		outcome, encoded = joinedOutcome(reconciliation.OutcomeFailed, runErr), nil
		if errors.Is(runErr, context.Canceled) {
			outcome = reconciliation.OutcomeCanceled
		}
	}
	outcome, failure := logOutcome(ctx, boundary, log, block.ID, outcome, runErr)
	effect, state, err := reconciliation.AttemptTransition(outcome)
	if err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	if err := completeAttempt(recording, store, operation.ID, block.ID, number, outcome, effect, state, encoded, failure, nil); err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	s.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Status: string(state), Position: position, Total: total})
	return state, true, runErr
}

func entryEvidence(run invocation, gate reconciliation.Block, stops []reconciliation.Block) gateEvidence {
	evidence := gateEvidence{Machines: []string{}, Proof: "entry"}
	for _, member := range stops {
		evidence.Machines = append(evidence.Machines, member.Object)
		if !run.gates.provedOff[member.ID] || run.power.startedAny([]string{member.Object}) {
			evidence.Proof = "power"
		}
	}
	if request, err := reconciliation.StopGateMembers(gate.BlockDefinition); err == nil && len(stops) == 0 && slices.ContainsFunc(request.Blocks, func(id string) bool { return run.gates.held[id] }) {
		evidence.Proof = "held"
	}
	return evidence
}

func (s engine) resolveGate(ctx context.Context, run invocation, block reconciliation.Block, position, total int, retry bool) (reconciliation.BlockState, bool, error) {
	tx, store, boundary, operation, plan := run.tx, run.store, run.boundary, run.operation, run.plan
	stops, _, err := s.gateMembers(run, block, func(id string) bool {
		record, err := store.Block(ctx, operation.ID, id)
		return err == nil && record.State == reconciliation.BlockDone
	})
	if err != nil {
		return "", false, err
	}
	attemptNumber, err := store.LastAttempt(ctx, operation.ID, block.ID)
	if err != nil {
		return "", false, err
	}
	number, logPath, release, err := s.startResolution(ctx, tx, store, operation, plan, block, attemptNumber, false)
	if err != nil {
		return "", false, err
	}
	defer release()
	recording := recordingContext(ctx)
	log, err := boundary.open(ctx, logPath)
	if err != nil {
		return "", false, nil
	}
	defer boundary.close(ctx, log)
	s.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Detail: "reading the power of the Machines it stops", Status: "running", Position: position, Total: total})
	effect := reconciliation.EffectCompleted
	evidence := gateEvidence{Machines: []string{}, Proof: "power"}
	runErr := s.withPython(ctx, run.approved, func(launch prerequisites.PythonLaunch) error {
		execution := s.gateExecution(ctx, run, block, attemptNumber, number, launch, log)
		for _, member := range stops {
			evidence.Machines = append(evidence.Machines, member.Object)
			_, state, err := s.recordedMachinePower(ctx, run, execution, member)
			switch {
			case err != nil:
				return err
			case state.Settled():
			case state.State == Live && effect == reconciliation.EffectCompleted:
				effect = reconciliation.EffectNoEffect
			case state.State != Live:
				effect = reconciliation.EffectUnknown
			}
		}
		return nil
	})
	if runErr != nil {
		effect = reconciliation.EffectUnknown
	}
	resolved, state, err := reconciliation.ResolutionTransition(effect)
	if err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	logObservationFailures(ctx, boundary, log, block, runErr)
	var encoded json.RawMessage
	if resolved == reconciliation.EffectCompleted {
		encoded, _ = json.Marshal(evidence)
	}
	_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "resolution", Block: block.ID, Detail: string(resolved)})
	if err := store.CompleteResolution(recording, operation.ID, block.ID, attemptNumber, number, reconciliation.ResolutionOutcome(resolved, ""), resolved, state, encoded, observationFailure(runErr)); err != nil {
		return reconciliation.BlockUnknown, true, err
	}
	s.report(ctx, resolvedProgress(block, state, retry, position, total))
	if state == reconciliation.BlockUnknown {
		if runErr == nil {
			runErr = destroyInUse.Fail("the power of the Machines the stop step "+block.ID+" stops could not be proved",
				"restore native power access to those Machines, then repeat "+run.destroyRepeat()+"; "+unprovedPowerExit(run.tx.Identity().Name))
		}
		return state, true, runErr
	}
	return state, true, nil
}

func (s Service) gateExecution(ctx context.Context, run invocation, block reconciliation.Block, attempt, resolution int, launch prerequisites.PythonLaunch, log *operationstore.Log) Execution {
	return Execution{
		Operation: run.operation.ID, Context: run.tx.Identity().Name, OwnershipID: run.tx.Identity().OwnershipID, Incarnation: run.tx.Identity().Incarnation, Attempt: attempt, Resolution: resolution, Block: block, Launch: launch,
		Log: func(inner context.Context, record operationstore.LogRecord) error {
			return run.boundary.append(inner, log, record)
		},
	}
}

func (s engine) reproveGate(ctx context.Context, run invocation, execution Execution, group *removalMachineGroup) error {
	if err := s.stopRemovalGroup(ctx, run, execution, group); err != nil {
		return err
	}
	var probes []reconciliation.Block
	for _, block := range group.probes {
		if removing, err := run.removing(ctx, block.ID); err != nil || removing {
			if err != nil {
				return err
			}
			probes = append(probes, block)
		}
	}
	if len(probes) == 0 {
		return nil
	}
	return s.probeMembers(ctx, run, run.phases, probes)
}
