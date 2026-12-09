package lifecycle

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

type ContractFace struct {
	Face capability.Face
	Port string
	Has  func(Capability) bool
}

func ContractFaces() []ContractFace {
	return []ContractFace{
		{capability.StartPower, "MachineStartPower", func(c Capability) bool { _, has := c.(MachineStartPower); return has }},
		{capability.RootReset, "RootDiskReset", func(c Capability) bool { _, has := c.(RootDiskReset); return has }},
		{capability.Deletion, "MachineDeletion", func(c Capability) bool { _, has := c.(MachineDeletion); return has }},
		{capability.Release, "MachineRelease", func(c Capability) bool { _, has := c.(MachineRelease); return has }},
		{capability.Relax, "RemovalLoci", func(c Capability) bool { _, has := c.(RemovalLoci); return has }},
		{capability.RecordProves, "NothingLive", func(c Capability) bool { _, has := c.(NothingLive); return has }},
		{capability.Carries, "Carrier", func(c Capability) bool { _, has := c.(Carrier); return has }},
		{capability.SecretUpdate, "SecretLeafUpdater", func(c Capability) bool { _, has := c.(SecretLeafUpdater); return has }},
	}
}

func recordsRemoval(bound Capability) bool {
	_, records := bound.(RecordedRemoval)
	return records
}

func contractOf(bound Capability) capability.Contract {
	if bound == nil {
		return capability.Contract{}
	}
	return bound.Contract()
}

func CheckContract(binding CapabilityBinding, bound Capability) error {
	refuse := func(why string) error {
		return BindingContractRefusal(binding, why)
	}
	contract := bound.Contract()
	if !capability.KnownRole(contract.Role) {
		return refuse("declares no known lifecycle role")
	}
	for _, face := range contract.Faces {
		if !slices.Contains(capability.Faces(), face) {
			return refuse("declares the unknown face " + string(face))
		}
	}
	for _, face := range ContractFaces() {
		if face.Has(bound) != contract.Has(face.Face) {
			return refuse("has the " + face.Port + " methods exactly when its contract names the " + string(face.Face) + " face, and this one does not")
		}
	}
	machine := contract.Role == capability.RealizesMachine
	switch {
	case machine != (binding.Family == reconciliation.ManagedMachineFamily):
		return refuse("realizes a Machine exactly when it is bound in the " + reconciliation.ManagedMachineFamily + " family, and this one does not")
	case binding.Family == "":
		return refuse("names no family")
	case machine != contract.Has(capability.StartPower):
		return refuse("reads machine power exactly when its role realizes a Machine, and this one does not")
	case machine && contract.Has(capability.Deletion) == contract.Has(capability.Release):
		return refuse("realizes a Machine and must either delete or release it")
	case !machine && (contract.Has(capability.Deletion) || contract.Has(capability.Release) || contract.Has(capability.RootReset) || contract.NoRootReset != ""):
		return refuse("deletes, releases or resets no Machine it does not realize")
	case machine && contract.Has(capability.RootReset) == (contract.NoRootReset != ""):
		return refuse("realizes a Machine and must name its root reset or say why it has none")
	case contract.Has(capability.RootReset) != (contract.RootReset != capability.Identity{}):
		return refuse("names a root reset contract exactly when it has the root-reset face, and this one does not")
	case contract.Has(capability.Relax) && contract.Role != capability.PreparesHost && contract.Role != capability.RunsOnHost && contract.Role != capability.Cluster && contract.Role != capability.RealizesMachine && contract.Role != capability.InputCarrier:
		return refuse("relaxes or abandons only an effect on a Machine it realizes or on a Machine's host, which its role does not hold")
	case contract.Has(capability.Carries) != (contract.Role == capability.InputCarrier) || contract.Has(capability.Carries) != (len(contract.Carried) != 0):
		return refuse("carries objects exactly when its role is " + string(capability.InputCarrier) + " and it names their kinds, and this one does not")
	case contract.RetirementNeed != "" && !reconciliation.KnownNeed(contract.RetirementNeed):
		return refuse("declares the unknown retirement need " + contract.RetirementNeed)
	case contract.EntryPower != capability.EntryOff && contract.EntryPower != capability.EntryRunning:
		return refuse("declares no known entry power")
	case slices.ContainsFunc(contract.Carried, func(kind string) bool { return !slices.Contains(api.Kinds(), api.Kind(kind)) }):
		return refuse("carries a kind the API does not define")
	}
	if why := constantRefusal(contract, bound, machine); why != "" {
		return refuse(why)
	}
	return nil
}

// BindingContractRefusal reports a mismatch in the composition's contract.
func BindingContractRefusal(binding CapabilityBinding, reason string) error {
	return engineWiringMissing.Fail("the "+binding.Kind+" binding "+binding.Implementation+" "+reason, "")
}

func constantRefusal(contract capability.Contract, bound Capability, machine bool) string {
	switch {
	case contract.DecidedAtRun && !recordsRemoval(bound):
		return "decides its removal at run only through the RecordedRemoval methods, which it lacks"
	case contract.ProbesQuiescence && !machine:
		return "probes quiescence only for a Machine it realizes"
	case contract.CarriesRemovalPreparation && contract.Preparation == "":
		return "reads its removal receipts only where it states why it publishes them, and this one does not"
	case contract.ServesDependants && (contract.Role != capability.RunsOnHost && contract.Role != capability.Service || contract.Has(capability.RecordProves)):
		return "serves dependants only from a live service its role runs and its observation reads, and this one does not"
	}
	return ""
}
