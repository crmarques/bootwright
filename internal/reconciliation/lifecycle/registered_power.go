package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/secrets"
)

func (s Service) startReach(ctx context.Context, bound Capability, execution Execution, current string) error {
	if contractOf(bound).EntryPower != capability.EntryRunning {
		return nil
	}
	known := reconciliation.Plan{Blocks: []reconciliation.Block{execution.Block}}
	kept := map[string]bool{}
	for _, proof := range execution.ApplyProved {
		known.Blocks = append(known.Blocks, proof.Block)
		if s.realizes(proof.Block) && proof.Operation != current {
			kept[proof.Block.Object] = true
		}
	}
	machines, err := s.reach(known, execution.Block)
	if err != nil {
		return err
	}
	for _, machine := range machines {
		if !kept[machine] {
			continue
		}
		if err := execution.PowerMachine(ctx, machine, true); err != nil {
			if ctx.Err() != nil {
				return err
			}
			reason := err.Error()
			if reported := diagnostics.Of(err); len(reported) != 0 {
				reason = reported[0].Message
			}
			return startPowerRefused.Fail("cannot start Machine/"+machine+", which "+execution.Block.ID+" needs running, before it runs: "+reason,
				"start Machine/"+machine+" or restore access to its power, then repeat "+contextCommand(execution.Context, string(reconciliation.Apply)))
		}
	}
	return nil
}

func (s Service) machinePower(run invocation, execution Execution) func(context.Context, string, bool) error {
	return func(ctx context.Context, name string, on bool) error {
		for _, proof := range execution.ApplyProved {
			if proof.Object != name || !s.realizes(proof.Block) {
				continue
			}
			if proof.State != reconciliation.BlockDone || s.options.DriveMachine == nil {
				break
			}
			if run.operation.Verb == reconciliation.Apply && proof.Operation != run.operation.ID {
				if !on || run.clusterStarts == nil {
					return engineRequestDefect.Fail("an additive apply can only start its installed cluster nodes", "")
				}
				start, _ := run.clusterStarts.LoadOrStore(proof.Block.ID, sync.OnceValue(func() error {
					return s.drivePredecessor(ctx, run, execution, proof)
				}))
				return start.(func() error)()
			}
			err := s.driveMachine(ctx, run.material, execution, proof, on)
			switch {
			case err != nil || run.operation.Verb != reconciliation.Destroy || run.clusterStarts == nil:
			case on:
				run.clusterStarts.Store(startedHost+name, true)
			default:
				run.stoppedAgain(name)
			}
			return err
		}
		return engineRecordsDamaged.Fail("no proved managed Machine/"+name+" is available for this power transition", "")
	}
}

func (s Service) drivePredecessor(ctx context.Context, run invocation, execution Execution, proof BlockEvidence) error {
	if run.material.routes(proof.Block.ID) {
		return s.driveMachine(ctx, run.material, execution, proof, true)
	}
	owner, err := run.store.ReadOperation(ctx, proof.Operation)
	if err != nil {
		return err
	}
	binding := ownBinding(owner)
	if binding == "" {
		return engineRecordsDamaged.Fail("the Machine's apply holds no binding for its management credential", "")
	}
	chain, err := appliedLineage(ctx, run.store, run.operation)
	if err != nil {
		return err
	}
	material := stepMaterial{opened: map[string]map[string]secrets.Material{}, base: chain.rebound(binding), capabilities: s.capabilities}
	defer material.clear()
	if _, err := s.reopenEach(ctx, execution.Context, []string{material.base}, material); err != nil {
		return err
	}
	return s.driveMachine(ctx, material, execution, proof, true)
}

// driveMachine presents a Machine's power its own step's binding, never the running step's, narrowed to what it declares.
func (s Service) driveMachine(ctx context.Context, material stepMaterial, execution Execution, proof BlockEvidence, on bool) error {
	lent, err := material.lendBound(proof.Block, ConsumeRegisteredPower)
	if err != nil {
		return err
	}
	defer clear(lent)
	execution.Material = lent
	return s.options.DriveMachine(ctx, execution, proof, on)
}

func (s Service) machineStopped(run invocation, execution Execution) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, name string) (bool, error) {
		for _, dependency := range execution.ApplyProved {
			if dependency.Object != name || !s.realizes(dependency.Block) {
				continue
			}
			_, state, err := s.recordedMachinePower(ctx, run, execution, dependency.Block)
			if err == nil && !state.Settled() && state.State != Live {
				err = run.unprovedStop("cannot prove the identity and power of Machine/"+name+" ("+state.Reason+")", name)
			}
			return state.Settled(), err
		}
		return false, engineRecordsDamaged.Fail("the original apply lacks the managed Machine/"+name+" for the power check", "")
	}
}

// containedRemoval starts, once, the node Machines of every hosted Machine this removal acts on or follows, then proves those off.
func (s Service) containedRemoval(ctx context.Context, run invocation, execution Execution) error {
	proved := make([]reconciliation.Block, 0, len(execution.ApplyProved))
	for _, proof := range execution.ApplyProved {
		proved = append(proved, proof.Block)
	}
	var hosted []reconciliation.Block
	var hosts []string
	for _, block := range append(proved, execution.Block) {
		nodes, contained, err := s.containers(proved, block)
		if err != nil {
			return err
		}
		if !contained || slices.ContainsFunc(hosted, func(known reconciliation.Block) bool { return known.ID == block.ID }) {
			continue
		}
		if removing, err := run.removing(ctx, block.ID); err != nil || !removing {
			if err != nil {
				return err
			}
			continue
		}
		hosted, hosts = append(hosted, block), append(hosts, nodes...)
	}
	if len(hosted) == 0 {
		return nil
	}
	slices.Sort(hosts)
	hosts = slices.Compact(hosts)
	if len(hosts) == 0 || run.clusterStarts == nil {
		return engineRecordsDamaged.Fail("the original apply of block "+execution.Block.ID+" does not record the node Machines of the host cluster its hosted Machines run on", "")
	}
	hosts = slices.DeleteFunc(hosts, func(host string) bool {
		return !slices.ContainsFunc(execution.ApplyProved, func(proof BlockEvidence) bool {
			return proof.Object == host && s.realizes(proof.Block)
		})
	})
	power := s.machinePower(run, execution)
	for _, host := range hosts {
		start, _ := run.clusterStarts.LoadOrStore("contained\x00"+host, sync.OnceValue(func() error {
			err := power(ctx, host, true)
			if err == nil {
				run.clusterStarts.Store(startedHost+host, true)
			}
			return err
		}))
		if err := start.(func() error)(); err != nil {
			return err
		}
	}
	for _, block := range hosted {
		if err := s.stopContained(ctx, run, execution, block.ID, hosts); err != nil {
			return err
		}
	}
	return nil
}

func (run invocation) removing(ctx context.Context, id string) (bool, error) {
	if !slices.ContainsFunc(run.plan.Blocks, func(block reconciliation.Block) bool { return block.ID == id }) {
		return false, nil
	}
	record, err := run.store.Block(ctx, run.operation.ID, id)
	return err == nil && record.State != reconciliation.BlockDone, err
}

const startedHost = "started\x00"

func (s Service) stopContained(ctx context.Context, run invocation, base Execution, id string, hosts []string) error {
	block, _ := run.plan.Block(id)
	chain, err := appliedLineage(ctx, run.store, run.operation)
	if err != nil {
		return err
	}
	member, original, held := chain.owners().of(id)
	if !held {
		return engineRecordsDamaged.Fail("the original apply does not identify Machine/"+block.Object, "")
	}
	owner := member.operation.ID
	execution := Execution{Operation: base.Operation, Context: base.Context, Incarnation: base.Incarnation, Attempt: base.Attempt, Block: block,
		ApplyOperation: owner, Launch: base.Launch, Log: base.Log, Output: base.Output}
	if execution.Material, err = run.material.lendBound(block, ConsumeRegisteredPower); err != nil {
		return err
	}
	defer clear(execution.Material)
	if execution.ApplyProved, err = s.applyDependencies(ctx, run.store, owner, id); err != nil {
		return err
	}
	release, err := s.prepareProducedExecution(ctx, run.tx, run.store, run.operation, run.plan, &execution)
	if err != nil {
		return err
	}
	defer release()
	read := func() (Quiescence, error) {
		return s.capabilityOf(block).Quiescent(ctx, Probe{ApplyOperation: owner, ApplyProved: execution.ApplyProved, PreviousEvidence: execution.PreviousEvidence,
			Context: execution.Context, Block: block, Launch: execution.Launch, Material: execution.Material, LendProduced: execution.LendProduced})
	}
	state, err := read()
	if err != nil || state.Settled() {
		return err
	}
	if state.Unanswered && run.started(hosts) {
		if state, err = s.awaitHost(ctx, read, state); err != nil || state.Settled() {
			return err
		}
	}
	if state.State == Live && s.options.DriveMachine != nil {
		proof, err := blockEvidence(ctx, run.store, owner, original, reconciliation.Apply)
		if err != nil {
			return err
		}
		proof.Block = original
		if proof.State == reconciliation.BlockDone && len(proof.Evidence) != 0 {
			drive, _ := run.clusterStarts.LoadOrStore("stop\x00"+id, sync.OnceValue(func() error {
				err := s.options.DriveMachine(ctx, execution, proof, false)
				return containedStopFailure(err, execution, base)
			}))
			if err := drive.(func() error)(); err != nil {
				return err
			}
			if state, err = read(); err != nil || state.Settled() {
				return err
			}
		}
	}
	name := run.tx.Identity().Name
	starts := make([]string, 0, len(hosts))
	for _, host := range hosts {
		starts = append(starts, contextCommand(name, "machine start", "--name", host))
	}
	stop := state.Stop
	if stop == "" {
		stop = contextCommand(name, "machine stop", "--name", block.Object)
	}
	remedy := "stop it with " + stop + ", then repeat " + run.destroyRepeat()
	if state.Unanswered {
		remedy = "wait until its host cluster answers, then repeat " + run.destroyRepeat()
	}
	if len(starts) != 0 && len(run.leftRunning()) == 0 {
		remedy = "start its host cluster's node Machines with " + strings.Join(starts, ", then ") + ", " + remedy
	}
	if state.State != Live {
		remedy += "; " + unprovedPowerExit(name)
	}
	return destroyInUse.Fail("Machine/"+block.Object+" was not proved stopped on its host cluster before its removal ("+state.Reason+")", remedy)
}

func containedStopFailure(err error, machine, inverse Execution) error {
	reported := diagnostics.Of(err)
	if len(reported) == 0 {
		return err
	}
	machineLog, inverseLog := attemptOutputRemediation(machine), attemptOutputRemediation(inverse)
	for i := range reported {
		if reported[i].Object == nil {
			reported[i].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: machine.Block.Kind, Name: machine.Block.Object}
		}
		reported[i].Remediation = strings.ReplaceAll(reported[i].Remediation, machineLog, inverseLog)
	}
	return errors.Join(&diagnostics.Failure{Usage: diagnostics.IsUsage(err), Diagnostics: reported}, err)
}

const (
	startedHostAnswerBound = 45 * time.Minute
	startedHostAnswerPoll  = 30 * time.Second
)

// awaitHost rereads a hosted Machine its started host left unanswered until the bound passes on the clock or in pauses.
func (s Service) awaitHost(ctx context.Context, read func() (Quiescence, error), state Quiescence) (Quiescence, error) {
	deadline := s.options.Clock.Now().Add(startedHostAnswerBound)
	for range int(startedHostAnswerBound / startedHostAnswerPoll) {
		if !state.Unanswered || !s.options.Clock.Now().Before(deadline) {
			return state, nil
		}
		if err := s.pause(ctx, startedHostAnswerPoll); err != nil {
			return state, err
		}
		next, err := read()
		if err != nil || next.Settled() {
			return next, err
		}
		state = next
	}
	return state, nil
}

func (s Service) pause(ctx context.Context, wait time.Duration) error {
	if s.options.Pause != nil {
		return s.options.Pause(ctx, wait)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (run invocation) started(hosts []string) bool {
	if run.clusterStarts == nil {
		return false
	}
	return slices.ContainsFunc(hosts, func(host string) bool {
		_, found := run.clusterStarts.Load(startedHost + host)
		return found
	})
}

func (run invocation) leftRunning() []string {
	var hosts []string
	if run.clusterStarts != nil {
		run.clusterStarts.Range(func(key, _ any) bool {
			if host, found := strings.CutPrefix(key.(string), startedHost); found {
				hosts = append(hosts, host)
			}
			return true
		})
	}
	slices.Sort(hosts)
	return hosts
}

func leftOn(err error, name string, hosts []string) error {
	var failure *diagnostics.Failure
	if len(hosts) == 0 || !errors.As(err, &failure) {
		return err
	}
	stops := make([]string, 0, len(hosts))
	for _, host := range hosts {
		stops = append(stops, contextCommand(name, "machine stop", "--name", host))
	}
	wrapped := &diagnostics.Failure{Usage: failure.Usage, Diagnostics: diagnostics.Of(err)}
	for i := range wrapped.Diagnostics {
		wrapped.Diagnostics[i].Remediation += "; this removal started Machine/" + strings.Join(hosts, ", Machine/") +
			" and left them running: stop them with " + strings.Join(stops, ", ") + " unless you repeat the destroy, which stops them again"
	}
	return errors.Join(wrapped, err)
}

func removalStarts(verb reconciliation.Verb) *sync.Map {
	if verb != reconciliation.Destroy {
		return nil
	}
	return &sync.Map{}
}

func (run invocation) leftOn(final *OperationResult, err error) (*OperationResult, error) {
	name, left := run.tx.Identity().Name, run.leftRunning()
	if final != nil && err == nil && len(left) != 0 {
		final.Warnings = append(final.Warnings, warned(destroyMachinesLeftRunning, "this removal started Machine/"+strings.Join(left, ", Machine/")+" and no stop group stopped them again",
			"stop them with "+contextCommand(name, "machine stop", "--name", left[0])+" and the same for each other Machine named, before a new apply or destroy"))
	}
	return final, leftOn(err, name, left)
}
