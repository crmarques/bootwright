package machine

import (
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

type HostReadinessClass string

const (
	ReadinessMustPrecede HostReadinessClass = "must-precede"
	ReadinessMayFollow   HostReadinessClass = "may-follow"
)

type HostReadinessStep struct {
	Block     string
	Provision reconciliation.ObjectRef
	Class     HostReadinessClass
	Sources   []reconciliation.ObjectRef
	Field     string
}

type HostReadiness struct {
	Machine string
	Steps   []HostReadinessStep
}

type readinessRule struct {
	provision, field string
	class            HostReadinessClass
}

var readinessOrder = []readinessRule{
	{HardwareFamily, "spec.access", ReadinessMustPrecede},
	{EnrollmentFamily, "spec.access.lifecycle", ReadinessMustPrecede},
	{substrate.MachineFamily, "spec.hardware.providerRef", ReadinessMustPrecede},
	{InstallFamily, "spec.os.install", ReadinessMustPrecede},
	{ProvidedHostnameFamily, "spec.os.provided.hostname", ReadinessMustPrecede},
	{ProvidedRegistrationFamily, "spec.os.provided.subscription", ReadinessMustPrecede},
	{FirewallPrepared, "spec.firewall.management", ReadinessMustPrecede},
	{ProvidedUpdateFamily, "spec.os.provided.updates", ReadinessMustPrecede},
	{ProvidedTimeFamily, "spec.os.provided.ntp", ReadinessMustPrecede},
	{FirewallFamily, "spec.firewall", ReadinessMayFollow},
}

func HostReadinessOf(definitions []reconciliation.BlockDefinition) map[string]HostReadiness {
	steps := map[string]map[int][]HostReadinessStep{}
	for _, definition := range definitions {
		if definition.Kind != string(api.Machine) {
			continue
		}
		provision := definition.Family
		if slices.ContainsFunc(definition.Provides, func(provided reconciliation.Provision) bool {
			return provided.Kind == definition.Kind && provided.Object == definition.Object && provided.Name == FirewallPrepared
		}) {
			provision = FirewallPrepared
		}
		rank := slices.IndexFunc(readinessOrder, func(rule readinessRule) bool {
			return rule.provision == provision
		})
		if rank < 0 {
			continue
		}
		if steps[definition.Object] == nil {
			steps[definition.Object] = map[int][]HostReadinessStep{}
		}
		rule := readinessOrder[rank]
		steps[definition.Object][rank] = append(steps[definition.Object][rank], HostReadinessStep{
			Block: definition.ID, Provision: reconciliation.ObjectRef{Kind: definition.Kind, Object: definition.Object, Family: provision},
			Class: rule.class, Sources: slices.Clone(definition.Requires), Field: rule.field,
		})
	}
	chains := make(map[string]HostReadiness, len(steps))
	for host, ranked := range steps {
		chain := HostReadiness{Machine: host}
		for _, rank := range slices.Sorted(maps.Keys(ranked)) {
			candidates := ranked[rank]
			slices.SortFunc(candidates, func(a, b HostReadinessStep) int {
				return strings.Compare(a.Block, b.Block)
			})
			chain.Steps = append(chain.Steps, candidates...)
		}
		chains[host] = chain
	}
	return chains
}
