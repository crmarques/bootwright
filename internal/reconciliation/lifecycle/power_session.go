package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const putBackDeadline = 10 * time.Minute

type powerSessions struct {
	mutex    sync.Mutex
	machines map[string]*powerSession
	pending  map[string]map[string]bool
	intents  []operationstore.PowerIntent
	foreign  map[string]bool
	taken    []takenIntent
	keptOn   map[string]bool
	log      *operationstore.Log
}

type powerSession struct {
	gate    sync.Mutex
	holders map[string]bool
	block   string
	active  bool
	started bool
	failed  error
}

func onRows(block reconciliation.Block) []string {
	if block.Inverse == nil {
		return nil
	}
	var machines []string
	for _, row := range block.Inverse.Hosts {
		if row.Power == reconciliation.PowerOn {
			machines = append(machines, row.Machine)
		}
	}
	return machines
}

func (s Service) freshOffRows(block reconciliation.Block) []string {
	if block.Inverse == nil || reconciliation.IsStopGate(block.BlockDefinition) {
		return nil
	}
	own, _ := s.ownHost(block)
	on := onRows(block)
	var machines []string
	for _, row := range block.Inverse.Hosts {
		if row.Power == reconciliation.PowerOff && row.Machine != own.Machine && !slices.Contains(on, row.Machine) {
			machines = append(machines, row.Machine)
		}
	}
	return machines
}

func (s engine) openPowerSessions(ctx context.Context, run invocation, decided operationPlan, states reconciliation.BlockStates, log *operationstore.Log) (*powerSessions, error) {
	sessions := &powerSessions{machines: map[string]*powerSession{}, pending: map[string]map[string]bool{}, foreign: map[string]bool{}, keptOn: map[string]bool{}, log: log}
	if run.operation.Stage != nil {
		for _, kept := range run.operation.Stage.KeptPower {
			sessions.keptOn[kept.Machine] = sessions.keptOn[kept.Machine] || kept.Power == operationstore.PoweredOn
		}
	}
	for _, block := range run.plan.Blocks {
		if states.Of(block.ID) == reconciliation.BlockDone || !decided.selection.Admits(block) {
			continue
		}
		for _, machine := range onRows(block) {
			if sessions.pending[machine] == nil {
				sessions.pending[machine] = map[string]bool{}
			}
			sessions.pending[machine][block.ID] = true
		}
	}
	recorded, err := run.store.ReadPowerIntents(recordingContext(ctx))
	if err != nil {
		return nil, err
	}
	abandoned := frozenLoci(run.plan)
	fresh := s.startsFlow(decided)
	kept := make([]operationstore.PowerIntent, 0, len(recorded.Intents))
	for _, intent := range recorded.Intents {
		proved := slices.ContainsFunc(decided.entry, func(block reconciliation.Block) bool { return block.Object == intent.Machine })
		switch {
		case slices.Contains(abandoned[intent.Machine], Abandon), fresh && proved:
			continue
		case fresh:
			sessions.foreign[intent.Machine] = true
		default:
			sessions.machines[intent.Machine] = &powerSession{holders: map[string]bool{}, block: intent.Block}
		}
		kept = append(kept, intent)
	}
	sessions.intents = recorded.Intents
	if len(kept) != len(recorded.Intents) {
		if err := sessions.publish(recordingContext(ctx), run, kept); err != nil {
			return nil, err
		}
	}
	return sessions, nil
}

func (p *powerSessions) publish(ctx context.Context, run invocation, intents []operationstore.PowerIntent) error {
	slices.SortFunc(intents, func(a, b operationstore.PowerIntent) int { return strings.Compare(a.Machine, b.Machine) })
	if err := run.store.PublishPowerIntents(ctx, operationstore.PowerIntents{Version: operationstore.PowerIntentsVersion, Intents: intents}); err != nil {
		return err
	}
	p.intents = intents
	return nil
}

func (p *powerSessions) intentOf(machine string) (operationstore.PowerIntent, bool) {
	index := slices.IndexFunc(p.intents, func(intent operationstore.PowerIntent) bool { return intent.Machine == machine })
	if index < 0 {
		return operationstore.PowerIntent{}, false
	}
	return p.intents[index], true
}

func (p *powerSessions) session(machine string) *powerSession {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	session := p.machines[machine]
	if session == nil {
		session = &powerSession{holders: map[string]bool{}}
		p.machines[machine] = session
	}
	return session
}

func (p *powerSessions) addIntent(ctx context.Context, run invocation, intent operationstore.PowerIntent) error {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if _, open := p.intentOf(intent.Machine); open {
		return nil
	}
	return p.publish(ctx, run, append(slices.Clone(p.intents), intent))
}

func (p *powerSessions) foreignIntent(machine string) (operationstore.PowerIntent, bool) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if !p.foreign[machine] {
		return operationstore.PowerIntent{}, false
	}
	return p.intentOf(machine)
}

type takenIntent struct {
	operationstore.PowerIntent
	keptOn bool
}

func (p *powerSessions) takeOver(ctx context.Context, run invocation, step, block, machine string) (bool, error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	foreign, open := p.intentOf(machine)
	if !p.foreign[machine] || !open {
		return false, nil
	}
	intents := slices.DeleteFunc(slices.Clone(p.intents), func(intent operationstore.PowerIntent) bool { return intent.Machine == machine })
	if !p.keptOn[machine] {
		intents = append(intents, operationstore.PowerIntent{Block: block, Found: operationstore.PowerFoundOff, Machine: machine, Operation: run.operation.ID, Step: step})
	}
	if err := p.publish(ctx, run, intents); err != nil {
		return false, err
	}
	delete(p.foreign, machine)
	p.taken = append(p.taken, takenIntent{PowerIntent: foreign, keptOn: p.keptOn[machine]})
	return true, nil
}

func (p *powerSessions) takenWarnings() []diagnostics.Diagnostic {
	if p == nil {
		return nil
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	warnings := make([]diagnostics.Diagnostic, 0, len(p.taken))
	for _, foreign := range p.taken {
		ending := "returns it off"
		if foreign.keptOn {
			ending = "keeps it on, as a kept Machine"
		}
		warnings = append(warnings, warned(powerIntentTakenOver, "operation "+foreign.Operation+" left the power intent of Machine/"+foreign.Machine+" open for the step "+foreign.Step+
			"; this operation read it off, took the intent over to start it, and "+ending, ""))
	}
	return warnings
}

func (p *powerSessions) closeIntent(ctx context.Context, run invocation, machine string) error {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if _, open := p.intentOf(machine); !open {
		return nil
	}
	return p.publish(ctx, run, slices.DeleteFunc(slices.Clone(p.intents), func(intent operationstore.PowerIntent) bool { return intent.Machine == machine }))
}

func (p *powerSessions) waiting(machine string) bool {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return len(p.pending[machine]) != 0
}

func (p *powerSessions) startedAny(machines []string) bool {
	if p == nil {
		return false
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return slices.ContainsFunc(machines, func(machine string) bool {
		session := p.machines[machine]
		return session != nil && session.started
	})
}

func (s Service) acquire(ctx context.Context, run invocation, step reconciliation.Block, declared []string, machine string, proof BlockEvidence) error {
	if !slices.Contains(declared, machine) {
		return enginePowerUndeclared.Fail("the step "+step.ID+" asked to power on Machine/"+machine+", which its frozen power column does not need on", "")
	}
	if run.power == nil {
		return engineRequestDefect.Fail("the step "+step.ID+" needs Machine/"+machine+" on outside a power session", "")
	}
	session := run.power.session(machine)
	session.gate.Lock()
	defer session.gate.Unlock()
	if session.active {
		session.holders[step.ID] = true
		return nil
	}
	session.block = proof.Block.ID
	state, err := s.sessionPower(ctx, run, session.block, nil)
	if err != nil {
		return err
	}
	if foreign, held := run.power.foreignIntent(machine); held && state.State == Live {
		return startPowerRefused.Fail("operation "+foreign.Operation+" started Machine/"+machine+" for the step "+foreign.Step+" and left its power intent open, and it reads on, so the step "+step.ID+" cannot take it over",
			"stop it with "+contextCommand(run.tx.Identity().Name, "machine stop", "--name", machine)+", then repeat "+run.verbRepeat())
	}
	if state.State == Live {
		session.active, session.holders[step.ID] = true, true
		return nil
	}
	if !state.Settled() {
		return run.unprovedStop("cannot prove the identity and power of Machine/"+machine+", which "+step.ID+" needs on ("+state.Reason+")", machine)
	}
	took, err := run.power.takeOver(recordingContext(ctx), run, step.ID, session.block, machine)
	if err != nil {
		return err
	}
	if !took && !run.power.keptOn[machine] {
		intent := operationstore.PowerIntent{Block: session.block, Found: operationstore.PowerFoundOff, Machine: machine, Operation: run.operation.ID, Step: step.ID}
		if err := run.power.addIntent(recordingContext(ctx), run, intent); err != nil {
			return err
		}
	}
	on := true
	run.power.mutex.Lock()
	session.started = true
	run.power.mutex.Unlock()
	if _, err := s.sessionPower(ctx, run, session.block, &on); err != nil {
		if ctx.Err() != nil {
			return err
		}
		reason := err.Error()
		if reported := diagnostics.Of(err); len(reported) != 0 {
			reason = reported[0].Message
		}
		return startPowerRefused.Fail("cannot start Machine/"+machine+", which "+step.ID+" needs running, before it runs: "+reason,
			"restore access to its power, then repeat "+run.verbRepeat())
	}
	session.active, session.holders[step.ID] = true, true
	return nil
}

func (s Service) holdOn(ctx context.Context, run invocation, execution Execution, declared []string) (func(), error) {
	var held []string
	release := func() {
		for _, machine := range held {
			session := run.power.session(machine)
			session.gate.Lock()
			delete(session.holders, execution.Block.ID)
			session.gate.Unlock()
		}
	}
	for _, machine := range slices.Sorted(slices.Values(declared)) {
		index := slices.IndexFunc(execution.ApplyProved, func(proof BlockEvidence) bool { return proof.Object == machine && s.realizes(proof.Block) })
		if index < 0 {
			if _, managed, err := s.machineBlock(ctx, run, machine); err == nil && !managed {
				continue
			}
			release()
			return nil, engineRecordsDamaged.Fail("no proved managed Machine/"+machine+" is available for the power the step "+execution.Block.ID+" needs", "")
		}
		if err := s.acquire(ctx, run, execution.Block, declared, machine, execution.ApplyProved[index]); err != nil {
			release()
			return nil, err
		}
		held = append(held, machine)
	}
	return release, nil
}

func (s Service) settleStep(ctx context.Context, run invocation, step string) {
	if run.power == nil {
		return
	}
	run.power.mutex.Lock()
	var machines []string
	for machine, steps := range run.power.pending {
		if steps[step] {
			delete(steps, step)
			machines = append(machines, machine)
		}
	}
	run.power.mutex.Unlock()
	slices.Sort(machines)
	for _, machine := range machines {
		session := run.power.session(machine)
		session.gate.Lock()
		if len(session.holders) == 0 && !run.power.waiting(machine) {
			s.putBack(ctx, run, machine, session)
		}
		session.gate.Unlock()
	}
}

func (s Service) releaseHosts(run invocation, step reconciliation.Block) func(context.Context, []string) error {
	return func(ctx context.Context, machines []string) error {
		var errs []error
		for _, machine := range machines {
			if !slices.Contains(onRows(step), machine) {
				return enginePowerUndeclared.Fail("the step "+step.ID+" released Machine/"+machine+", which its frozen power column does not need on", "")
			}
			session := run.power.session(machine)
			session.gate.Lock()
			delete(session.holders, step.ID)
			if len(session.holders) != 0 {
				session.gate.Unlock()
				return engineRequestDefect.Fail("the step "+step.ID+" released Machine/"+machine+" while another running step still needs it on", "")
			}
			s.putBack(ctx, run, machine, session)
			if session.failed != nil {
				errs = append(errs, session.failed)
			}
			session.gate.Unlock()
		}
		return errors.Join(errs...)
	}
}

func (s Service) beforeOff(ctx context.Context, run invocation, step reconciliation.Block) error {
	for _, machine := range s.freshOffRows(step) {
		block, found, err := s.machineBlock(ctx, run, machine)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		if run.power != nil {
			session := run.power.session(machine)
			session.gate.Lock()
			if len(session.holders) != 0 {
				session.gate.Unlock()
				return engineRequestDefect.Fail("the step "+step.ID+" needs Machine/"+machine+" off while a running step still holds it on", "")
			}
			if session.active {
				s.putBack(ctx, run, machine, session)
			}
			session.gate.Unlock()
		}
		state, err := s.sessionPower(ctx, run, block, nil)
		if err != nil {
			return err
		}
		if !state.Settled() {
			name := run.tx.Identity().Name
			return destroyInUse.Fail("Machine/"+machine+" reads "+powerReading(state)+" just before the step "+step.ID+", which needs it off",
				"stop it with "+contextCommand(name, "machine stop", "--name", machine)+", then repeat "+run.destroyRepeat())
		}
	}
	return nil
}

func powerReading(state Quiescence) string {
	if state.State == Live {
		return "on"
	}
	return "unproved (" + state.Reason + ")"
}

func (s Service) machineBlock(ctx context.Context, run invocation, machine string) (string, bool, error) {
	chain, err := appliedLineage(ctx, run.store, run.operation)
	if err != nil {
		return "", false, err
	}
	for _, held := range chain.owned() {
		if held.Block.Object == machine && s.realizes(held.Block) {
			return held.Block.ID, true, nil
		}
	}
	return "", false, nil
}

func (s Service) putBack(ctx context.Context, run invocation, machine string, session *powerSession) {
	ctx, cancel := context.WithTimeout(recordingContext(ctx), putBackDeadline)
	defer cancel()
	run.power.mutex.Lock()
	_, open := run.power.intentOf(machine)
	foreign := run.power.foreign[machine]
	run.power.mutex.Unlock()
	session.active = false
	if !open || foreign {
		session.failed = nil
		return
	}
	state, err := s.sessionPower(ctx, run, session.block, nil)
	if err == nil && state.State == Live {
		off := false
		if _, err = s.sessionPower(ctx, run, session.block, &off); err == nil {
			state, err = s.sessionPower(ctx, run, session.block, nil)
		}
	}
	if err == nil && !state.Settled() {
		err = errors.New("Machine/" + machine + " reads " + powerReading(state) + " after its put-back")
	}
	if err == nil {
		err = run.power.closeIntent(ctx, run, machine)
	}
	session.failed = err
}

func (s engine) closeSessions(ctx context.Context, run invocation) error {
	if run.power == nil {
		return nil
	}
	run.power.mutex.Lock()
	machines := make([]string, 0, len(run.power.machines))
	for machine := range run.power.machines {
		machines = append(machines, machine)
	}
	run.power.mutex.Unlock()
	slices.Sort(machines)
	var group sync.WaitGroup
	limit := make(chan struct{}, s.concurrency())
	for _, machine := range machines {
		session := run.power.session(machine)
		group.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			session.gate.Lock()
			defer session.gate.Unlock()
			s.putBack(ctx, run, machine, session)
		})
	}
	group.Wait()
	var left []error
	name := run.tx.Identity().Name
	run.power.mutex.Lock()
	defer run.power.mutex.Unlock()
	for _, intent := range run.power.intents {
		if run.power.foreign[intent.Machine] {
			continue
		}
		reason := "its put-back did not run"
		if session := run.power.machines[intent.Machine]; session != nil && session.failed != nil {
			reason = session.failed.Error()
			if reported := diagnostics.Of(session.failed); len(reported) != 0 {
				reason = reported[0].Message
			}
		}
		remedy := "stop it with " + contextCommand(name, "machine stop", "--name", intent.Machine) + ", or restore access to its power and repeat " + run.verbRepeat()
		if run.operation.Verb == reconciliation.Destroy {
			remedy += "; a Machine that cannot answer again leaves with an attended destroy --authorize abandon=" + intent.Machine
		}
		left = append(left, powerLeftOn.Fail("operation "+intent.Operation+" started Machine/"+intent.Machine+", which it found off, for the step "+intent.Step+
			", and could not return it off: "+reason, remedy))
	}
	return errors.Join(left...)
}

func (s Service) sessionPower(ctx context.Context, run invocation, id string, drive *bool) (Quiescence, error) {
	var state Quiescence
	err := s.withPython(ctx, run.approved, func(launch prerequisites.PythonLaunch) error {
		chain, err := appliedLineage(ctx, run.store, run.operation)
		if err != nil {
			return err
		}
		member, original, held := chain.owners().of(id)
		if !held {
			return engineRecordsDamaged.Fail("the applied lineage does not identify the Machine block "+id+" its power session names", "")
		}
		execution := Execution{Operation: run.operation.ID, Context: run.tx.Identity().Name, Incarnation: run.tx.Identity().Incarnation, Block: original, Launch: launch}
		if run.power != nil && run.power.log != nil {
			execution.Log = func(inner context.Context, record operationstore.LogRecord) error {
				return run.boundary.append(inner, run.power.log, record)
			}
		}
		material, release := run.material, func() {}
		if run.operation.Verb != reconciliation.Destroy {
			if material, release, err = s.servingMaterial(ctx, run, execution.Context, BlockEvidence{Operation: member.operation.ID, Block: original}); err != nil {
				return err
			}
		}
		defer release()
		proof, read, err := s.recordedMachinePowerWith(ctx, run, material, execution, original)
		if err != nil || drive == nil {
			state = read
			return err
		}
		if proof.State != reconciliation.BlockDone || s.options.DriveMachine == nil {
			return engineRecordsDamaged.Fail("no proved managed Machine/"+original.Object+" is available for this power transition", "")
		}
		return s.driveMachine(ctx, material, execution, proof, *drive)
	})
	return state, err
}

func (run invocation) verbRepeat() string {
	if run.operation.Verb == reconciliation.Destroy {
		return run.destroyRepeat()
	}
	return contextCommand(run.tx.Identity().Name, string(run.operation.Verb), invocationFlags(run.floor, reconciliation.Selection{}, nil)...)
}
