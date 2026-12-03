package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
)

// A hosted addition reaches its cluster through the original installation's node set.
func (s Service) startClusterNodes(ctx context.Context, capability Capability, execution Execution) error {
	hosted, ok := capability.(HostedConsumer)
	if !ok {
		return nil
	}
	cluster, err := hosted.HostObject(execution.Block)
	if err != nil {
		return err
	}
	for _, proof := range execution.ApplyProved {
		if proof.Kind != cluster.Kind || proof.Object != cluster.Object {
			continue
		}
		resolved, _ := s.capabilities.Resolve(proof.Kind, proof.Implementation)
		owner, ok := resolved.(NodeBound)
		if !ok {
			continue
		}
		nodes, err := owner.NodeMachines(proof.Block)
		if err != nil {
			return err
		}
		for _, name := range slices.Sorted(slices.Values(nodes)) {
			if err := execution.PowerMachine(ctx, name, true); err != nil {
				return err
			}
		}
		return nil
	}
	return engineRecordsDamaged.Fail("the added block lacks its cluster's original installation proof", "restore the context's apply records")
}

func (s Service) machinePower(run invocation, execution Execution) func(context.Context, string, bool) error {
	return func(ctx context.Context, name string, on bool) error {
		bindings := s.capabilities.Bindings()
		for _, proof := range execution.ApplyProved {
			if proof.Object != name || !managedPowerTarget(bindings, proof.Block) {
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
			return s.options.DriveMachine(ctx, run.machineExecution(execution, proof.Block.ID), proof, on)
		}
		return engineRecordsDamaged.Fail("no proved managed Machine/"+name+" is available for this power transition", "restore its original apply evidence")
	}
}

func (s Service) drivePredecessor(ctx context.Context, run invocation, execution Execution, proof BlockEvidence) error {
	if run.material.routes(proof.Block.ID) {
		return s.options.DriveMachine(ctx, run.machineExecution(execution, proof.Block.ID), proof, true)
	}
	owner, err := run.store.ReadOperation(ctx, proof.Operation)
	if err != nil {
		return err
	}
	binding := ownBinding(owner)
	if binding == "" {
		return engineRecordsDamaged.Fail("the Machine's apply holds no binding for its management credential", "restore its original Secret binding")
	}
	chain, err := appliedLineage(ctx, run.store, run.operation)
	if err != nil {
		return err
	}
	values, err := s.binder.Reopen(ctx, custody.BindingRequest{ContextName: execution.Context, BindingID: chain.rebound(binding)})
	if err != nil {
		return err
	}
	material := make(map[string]secrets.Material, len(values))
	for _, value := range values {
		material[value.Version.Declaration.Name] = value.Material
	}
	defer clearMaterial(material)
	execution.Material = material
	return s.options.DriveMachine(ctx, execution, proof, true)
}

// machineExecution presents a Machine's power its own step's binding, never the running step's.
func (run invocation) machineExecution(execution Execution, machine string) Execution {
	execution.Material = run.material.of(machine)
	return execution
}

func (s Service) machineStopped(run invocation, execution Execution) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, name string) (bool, error) {
		for _, dependency := range execution.ApplyProved {
			if dependency.Object != name || !managedPowerTarget(s.capabilities.Bindings(), dependency.Block) {
				continue
			}
			_, state, err := s.recordedMachinePower(ctx, run, execution, dependency.Block)
			if err == nil && !state.Settled() && state.State != Live {
				err = run.unprovedStop("cannot prove the identity and power of Machine/"+name+" ("+state.Reason+")", name)
			}
			return state.Settled(), err
		}
		return false, engineRecordsDamaged.Fail("the original apply lacks the managed Machine/"+name+" for the power check", "restore its apply records")
	}
}

// containedRemoval starts hosted Machines' node Machines once, then reads its own hosted Machine.
func (s Service) containedRemoval(ctx context.Context, run invocation, execution Execution) ([]string, error) {
	proved := make([]reconciliation.Block, 0, len(execution.ApplyProved))
	for _, proof := range execution.ApplyProved {
		proved = append(proved, proof.Block)
	}
	hosts, contained, err := s.containers(proved, execution.Block)
	if err != nil {
		return nil, err
	}
	follows := false
	for _, block := range proved {
		nodes, inner, err := s.containers(proved, block)
		if err != nil {
			return nil, err
		}
		hosts, follows = append(hosts, nodes...), follows || inner
	}
	if !contained && !follows {
		return nil, nil
	}
	slices.Sort(hosts)
	hosts = slices.Compact(hosts)
	object := execution.Block.Object
	if len(hosts) == 0 || run.clusterStarts == nil {
		return nil, engineRecordsDamaged.Fail("the original apply of block "+execution.Block.ID+" does not record the node Machines of the host cluster its hosted Machines run on", "restore its apply records")
	}
	bindings := s.capabilities.Bindings()
	hosts = slices.DeleteFunc(hosts, func(host string) bool {
		return !slices.ContainsFunc(execution.ApplyProved, func(proof BlockEvidence) bool {
			return proof.Object == host && managedPowerTarget(bindings, proof.Block)
		})
	})
	power := s.machinePower(run, execution)
	for _, host := range hosts {
		start, _ := run.clusterStarts.LoadOrStore("contained\x00"+host, sync.OnceValue(func() error { return power(ctx, host, true) }))
		if err := start.(func() error)(); err != nil {
			return hosts, err
		}
	}
	if !contained {
		return hosts, nil
	}
	state, err := s.capabilityOf(execution.Block).Quiescent(ctx, Probe{ApplyOperation: execution.ApplyOperation, ApplyProved: execution.ApplyProved,
		PreviousEvidence: execution.PreviousEvidence, Context: execution.Context, Block: execution.Block, Launch: execution.Launch,
		Material: execution.Material, LendProduced: execution.LendProduced})
	if err != nil || state.Settled() {
		return hosts, err
	}
	name := run.tx.Identity().Name
	starts := make([]string, 0, len(hosts))
	for _, host := range hosts {
		starts = append(starts, contextCommand(name, "machine start", "--name", host))
	}
	stop := state.Stop
	if stop == "" {
		stop = contextCommand(name, "machine stop", "--name", object)
	}
	remedy := "stop it with " + stop + ", then repeat " + run.destroyRepeat()
	if len(starts) != 0 {
		remedy = "start its host cluster's node Machines with " + strings.Join(starts, ", then ") + ", " + remedy
	}
	if state.State != Live {
		remedy += "; " + unprovedPowerExit(name)
	}
	return hosts, destroyInUse.Fail("Machine/"+object+" was not proved stopped on its host cluster before its removal ("+state.Reason+")", remedy)
}

func leftOn(err error, hosts []string) error {
	var failure *diagnostics.Failure
	if len(hosts) == 0 || !errors.As(err, &failure) {
		return err
	}
	wrapped := &diagnostics.Failure{Usage: failure.Usage, Diagnostics: diagnostics.Of(err)}
	for i := range wrapped.Diagnostics {
		wrapped.Diagnostics[i].Remediation += "; this removal started Machine/" + strings.Join(hosts, ", Machine/") + " and left them running"
	}
	return errors.Join(wrapped, err)
}
