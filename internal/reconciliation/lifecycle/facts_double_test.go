package lifecycle

import (
	"errors"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// doubleFacts builds a test double's facts from the per-block answers it
// declares, each through its own method, so a double states one answer and
// inherits the others from what it embeds.
func doubleFacts(double any, block reconciliation.Block) (Facts, error) {
	var facts Facts
	var errs []error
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
	return facts, errors.Join(errs...)
}
