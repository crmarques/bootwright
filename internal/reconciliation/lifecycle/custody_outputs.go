package lifecycle

import (
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

func outputsOf(bound Capability, block reconciliation.Block) ([]ProducedOutput, error) {
	if bound == nil {
		return nil, nil
	}
	facts, err := bound.Facts(block)
	if err != nil {
		return nil, err
	}
	outputs := slices.Clone(facts.Outputs)
	if updater, updates := bound.(AdminCredentialUpdater); updates && len(outputs) != 0 {
		logins, err := updater.AdminLogins(block)
		if err != nil {
			return nil, err
		}
		for _, login := range logins {
			for _, name := range []string{login.Output, pendingEntry(login)} {
				if name != "" && !slices.ContainsFunc(outputs, func(output ProducedOutput) bool { return output.Name == name }) {
					outputs = append(outputs, ProducedOutput{Name: name, Location: outputs[0].Location})
				}
			}
		}
	}
	contract := bound.Contract()
	for index, output := range outputs {
		declared, found := contract.Output(output.Name)
		_, err := reconciliation.ParseLocation(output.Location)
		if !found || !capability.KnownIdentityMode(declared.Identity) || err != nil || !reconciliation.ValidSegment(output.Name) ||
			slices.ContainsFunc(outputs[:index], func(named ProducedOutput) bool { return named.Name == output.Name }) {
			return nil, planCapabilityDefect.Fail("the block "+block.ID+" names the produced output "+output.Name+", which its binding's contract does not declare once with an identity at a location of the effect grammar",
				"repair the binding's output declaration")
		}
	}
	return outputs, nil
}

func outputNames(outputs []ProducedOutput) []string {
	var names []string
	for _, output := range outputs {
		names = append(names, output.Name)
	}
	return names
}

func (s Service) declaredOutputs(block reconciliation.Block) ([]ProducedOutput, error) {
	bound, found := s.capabilities.Resolve(block.Kind, block.Implementation)
	if !found {
		return nil, nil
	}
	return outputsOf(bound, block)
}
