package lifecycle

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

type edgeClass int

const (
	keptManagedEdge edgeClass = iota + 1
	providedEdge
)

type consumerEdge struct {
	consumer reconciliation.Block
	provider reconciliation.Block
	machine  string
	kept     []string
	class    edgeClass
}

func (s Service) serviceEdges(plan reconciliation.Plan) []consumerEdge {
	installed, provided := s.hostRoles(plan)
	leaves, abandoned := s.leavingHosts(plan), abandonedBlocks(plan)
	for _, block := range plan.Blocks {
		if link, own := s.ownHost(block); own && abandoned[block.ID] {
			delete(leaves, link.Machine)
		}
	}
	var edges []consumerEdge
	for _, consumer := range plan.Blocks {
		capability, ok := s.capabilities.Resolve(consumer.Kind, consumer.Implementation)
		user, uses := capability.(ServiceConsumer)
		if !ok || !uses {
			continue
		}
		kinds, err := user.UsedServiceKinds(consumer)
		machines, located := s.consumerHosts(plan, consumer, capability)
		kept := slices.DeleteFunc(slices.Clone(machines), func(machine string) bool { return leaves[machine] })
		class, machine := keptManagedEdge, ""
		switch {
		case err != nil || !located:
		case len(kept) == 0:
			continue
		case slices.ContainsFunc(kept, func(machine string) bool { return installed[machine] }):
			machine = kept[slices.IndexFunc(kept, func(machine string) bool { return installed[machine] })]
		case !slices.ContainsFunc(kept, func(machine string) bool { return !provided[machine] }):
			class = providedEdge
		}
		for _, provider := range plan.Blocks {
			if err == nil && !slices.Contains(kinds, provider.Kind) || !infrastructureservices.IsService(api.Kind(provider.Kind)) || !slices.Contains(provider.Dependencies, consumer.ID) {
				continue
			}
			if _, resolves := s.capabilities.Resolve(provider.Kind, provider.Implementation); !resolves {
				continue
			}
			edges = append(edges, consumerEdge{consumer: consumer, provider: provider, machine: machine, kept: kept, class: class})
		}
	}
	return edges
}

func (s Service) consumerHosts(plan reconciliation.Plan, consumer reconciliation.Block, bound Capability) ([]string, bool) {
	if _, hosted := bound.(HostedConsumer); hosted {
		_, machines := s.home(plan, consumer, bound)
		return machines, len(machines) != 0
	}
	answering, answers := bound.(Hosts)
	if !answers || s.recordsNothing(consumer) {
		return nil, true
	}
	uses, err := answering.Hosts(consumer)
	return capability.Machines(uses), err == nil
}

func (s Service) removedMachines(plan reconciliation.Plan) []string {
	var machines []string
	for _, block := range plan.Blocks {
		if link, own := s.ownHost(block); own && link.Relation == Realizes {
			machines = append(machines, link.Machine)
		}
	}
	slices.Sort(machines)
	return slices.Compact(machines)
}

func (e consumerEdge) survivor() SurvivingConsumer {
	machine := e.machine
	if machine == "" && len(e.kept) != 0 {
		machine = e.kept[0]
	}
	return SurvivingConsumer{Consumer: reconciliation.ObjectRef{Kind: e.consumer.Kind, Object: e.consumer.Object},
		Provider: reconciliation.ObjectRef{Kind: e.provider.Kind, Object: e.provider.Object}, Machine: machine}
}

func outlivingConsumers(phases removalPhases, provider string) []SurvivingConsumer {
	var consumers []SurvivingConsumer
	for _, edge := range phases.outlived {
		if edge.provider.ID == provider {
			consumers = append(consumers, edge.survivor())
		}
	}
	return consumers
}

func outlivedLines(edges []consumerEdge, consumer string) []reconciliation.LocatedEffect {
	var lines []reconciliation.LocatedEffect
	for _, edge := range edges {
		if edge.consumer.ID != consumer {
			continue
		}
		for _, machine := range edge.kept {
			lines = append(lines, reconciliation.LocatedEffect{Class: reconciliation.EffectConfiguration, Location: reconciliation.RootOf(machine),
				Object:      edge.outlivedObject(machine),
				Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOutlivedService}})
		}
	}
	return lines
}

func (e consumerEdge) outlivedObject(machine string) string {
	using := "keeps using " + e.provider.Kind + "/" + e.provider.Object
	for _, object := range []string{e.through() + " on Machine/" + machine + " " + using, e.through() + " " + using} {
		if reconciliation.FitsDescription(object) {
			return object
		}
	}
	return using
}

func (e consumerEdge) through() string {
	if e.consumer.Family != "" {
		return e.consumer.Family
	}
	return e.consumer.Implementation
}

func (e consumerEdge) providedWarning() diagnostics.Diagnostic {
	provider, machine := e.provider.Kind+"/"+e.provider.Object, "Machine/"+e.survivor().Machine
	return warned(planConsumerOutlivesDestroy,
		"a destroy of this context removes "+provider+" while "+machine+", which that destroy keeps, still uses it through "+e.through()+"; the destroy freezes it as a retained line and leaves that setting as it is",
		outlivedRemedy(machine))
}

func outlivedRemedy(machine string) string {
	return "point " + machine + " at a service that outlives this context, or repair its setting by hand after the destroy"
}

func (s engine) startedRemovalWarnings(decided operationPlan) []diagnostics.Diagnostic {
	if decided.verb != reconciliation.Destroy {
		return nil
	}
	return append(append(outlivedWarnings(decided.plan), accessWarnings(decided.plan)...), decided.unlisted...)
}

func outlivedWarnings(plan reconciliation.Plan) []diagnostics.Diagnostic {
	var warnings []diagnostics.Diagnostic
	for _, block := range plan.Blocks {
		if block.Inverse == nil {
			continue
		}
		for _, effect := range block.Inverse.Effects {
			if effect.Disposition.Reason != reconciliation.RetainedOutlivedService {
				continue
			}
			location, _ := reconciliation.ParseLocation(effect.Location)
			warnings = append(warnings, warned(planConsumerOutlivesDestroy,
				"this destroy removes a service that outlives it in use: "+effect.Object+"; the destroy leaves that setting as it is", outlivedRemedy("Machine/"+location.Machine)))
		}
	}
	return warnings
}
