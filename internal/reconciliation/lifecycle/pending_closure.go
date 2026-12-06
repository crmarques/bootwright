package lifecycle

import (
	"context"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func unscoped(scope *reconciliation.PreparationScope, pendable []string) []string {
	if scope != nil {
		return nil
	}
	return slices.Clone(pendable)
}

func admitPending(claimed *claims, shapes []reconciliation.BlockDefinition, state *compilation.State, bound CapabilityBinding, pending []reconciliation.BlockDefinition, members map[string][]string) ([]reconciliation.BlockDefinition, error) {
	claimed.record(bound, pending)
	return admitDefinitions(shapes, state, bound, pending, false, members, nil, false)
}

func (s Service) pendingClosure(definitions, shapes []reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, error) {
	if len(shapes) == 0 {
		return definitions, nil
	}
	cut := map[string]bool{}
	var machines, next []string
	for _, shape := range shapes {
		cut[shape.ID] = true
		next = append(next, shape.ID)
		if shape.Kind == string(api.Machine) && !slices.Contains(machines, shape.Object) {
			machines = append(machines, shape.Object)
		}
	}
	dependants := map[string][]string{}
	for _, definition := range definitions {
		for _, dependency := range definition.Dependencies {
			dependants[dependency] = append(dependants[dependency], definition.ID)
		}
		if cut[definition.ID] {
			continue
		}
		waits, err := s.waitsOnHost(definition, machines)
		if err != nil {
			return nil, err
		}
		if waits {
			cut[definition.ID] = true
			next = append(next, definition.ID)
		}
	}
	for len(next) != 0 {
		id := next[len(next)-1]
		next = next[:len(next)-1]
		for _, dependant := range dependants[id] {
			if !cut[dependant] {
				cut[dependant] = true
				next = append(next, dependant)
			}
		}
	}
	return slices.DeleteFunc(definitions, func(definition reconciliation.BlockDefinition) bool { return cut[definition.ID] }), nil
}

func (s Service) waitsOnHost(definition reconciliation.BlockDefinition, machines []string) (bool, error) {
	if definition.Kind == string(api.Machine) && slices.Contains(machines, definition.Object) {
		return true, nil
	}
	facts, err := s.factsOf(reconciliation.Block{BlockDefinition: definition})
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(facts.Hosts, func(link HostLink) bool { return slices.Contains(machines, link.Machine) }), nil
}

func (s Service) pendingBinding(name string, state *compilation.State, planned OfflinePlan, binding capabilityBinding) (capabilityBinding, error) {
	shapes, plan := planned.Pending, planned.Plan
	if len(shapes) == 0 {
		return binding, nil
	}
	graph := append(slices.Clone(planned.Definitions), shapes...)
	kept := map[string]bool{}
	for _, block := range plan.Blocks {
		kept[block.ID] = true
	}
	for _, definition := range graph {
		if kept[definition.ID] {
			continue
		}
		binding.waiting = append(binding.waiting, reconciliation.ClusterOwners(plan, reconciliation.Block{BlockDefinition: definition})...)
		if definition.Kind == string(api.Machine) {
			binding.waiting = append(binding.waiting, definition.Object)
		}
		if definition.Kind == string(api.Machine) && slices.ContainsFunc(shapes, func(shape reconciliation.BlockDefinition) bool { return shape.ID == definition.ID }) && !slices.Contains(binding.pending, definition.Object) {
			binding.pending = append(binding.pending, definition.Object)
		}
	}
	slices.Sort(binding.pending)
	external := ExternalTargets(state.Effective())
	full, _, err := s.freezeTracedGraph(slices.Clone(graph), nil, external, nil, nil, newGraphTrace(graph))
	if err != nil {
		return binding, err
	}
	for _, machine := range binding.pending {
		own := slices.DeleteFunc(slices.Clone(shapes), func(shape reconciliation.BlockDefinition) bool {
			return shape.Kind != string(api.Machine) || shape.Object != machine
		})
		left, _, err := s.freezeTracedGraph(slices.Clone(graph), nil, external, nil, own, newGraphTrace(graph))
		if err != nil {
			return binding, err
		}
		binding.warnings = append(binding.warnings, warned(applyInventoryPending,
			strconv.Itoa(len(full.Blocks)-len(left.Blocks))+" steps wait for the disk inventory of Machine/"+machine,
			"a later apply adds them for review after "+contextCommand(name, "machine discover", "--name", machine, "--stage", "controller")+" or a plain "+contextCommand(name, string(reconciliation.Apply))+" completes that inventory"))
	}
	return binding, nil
}

func refuseWaitingTargets(name string, plan reconciliation.Plan, binding capabilityBinding, selection reconciliation.Selection) error {
	var waiting []string
	for _, target := range selection.MissingTargets(plan) {
		if slices.Contains(binding.waiting, target) {
			waiting = append(waiting, target)
		}
	}
	if len(waiting) == 0 {
		return nil
	}
	return applyTargetBeforePreparation.Fail("every step of the selected "+strings.Join(waiting, ", ")+" waits for the disk inventory of Machine/"+strings.Join(binding.pending, ", Machine/"),
		"complete that inventory with "+contextCommand(name, "machine discover", "--name", strings.Join(binding.pending, ","), "--stage", "controller")+", or select those Machines too, and review the scoped apply again")
}

func PlanScopedOffline(ctx context.Context, capabilities CapabilityResolver, options Options, identity ContextIdentity, state *compilation.State, evidence func(context.Context, string, string) ([]BlockEvidence, error), selection reconciliation.Selection) (OfflinePlan, []diagnostics.Diagnostic, error) {
	if evidence == nil {
		evidence = func(context.Context, string, string) ([]BlockEvidence, error) { return nil, nil }
	}
	planner := Service{capabilities: capabilities, options: options}.serving(command{})
	controller, err := controllerMachine(state)
	if err != nil {
		return OfflinePlan{}, nil, err
	}
	var pendable []string
	if len(options.Preparations) != 0 && selection.Targeted() {
		input := PlanInput{AppliedEvidence: evidence, Verb: reconciliation.Apply, Context: identity, State: state, Controller: controller, Derived: NewDerivations()}
		if pendable, err = planner.pendableIn(ctx, input, selection, nil); err != nil {
			return OfflinePlan{}, nil, err
		}
	}
	planned, binding, err := planner.planOffline(ctx, identity, state, evidence, pendable)
	if err == nil {
		binding, err = planner.pendingBinding(identity.Name, state, planned, binding)
	}
	if err == nil {
		err = refuseWaitingTargets(identity.Name, planned.Plan, binding, selection)
	}
	if err == nil {
		_, err = bindSelection(identity.Name, planned.Plan, selection)
	}
	return planned, binding.warnings, err
}

func (s engine) unreadFleet(ctx context.Context, view View, decided operationPlan, targets []string) (map[string]bool, error) {
	unread := map[string]bool{}
	store := s.store(view)
	chain, err := startOwners(ctx, store, decided)
	if err != nil {
		return nil, err
	}
	if chain, err = chain.recordedHead(ctx, store); err != nil {
		return nil, err
	}
	states, owned := chain.states(), map[string]bool{}
	for _, definition := range chain.definitions() {
		owned[definition.ID] = true
		if link, own := s.ownHost(reconciliation.Block{BlockDefinition: definition}); own && link.Relation == Realizes && states.Of(definition.ID) != reconciliation.BlockPending {
			unread[link.Machine] = true
		}
	}
	state, err := s.compile(ctx, view)
	if err != nil {
		return nil, err
	}
	pendable, err := s.pendable(ctx, view, state, decided.selection, false, chain.definitions())
	if err != nil {
		return nil, err
	}
	if len(unread) != 0 {
		unread = s.steppedOver(ctx, view, state, unread, owned, slices.Concat(pendable, targets))
	}
	for _, machine := range pendable {
		unread[machine] = unread[machine] || !slices.Contains(targets, machine)
	}
	return unread, nil
}

func (s engine) steppedOver(ctx context.Context, view View, state *compilation.State, unread, owned map[string]bool, pendable []string) map[string]bool {
	following, _, err := s.planWith(ctx, view.Identity(), state, nil, s.planningEvidence(view), nil, pendable)
	if err != nil {
		return map[string]bool{}
	}
	for _, definition := range slices.Concat(following.Definitions, following.Pending) {
		if link, own := s.ownHost(reconciliation.Block{BlockDefinition: definition}); own && !owned[definition.ID] {
			unread[link.Machine] = false
		}
	}
	return unread
}

func (s engine) preparedClusters(ctx context.Context, view View, decided operationPlan) (map[string][]string, error) {
	if !automaticPreparation(decided) {
		return nil, nil
	}
	state, err := s.compile(ctx, view)
	if err != nil {
		return nil, err
	}
	return clusterMachineOwners(state.Effective()), nil
}

func (s engine) planningEvidence(view View) func(context.Context, string, string) ([]BlockEvidence, error) {
	return func(ctx context.Context, kind, object string) ([]BlockEvidence, error) {
		return s.objectEvidenceAt(ctx, view, kind, object, planningOwners)
	}
}

func (s engine) keepsStep(ctx context.Context, view View, decided operationPlan, clusters map[string][]string) func(string) bool {
	var following OfflinePlan
	var state *compilation.State
	var err error
	return func(cluster string) bool {
		if state == nil && err == nil {
			if state, err = s.compile(ctx, view); err == nil {
				following, _, err = s.planWith(ctx, view.Identity(), state, nil, s.planningEvidence(view), nil, decided.removed().Preparation.Targets)
			}
		}
		if err != nil {
			return false
		}
		var waiting []reconciliation.BlockDefinition
		for _, shape := range following.Pending {
			if shape.Kind == string(api.Machine) && !slices.Contains(clusters[shape.Object], cluster) {
				waiting = append(waiting, shape)
			}
		}
		graph := append(slices.Clone(following.Definitions), following.Pending...)
		plan, _, frozen := s.freezeTracedGraph(graph, nil, ExternalTargets(state.Effective()), nil, waiting, newGraphTrace(graph))
		return frozen == nil && slices.ContainsFunc(plan.Blocks, func(block reconciliation.Block) bool {
			return slices.Contains(reconciliation.ClusterOwners(plan, block), cluster)
		})
	}
}

func scopedInstall(name string, decided operationPlan, blocked []string, clusters map[string][]string, keeps func(string) bool) string {
	if !automaticPreparation(decided) || len(blocked) == 0 || slices.ContainsFunc(blocked, func(machine string) bool { return !slices.Contains(decided.removed().Preparation.Targets, machine) }) {
		return ""
	}
	var installable []string
	for _, owners := range clusters {
		installable = append(installable, owners...)
	}
	for _, machine := range blocked {
		installable = slices.DeleteFunc(installable, func(cluster string) bool { return slices.Contains(clusters[machine], cluster) })
	}
	slices.Sort(installable)
	installable = slices.DeleteFunc(slices.Compact(installable), func(cluster string) bool { return !keeps(cluster) })
	if len(installable) == 0 {
		return ""
	}
	return "install what does not wait for Machine/" + strings.Join(blocked, ", Machine/") + " now with " + contextCommand(name, string(reconciliation.Apply), "--clusters", strings.Join(installable, ","))
}
