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
	class    edgeClass
}

func (s Service) serviceEdges(plan reconciliation.Plan) []consumerEdge {
	installed, _ := s.hostRoles(plan)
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
		default:
			class, machine = providedEdge, kept[0]
			if index := slices.IndexFunc(kept, func(machine string) bool { return installed[machine] }); index >= 0 {
				class, machine = keptManagedEdge, kept[index]
			}
		}
		for _, provider := range plan.Blocks {
			if err == nil && !slices.Contains(kinds, provider.Kind) || !infrastructureservices.IsService(api.Kind(provider.Kind)) || !slices.Contains(provider.Dependencies, consumer.ID) {
				continue
			}
			if _, resolves := s.capabilities.Resolve(provider.Kind, provider.Implementation); !resolves {
				continue
			}
			edges = append(edges, consumerEdge{consumer: consumer, provider: provider, machine: machine, class: class})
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
	return SurvivingConsumer{Consumer: reconciliation.ObjectRef{Kind: e.consumer.Kind, Object: e.consumer.Object},
		Provider: reconciliation.ObjectRef{Kind: e.provider.Kind, Object: e.provider.Object}, Machine: e.machine}
}

func (s Service) outlivingConsumers(plan reconciliation.Plan, provider string) []SurvivingConsumer {
	var consumers []SurvivingConsumer
	for _, edge := range s.serviceEdges(plan) {
		if edge.provider.ID == provider {
			consumers = append(consumers, edge.survivor())
		}
	}
	return consumers
}

func (e consumerEdge) through() string {
	if e.consumer.Family != "" {
		return e.consumer.Family
	}
	return e.consumer.Implementation
}

func (e consumerEdge) providedWarning() diagnostics.Diagnostic {
	provider, machine := e.provider.Kind+"/"+e.provider.Object, "Machine/"+e.machine
	return warned(planConsumerOutlivesDestroy,
		"a destroy of this context removes "+provider+" while "+machine+", which that destroy keeps, still uses it through "+e.through()+"; the destroy names it and leaves that setting as it is",
		"point "+machine+" at a service that outlives this context, or repair its setting by hand after the destroy")
}

func (s engine) startedRemovalWarnings(decided operationPlan) []diagnostics.Diagnostic {
	if decided.verb != reconciliation.Destroy || !s.startsFlow(decided) {
		return nil
	}
	return s.providedEdgeWarnings(decided.plan)
}

func (s Service) providedEdgeWarnings(plan reconciliation.Plan) []diagnostics.Diagnostic {
	var warnings []diagnostics.Diagnostic
	for _, edge := range s.serviceEdges(plan) {
		if edge.class == providedEdge {
			warnings = append(warnings, edge.providedWarning())
		}
	}
	return warnings
}

func (s Service) serviceEdgeGuardOwedToWP854(plan reconciliation.Plan) error {
	survivors := map[string][]SurvivingConsumer{}
	for _, edge := range s.serviceEdges(plan) {
		if edge.class == keptManagedEdge {
			survivors[edge.provider.ID] = append(survivors[edge.provider.ID], edge.survivor())
		}
	}
	return survivorRefusal(plan.Blocks, survivors)
}
