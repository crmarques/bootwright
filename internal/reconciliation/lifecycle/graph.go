package lifecycle

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// dependOnController adds package and client waits, preserving the prerequisites
// that each controller block can run before the software it provides.
func (s Service) dependOnController(definitions []reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, error) {
	return DependOnController(s.capabilities, definitions)
}

func DependOnController(capabilities CapabilityResolver, definitions []reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, error) {
	stages := controllerOrder(definitions)
	for position, provider := range stages {
		identity := provider.ID
		ancestors := ancestorsOf(definitions, identity)
		for _, definition := range definitions {
			if !ancestors[definition.ID] || providesController(definition) {
				continue
			}
			capability, ok := capabilities.Resolve(definition.Kind, definition.Implementation)
			precursor, precedes := capability.(ControllerPrecursor)
			if !ok || !precedes || !precursor.PrecedesController(definition) || position > 0 && !waitsForAny(definitions, definition.ID, stages[:position]) {
				return nil, planControllerOrder.Fail("block "+identity+" waits for block "+definition.ID+", which runs only after the controller stage it waits for",
					"place "+definition.Kind+"/"+definition.Object+" where the controller stage need not wait for it")
			}
		}
		for index, definition := range definitions {
			if definition.ID == identity || ancestors[definition.ID] || slices.Contains(definition.Dependencies, identity) {
				continue
			}
			capability, _ := capabilities.Resolve(definition.Kind, definition.Implementation)
			if !needsControllerProvision(capability, definition, provider) {
				continue
			}
			dependencies := append(slices.Clone(definition.Dependencies), identity)
			slices.Sort(dependencies)
			definitions[index].Dependencies = dependencies
		}
	}
	return definitions, nil
}

func providesController(definition reconciliation.BlockDefinition) bool {
	return controllerProvides(definition, controller.PackagesProvision) || controllerProvides(definition, controller.ClientsProvision)
}

func controllerProvides(definition reconciliation.BlockDefinition, name string) bool {
	return slices.ContainsFunc(definition.Provides, func(provision reconciliation.Provision) bool {
		return provision.Kind == string(api.Environment) && provision.Name == name
	})
}

func needsControllerPackages(capability Capability, block reconciliation.Block) bool {
	consumer, declared := capability.(ControllerPackageConsumer)
	return !declared || consumer.NeedsControllerPackages(block)
}

func needsControllerProvision(capability Capability, definition, provider reconciliation.BlockDefinition) bool {
	block := reconciliation.Block{BlockDefinition: definition}
	return controllerProvides(provider, controller.PackagesProvision) && needsControllerPackages(capability, block) ||
		controllerProvides(provider, controller.ClientsProvision) && len(clientToolKinds(capability, block)) != 0
}

func controllerOrder(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
	var pending, ordered []reconciliation.BlockDefinition
	for _, definition := range definitions {
		if providesController(definition) {
			pending = append(pending, definition)
		}
	}
	slices.SortFunc(pending, func(a, b reconciliation.BlockDefinition) int { return strings.Compare(a.ID, b.ID) })
	for len(pending) != 0 {
		next := slices.IndexFunc(pending, func(provider reconciliation.BlockDefinition) bool {
			ancestors := ancestorsOf(definitions, provider.ID)
			return !slices.ContainsFunc(pending, func(other reconciliation.BlockDefinition) bool { return ancestors[other.ID] })
		})
		if next < 0 {
			next = 0
		}
		ordered, pending = append(ordered, pending[next]), slices.Delete(pending, next, next+1)
	}
	return ordered
}

func waitsForAny(definitions []reconciliation.BlockDefinition, identity string, stages []reconciliation.BlockDefinition) bool {
	ancestors := ancestorsOf(definitions, identity)
	return slices.ContainsFunc(stages, func(stage reconciliation.BlockDefinition) bool { return ancestors[stage.ID] })
}

func ancestorsOf(definitions []reconciliation.BlockDefinition, identity string) map[string]bool {
	waits := map[string][]string{}
	for _, definition := range definitions {
		waits[definition.ID] = definition.Dependencies
	}
	ancestors := map[string]bool{}
	pending := slices.Clone(waits[identity])
	for len(pending) != 0 {
		next := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if ancestors[next] || next == identity {
			continue
		}
		ancestors[next] = true
		pending = append(pending, waits[next]...)
	}
	return ancestors
}

func (s Service) freezeTracedGraph(definitions []reconciliation.BlockDefinition, scope *reconciliation.PreparationScope, external func(reconciliation.ObjectRef) bool, roots map[string]bool, shapes []reconciliation.BlockDefinition, trace *graphTrace) (reconciliation.Plan, []reconciliation.ObjectRef, error) {
	definitions = dependOnEnrollment(definitions)
	trace.passed(OriginEnrollment, definitions)
	definitions = dependOnProvidedUpdates(definitions)
	trace.passed(OriginProvidedWait, definitions)
	definitions, err := s.dependOnHostReadiness(definitions)
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	trace.passed(OriginHostReadiness, definitions)
	definitions, err = s.dependOnStageTails(definitions)
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	trace.passed(OriginStageTail, definitions)
	definitions, err = s.dependOnProducedInputs(definitions)
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	trace.passed(OriginProducedInput, definitions)
	trace.resolved(definitions)
	definitions, outside, err := reconciliation.ResolveRequirementsBeside(definitions, external)
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	if definitions, err = s.dependOnController(definitions); err != nil {
		return reconciliation.Plan{}, nil, err
	}
	trace.passed(OriginController, definitions)
	if roots != nil {
		definitions = preparedClosure(definitions, roots)
	}
	if definitions, err = s.pendingClosure(definitions, shapes); err != nil {
		return reconciliation.Plan{}, nil, err
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	plan, err = s.freezeExecutionPlan(plan, scope)
	return plan, outside, err
}

func dependOnEnrollment(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
	managed := map[string]bool{}
	for _, definition := range definitions {
		if definition.Family == machine.EnrollmentFamily {
			managed[definition.Object] = true
		}
	}
	for index := range definitions {
		d := &definitions[index]
		if d.Family == machine.EnrollmentFamily {
			continue
		}
		for _, reference := range d.Requires {
			if reference.Kind == string(api.Machine) && reference.Family == machine.HardwareFamily && managed[reference.Object] {
				d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: reference.Object, Family: machine.EnrollmentFamily})
			}
		}
		if d.Family == machine.FirewallFamily && managed[d.Object] {
			d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: d.Object, Family: machine.EnrollmentFamily})
		}
	}
	return definitions
}

func dependOnProvidedUpdates(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
	updates, hostnames, registrations, times := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, definition := range definitions {
		switch definition.Family {
		case machine.ProvidedUpdateFamily:
			updates[definition.Object] = true
		case machine.ProvidedHostnameFamily:
			hostnames[definition.Object] = true
		case machine.ProvidedRegistrationFamily:
			registrations[definition.Object] = true
		case machine.ProvidedTimeFamily:
			times[definition.Object] = true
		}
	}
	for index := range definitions {
		d := &definitions[index]
		switch d.Family {
		case machine.ProvidedUpdateFamily, machine.ProvidedHostnameFamily, machine.ProvidedTimeFamily, machine.FirewallFamily:
			if updates[d.Object] || hostnames[d.Object] || times[d.Object] {
				d.Exclusive = append(d.Exclusive, reconciliation.HostConfigKey(d.Object))
				slices.Sort(d.Exclusive)
				d.Exclusive = slices.Compact(d.Exclusive)
			}
		}
		switch d.Family {
		case machine.ProvidedRegistrationFamily, machine.ProvidedTimeFamily:
			for _, ref := range d.Requires {
				if ref.Kind == string(api.Machine) && ref.Family == machine.HardwareFamily && hostnames[ref.Object] && machinesStageOrLater(d.Stage) {
					d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: ref.Object, Family: machine.ProvidedHostnameFamily})
				}
			}
		case machine.ProvidedUpdateFamily, machine.ProvidedHostnameFamily, machine.FirewallFamily, machine.EnrollmentFamily:
		default:
			for _, ref := range d.Requires {
				if ref.Kind != string(api.Machine) || ref.Family != machine.HardwareFamily {
					continue
				}
				if updates[ref.Object] {
					d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: ref.Object, Family: machine.ProvidedUpdateFamily})
				}
				if hostnames[ref.Object] && machinesStageOrLater(d.Stage) {
					d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: ref.Object, Family: machine.ProvidedHostnameFamily})
				}
			}
		}
		if d.Family == machine.ProvidedRegistrationFamily || d.Family == machine.ProvidedHostnameFamily || d.Family == machine.FirewallFamily || d.Family == machine.EnrollmentFamily {
			continue
		}
		for _, ref := range slices.Clone(d.Requires) {
			if ref.Kind != string(api.Machine) || ref.Family != machine.HardwareFamily {
				continue
			}
			if registrations[ref.Object] {
				d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: ref.Object, Family: machine.ProvidedRegistrationFamily})
			}
			if times[ref.Object] && d.Family != machine.ProvidedTimeFamily && machinesStageOrLater(d.Stage) {
				d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: ref.Object, Family: machine.ProvidedTimeFamily})
			}
		}
	}
	return dependOnHostSELinux(definitions)
}

func dependOnHostSELinux(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
	managed := map[string]bool{}
	for _, definition := range definitions {
		if definition.Kind == string(api.Machine) && definition.Family == machine.SELinuxFamily {
			managed[definition.Object] = true
		}
	}
	preparation := []string{machine.SELinuxFamily, machine.ProvidedUpdateFamily, machine.ProvidedHostnameFamily, machine.ProvidedTimeFamily, machine.FirewallFamily}
	for index := range definitions {
		d := &definitions[index]
		if d.Kind == string(api.Machine) && managed[d.Object] && slices.Contains(preparation, d.Family) {
			d.Exclusive = append(d.Exclusive, reconciliation.HostConfigKey(d.Object))
			slices.Sort(d.Exclusive)
			d.Exclusive = slices.Compact(d.Exclusive)
		}
		if slices.Contains(preparation, d.Family) || d.Family == machine.ProvidedRegistrationFamily || d.Family == machine.EnrollmentFamily || !machinesStageOrLater(d.Stage) {
			continue
		}
		for _, ref := range slices.Clone(d.Requires) {
			if ref.Kind == string(api.Machine) && ref.Family == machine.HardwareFamily && managed[ref.Object] {
				ref.Family = machine.SELinuxFamily
				d.Requires = append(d.Requires, ref)
			}
		}
	}
	return definitions
}

func machinesStageOrLater(stage reconciliation.Stage) bool {
	stages := reconciliation.Stages()
	return slices.Index(stages, stage) >= slices.Index(stages, reconciliation.StageMachines)
}

func (s Service) preparesWith(scope *reconciliation.PreparationScope, bound CapabilityBinding) bool {
	definition, _ := s.preparationDefinition(scope.Kind)
	return slices.ContainsFunc(definition.Bindings, func(own CapabilityBinding) bool {
		return own.Kind == bound.Kind && own.Implementation == bound.Implementation
	})
}

func preparedClosure(definitions []reconciliation.BlockDefinition, roots map[string]bool) []reconciliation.BlockDefinition {
	byID := make(map[string]reconciliation.BlockDefinition, len(definitions))
	for _, definition := range definitions {
		byID[definition.ID] = definition
	}
	kept := map[string]bool{}
	var pending []string
	for id := range roots {
		pending = append(pending, id)
	}
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if kept[id] {
			continue
		}
		kept[id] = true
		pending = append(pending, byID[id].Dependencies...)
	}
	return slices.DeleteFunc(definitions, func(definition reconciliation.BlockDefinition) bool { return !kept[definition.ID] })
}
