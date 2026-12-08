package lifecycle

import (
	"errors"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// ownFacts links a double's Machine block to its Machine: a double that reads
// machine power realizes it, as the production arms do, one that names
// another relation answers it, and every other Machine step prepares it.
func ownFacts(double any, block reconciliation.Block) Facts {
	if block.Kind != string(api.Machine) {
		return Facts{OnKept: keptDeclaration(double)}
	}
	relation := Prepares
	if _, reads := double.(MachineStartPower); reads {
		relation = Realizes
	}
	if declared, declares := double.(interface{ hostRelation() HostRelation }); declares {
		relation = declared.hostRelation()
	}
	return Facts{OnKept: keptDeclaration(double)}.Of(relation, block.Object)
}

// keptDeclaration declares records for a double that states a removal on kept
// hosts and refuses for every other double, as the production bindings do.
func keptDeclaration(double any) KeptDeclaration {
	if _, removes := double.(KeptHostRemoval); removes {
		return KeptAs(reconciliation.OnKeptRecords)
	}
	return RefusedWhileKept(NoKeptRemoval)
}

// doubleFacts builds a test double's facts from the per-block answers it
// declares, each through its own method, so a double states one answer and
// inherits the others from what it embeds.
func doubleFacts(double any, block reconciliation.Block) (Facts, error) {
	facts := ownFacts(double, block)
	var errs []error
	if declared, declares := double.(interface {
		declaredOutputs(reconciliation.Block) []ProducedOutput
	}); declares {
		facts.Outputs = declared.declaredOutputs(block)
	}
	if bound, binds := double.(interface {
		hostMachines(reconciliation.Block) ([]string, error)
	}); binds {
		machines, err := bound.hostMachines(block)
		facts.Bound, facts.Hosts, errs = true, append(facts.Hosts, LinkHosts(RunsOn, machines)...), append(errs, err)
	}
	if nodes, binds := double.(interface {
		nodeMachines(reconciliation.Block) ([]string, error)
	}); binds {
		machines, err := nodes.nodeMachines(block)
		facts.Hosts, errs = append(facts.Hosts, LinkHosts(NodeOf, machines)...), append(errs, err)
	}
	if online, runs := double.(interface {
		requiresOnlineRemoval(reconciliation.Block) bool
	}); runs {
		facts.OnlineRemoval = online.requiresOnlineRemoval(block)
	}
	if placed, runs := double.(interface {
		runsOnMachines(reconciliation.Block) []string
	}); runs {
		facts.Hosts = append(facts.Hosts, LinkHosts(RunsOn, placed.runsOnMachines(block))...)
	}
	if preStop, runs := double.(interface {
		requiresPreStopRemoval(reconciliation.Block) bool
	}); runs {
		facts.PreStopRemoval = preStop.requiresPreStopRemoval(block)
	}
	if retiring, retires := double.(interface {
		onlineRetirementHosts(reconciliation.Block) ([]string, error)
	}); retires {
		machines, err := retiring.onlineRetirementHosts(block)
		facts.OnlineRetirement, errs = machines, append(errs, err)
	}
	if kept, keeps := double.(interface {
		onlineKeptHosts(reconciliation.Block) ([]string, error)
	}); keeps {
		machines, err := kept.onlineKeptHosts(block)
		facts.KeptOnline, facts.OnlineKept, errs = true, machines, append(errs, err)
	}
	if declared, declares := double.(interface {
		keptDeclared(reconciliation.Block) (KeptDeclaration, bool, bool)
	}); declares {
		declaration, online, set := declared.keptDeclared(block)
		if set {
			facts.OnKept = declaration
		}
		facts.KeptOnline = facts.KeptOnline || online
	}
	return facts, errors.Join(errs...)
}

// realized answers a power-reading double's facts: those of the double it
// wraps, with the Machine it is a step of realized.
func realizedFacts(facts Facts, err error) (Facts, error) {
	return relinked(facts, Realizes), err
}

// claimedFacts answers a hardware claim double's facts: those of the double
// it wraps, with the server it is a step of claimed.
func claimedFacts(facts Facts, err error) (Facts, error) {
	return relinked(facts, Claims), err
}

func relinked(facts Facts, relation HostRelation) Facts {
	facts.Hosts = slices.Clone(facts.Hosts)
	for index, link := range facts.Hosts {
		if link.Relation.Own() {
			facts.Hosts[index].Relation = relation
		}
	}
	return facts
}
