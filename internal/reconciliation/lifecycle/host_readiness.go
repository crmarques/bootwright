package lifecycle

import (
	"slices"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

func (s Service) dependOnHostReadiness(definitions []reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, error) {
	chains := machine.HostReadinessOf(definitions)
	hostnames := map[string]machine.HostReadinessStep{}
	preparations := map[string]machine.HostReadiness{}
	for host, chain := range chains {
		for _, step := range chain.Steps {
			switch step.Provision.Family {
			case machine.ProvidedHostnameFamily:
				hostnames[host] = step
			case machine.FirewallPrepared:
				preparations[step.Block] = chain
			}
		}
	}
	if len(hostnames) == 0 && len(preparations) == 0 {
		return definitions, nil
	}
	resolved, _, err := reconciliation.ResolveRequirementsBeside(definitions, func(reconciliation.ObjectRef) bool { return true })
	if err != nil {
		return nil, err
	}
	sourceClosure := map[string]map[string]bool{}
	for index := range definitions {
		definition := &definitions[index]
		wait := func(step machine.HostReadinessStep) {
			if step.Class != machine.ReadinessMustPrecede || step.Block == definition.ID || slices.Contains(definition.Requires, step.Provision) {
				return
			}
			if sourceClosure[step.Block] == nil {
				sourceClosure[step.Block] = ancestorsOf(resolved, step.Block)
			}
			if !sourceClosure[step.Block][definition.ID] {
				definition.Requires = append(definition.Requires, step.Provision)
			}
		}
		if chain, found := preparations[definition.ID]; found {
			for _, step := range chain.Steps {
				if step.Block == definition.ID {
					break
				}
				wait(step)
			}
			continue
		}
		if len(hostnames) == 0 {
			continue
		}
		bound, _ := s.capabilities.Resolve(definition.Kind, definition.Implementation)
		hosts, declared := bound.(Hosts)
		if !declared {
			continue
		}
		uses, err := hosts.Hosts(reconciliation.Block{BlockDefinition: *definition})
		if err != nil {
			return nil, err
		}
		for _, use := range uses {
			if step, found := hostnames[use.Machine]; found && use.Use == capability.Listens {
				wait(step)
			}
		}
	}
	return definitions, nil
}
