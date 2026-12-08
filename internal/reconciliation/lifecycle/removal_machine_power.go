package lifecycle

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

type removalMachineGroup struct {
	machines []reconciliation.Block
	probes   []reconciliation.Block
	before   map[string]bool
	once     sync.Once
	err      error
}

func (g *removalMachineGroup) ready(block string) bool {
	return g.before == nil || g.before[block]
}

func (s Service) recordedMachinePower(ctx context.Context, run invocation, execution Execution, block reconciliation.Block) (BlockEvidence, Quiescence, error) {
	return s.recordedMachinePowerWith(ctx, run, run.material, execution, block)
}

func (s Service) recordedMachinePowerWith(ctx context.Context, run invocation, material stepMaterial, execution Execution, block reconciliation.Block) (BlockEvidence, Quiescence, error) {
	chain, err := appliedLineage(ctx, run.store, run.operation)
	if err != nil {
		return BlockEvidence{}, Quiescence{}, err
	}
	member, original, held := chain.owners().of(block.ID)
	if !held || original.Implementation != block.Implementation || original.RequestDigest != block.RequestDigest || original.Object != block.Object || original.Kind != block.Kind {
		return BlockEvidence{}, Quiescence{}, engineRecordsDamaged.Fail("the original apply does not identify Machine/"+block.Object, "")
	}
	capability, _ := s.capabilities.Resolve(original.Kind, original.Implementation)
	reader, ok := capability.(MachineStartPower)
	if !ok {
		return BlockEvidence{}, Quiescence{}, engineOtherBuild.Fail("this build cannot read native power for Machine/"+block.Object, "")
	}
	owner := member.operation.ID
	proof, err := blockEvidence(ctx, run.store, owner, original, reconciliation.Apply)
	if err != nil {
		return BlockEvidence{}, Quiescence{}, err
	}
	proof.Block = original
	deps, err := s.applyDependencies(ctx, run.store, owner, original.ID)
	if err != nil {
		return BlockEvidence{}, Quiescence{}, err
	}
	previous, err := settledPreviousEvidence(ctx, run.store, owner, original.ID)
	if err != nil {
		return BlockEvidence{}, Quiescence{}, err
	}
	lent, err := material.lendBound(original, ConsumeStartPower)
	if err != nil {
		return BlockEvidence{}, Quiescence{}, err
	}
	defer clear(lent)
	state, err := reader.StartPower(ctx, Probe{ApplyOperation: owner, Context: execution.Context, Block: original, ApplyProved: deps, PreviousEvidence: previous, Launch: execution.Launch, Material: lent})
	return proof, state, err
}

func (s Service) stopRemovalGroup(ctx context.Context, run invocation, execution Execution, group *removalMachineGroup) error {
	var live []BlockEvidence
	var remaining []reconciliation.Block
	for _, block := range group.machines {
		record, err := run.store.Block(ctx, run.operation.ID, block.ID)
		if err != nil {
			return err
		}
		if record.State == reconciliation.BlockDone {
			continue
		}
		remaining = append(remaining, block)
		proof, state, err := s.recordedMachinePower(ctx, run, execution, block)
		if err != nil {
			return err
		}
		if state.Settled() {
			if err := run.stoppedAgain(ctx, block.Object); err != nil {
				return err
			}
			continue
		}
		if state.State != Live {
			return run.unprovedStop("cannot prove a safe stop for Machine/"+block.Object+" ("+state.Reason+")", block.Object)
		}
		if proof.State != reconciliation.BlockDone || len(proof.Evidence) == 0 || s.options.DriveMachine == nil {
			return destroyInUse.Fail("cannot prove a safe stop for Machine/"+block.Object+" ("+state.Reason+")", "")
		}
		live = append(live, proof)
	}
	if err := s.stopUnheld(ctx, run, execution, live); err != nil {
		return err
	}
	if len(live) == 0 {
		return nil
	}
	for _, block := range remaining {
		_, state, err := s.recordedMachinePower(ctx, run, execution, block)
		if err != nil {
			return err
		}
		if !state.Settled() {
			return run.unprovedStop("Machine/"+block.Object+" could not be proved stopped ("+state.Reason+")", block.Object)
		}
		if err := run.stoppedAgain(ctx, block.Object); err != nil {
			return err
		}
	}
	return nil
}

func (s engine) removalStart(ctx context.Context, tx Transaction, store OperationStore, located approved, decided operationPlan, material stepMaterial) (gateEntry, map[string]error, map[string]error, error) {
	if decided.verb != reconciliation.Destroy {
		return gateEntry{}, nil, nil, nil
	}
	if err := survivorRefusal(decided.plan.Blocks, decided.phases.survivors); err != nil {
		return gateEntry{}, nil, nil, err
	}
	if err := s.proveKeptPower(ctx, store, tx.Identity().Name, located, decided, material); err != nil {
		return gateEntry{}, nil, nil, err
	}
	skip := maps.Clone(decided.phases.machines)
	if skip == nil {
		skip = map[string]bool{}
	}
	maps.Copy(skip, decided.phases.preStopMachines)
	maps.Copy(skip, abandonedBlocks(decided.plan))
	for _, block := range decided.plan.Blocks {
		_, contained, err := s.containers(nil, block)
		if err != nil {
			return gateEntry{}, nil, nil, err
		}
		if contained || reconciliation.IsStopGate(block.BlockDefinition) {
			skip[block.ID] = true
		}
	}
	var deferred map[string]error
	if decided.fresh || len(decided.basis.record.DeferredSourceProofs) != 0 {
		var err error
		deferred, err = s.proveRemovable(ctx, tx, store, located, decided, material)
		if err != nil {
			return gateEntry{}, nil, nil, err
		}
	}
	access, err := s.checkDestroyStart(ctx, store, tx.Identity().Name, decided, material, deferred)
	if err != nil {
		return gateEntry{}, nil, nil, err
	}
	entry := gateEntry{held: heldRemovalBlocks(decided.plan, deferred), provedOff: map[string]bool{}}
	maps.Copy(entry.held, heldRemovalBlocks(decided.plan, access))
	dependencies := map[string][]string{}
	for _, block := range decided.plan.Blocks {
		dependencies[block.ID] = block.Dependencies
	}
	for _, gate := range stopGates(decided.plan) {
		request, err := reconciliation.StopGateMembers(gate.BlockDefinition)
		if err != nil {
			return gateEntry{}, nil, nil, engineRecordsDamaged.Fail("the stop step "+gate.ID+" does not name its Machine blocks", "")
		}
		group := &removalMachineGroup{before: dependentsOfAll(dependencies, []string{gate.ID})}
		for _, id := range request.Blocks {
			block, _ := decided.plan.Block(id)
			if entry.held[id] {
				continue
			}
			if decided.basis.record.Verb == reconciliation.Destroy && s.realizes(block) {
				skip[id] = true
			}
			if s.realizes(block) {
				group.machines = append(group.machines, block)
			} else {
				group.probes = append(group.probes, block)
			}
		}
		if !decided.fresh && decided.basis.blocks[gate.ID] == reconciliation.BlockDone {
			entry.reproofs = append(entry.reproofs, group)
		}
	}
	if !decided.fresh {
		return entry, deferred, access, nil
	}
	chain, err := sourceLineage(ctx, store, decided.source)
	if err != nil {
		return gateEntry{}, nil, nil, err
	}
	if err := s.proveQuiescent(ctx, store, tx.Identity().Name, decided.floor(), decided.stage, located, decided.plan, decided.phases, material, chain, skip); err != nil {
		return gateEntry{}, nil, nil, err
	}
	for _, block := range decided.plan.Blocks {
		if !skip[block.ID] {
			entry.provedOff[block.ID] = true
		}
	}
	return entry, deferred, access, nil
}

func heldRemovalBlocks(plan reconciliation.Plan, deferred map[string]error) map[string]bool {
	held := map[string]bool{}
	if len(deferred) == 0 {
		return held
	}
	for _, block := range plan.Blocks {
		if deferred[block.ID] != nil || slices.ContainsFunc(block.Dependencies, func(id string) bool { return held[id] }) {
			held[block.ID] = true
		}
	}
	return held
}

func (s Service) proveKeptPower(ctx context.Context, store recordReader, name string, located approved, decided operationPlan, material stepMaterial) error {
	stage, source := decided.stage, decided.source
	if !decided.fresh {
		stage, source = decided.operation.Stage, decided.operation.Source
	}
	if stage == nil || len(stage.KeptPower) == 0 {
		return nil
	}
	held, err := sourceLineage(ctx, store, source)
	if err != nil {
		return err
	}
	owned := held.owners()
	var blocked, stops, stopped, unreadable []string
	unproved := false
	err = s.withPython(ctx, located, func(launch prerequisites.PythonLaunch) error {
		for index, target := range stage.KeptPower {
			if target.Power == operationstore.Reachable {
				continue
			}
			member, original, found := owned.of(target.Block)
			reader, reads := s.capabilityOf(original).(MachineStartPower)
			if !found || !s.stepOf(original, target.Machine) || !reads {
				return engineRecordsDamaged.Fail("the staged destroy keeps Machine/"+target.Machine+", which no step of its lineage can read the power of", "")
			}
			event := ProgressEvent{Phase: CheckPhase, Block: "kept-power-" + target.Block, Position: index + 1, Total: len(stage.KeptPower),
				Description: "prove the kept Machine/" + target.Machine + " is " + powerWord(target.Power) + ", changing nothing", Status: "running"}
			s.report(ctx, event)
			state, err := s.readKeptPower(ctx, store, name, member.operation.ID, original, reader, launch, material)
			proved := state.Settled()
			if target.Power == operationstore.PoweredOn {
				proved = state.State == Live
			}
			event.Status = "ok"
			if err != nil || !proved {
				event.Status = "failed"
			}
			s.report(ctx, event)
			if err != nil {
				return err
			}
			if !proved && target.Power == operationstore.PoweredOn && state.State == Quiescent {
				stopped = append(stopped, target.Machine)
				continue
			}
			if !proved && target.Power == operationstore.PoweredOn {
				unreadable = append(unreadable, "Machine/"+target.Machine+" ("+state.Reason+")")
				unproved = true
				continue
			}
			if !proved {
				blocked = append(blocked, "Machine/"+target.Machine+" ("+state.Reason+")")
				unproved = unproved || state.State != Live
				if state.Stop != "" && !slices.Contains(stops, state.Stop) {
					stops = append(stops, state.Stop)
				}
			}
		}
		return nil
	})
	if err != nil || len(blocked) == 0 && len(stopped) == 0 && len(unreadable) == 0 {
		return err
	}
	repeat := contextCommand(name, string(reconciliation.Destroy), invocationFlags(floorOf(stage), reconciliation.Selection{}, authorizingUnfixed(decided.plan))...)
	off := "power them off"
	if len(stops) != 0 {
		off = "stop them with " + strings.Join(stops, ", then ")
	}
	if len(stopped) == 0 && len(unreadable) == 0 {
		remedy := off + ", then repeat " + repeat
		if unproved {
			remedy += "; " + unprovedPowerExit(name)
		}
		return destroyInUse.Fail("the staged destroy takes back steps on kept Machines that must stay powered off: "+strings.Join(blocked, ", "), remedy)
	}
	var found, remedies []string
	if len(stopped) != 0 {
		starts := make([]string, 0, len(stopped))
		for _, machine := range stopped {
			starts = append(starts, contextCommand(name, "machine start", "--name", machine))
		}
		found = append(found, "these kept Machines that must run were found powered off: Machine/"+strings.Join(stopped, ", Machine/"))
		remedies = append(remedies, "start them with "+strings.Join(starts, ", then "))
	}
	if len(unreadable) != 0 {
		found = append(found, "the power of these kept Machines that must run could not be read: "+strings.Join(unreadable, ", "))
		remedies = append(remedies, "make their power controller answer")
	}
	if len(blocked) != 0 {
		found = append(found, "these kept Machines that must stay powered off were not proved off: "+strings.Join(blocked, ", "))
		remedies = append(remedies, off)
	}
	remedy := strings.Join(remedies, ", ") + ", then repeat " + repeat
	if unproved {
		remedy += "; " + unprovedPowerExit(name)
	}
	return destroyKeptHostStopped.Fail("the staged destroy takes back steps on kept Machines in the power state each needs, and "+strings.Join(found, "; "), remedy)
}

func (s Service) readKeptPower(ctx context.Context, store recordReader, name, owner string, original reconciliation.Block, reader MachineStartPower, launch prerequisites.PythonLaunch, material stepMaterial) (Quiescence, error) {
	references, err := reader.StartPowerSecrets(original)
	if err != nil {
		return Quiescence{}, err
	}
	held, err := material.lendBound(original, ConsumeKeptPower)
	if err != nil {
		return Quiescence{}, err
	}
	defer clear(held)
	lent := map[string]secrets.Material{}
	defer clear(lent)
	for _, reference := range references {
		value, found := held[reference]
		if !found {
			return Quiescence{}, startPowerRefused.Fail("the staged destroy's binding holds no access for the kept Machine/"+original.Object, "restore its frozen credentials")
		}
		lent[reference] = value
	}
	deps, err := s.applyDependencies(ctx, store, owner, original.ID)
	if err != nil {
		return Quiescence{}, err
	}
	previous, err := previousBlockEvidence(ctx, store, owner, original.ID)
	if err != nil {
		return Quiescence{}, err
	}
	return reader.StartPower(ctx, Probe{ApplyOperation: owner, Context: name, Block: original, ApplyProved: deps, PreviousEvidence: previous, Launch: launch, Material: lent})
}

func (run invocation) destroyRepeat() string {
	if run.repeat != "" {
		return run.repeat
	}
	return contextCommand(run.tx.Identity().Name, string(reconciliation.Destroy), invocationFlags(run.floor, reconciliation.Selection{}, authorizingUnfixed(run.plan))...)
}

func (run invocation) unprovedStop(message, machine string) error {
	return destroyInUse.Fail(message, "restore native power access to Machine/"+machine+", then repeat "+run.destroyRepeat()+"; "+unprovedPowerExit(run.tx.Identity().Name))
}

func (s Service) stopUnheld(ctx context.Context, run invocation, execution Execution, live []BlockEvidence) error {
	var gates []*powerSession
	defer func() {
		for _, session := range gates {
			session.gate.Unlock()
		}
	}()
	machines := make([]string, 0, len(live))
	for _, proof := range live {
		machines = append(machines, proof.Block.Object)
	}
	for _, machine := range slices.Compact(slices.Sorted(slices.Values(machines))) {
		if run.power == nil {
			break
		}
		session := run.power.session(machine)
		session.gate.Lock()
		gates = append(gates, session)
		if len(session.holders) != 0 {
			return engineRequestDefect.Fail("a stop step would stop Machine/"+machine+" while a running step still needs it on; nothing was stopped", "")
		}
	}
	for _, proof := range live {
		if err := s.driveMachine(ctx, run.material, execution, proof, false); err != nil {
			return err
		}
	}
	return nil
}

func (run invocation) stoppedAgain(ctx context.Context, machine string) error {
	if run.power == nil {
		return nil
	}
	session := run.power.session(machine)
	session.gate.Lock()
	defer session.gate.Unlock()
	if len(session.holders) != 0 {
		return engineRequestDefect.Fail("a stop step stopped Machine/"+machine+" while a running step still needs it on", "")
	}
	session.active = false
	return run.power.closeIntent(recordingContext(ctx), run, machine)
}
