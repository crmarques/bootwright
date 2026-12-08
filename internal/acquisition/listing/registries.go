package listing

import (
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/acquisition"
)

type registryHost struct{ kind, host string }

var quayDeliveryHosts = []registryHost{
	{"registry blob host", "cdn.quay.io"}, {"registry blob host", "cdn01.quay.io"}, {"registry blob host", "cdn02.quay.io"}, {"registry blob host", "cdn03.quay.io"},
	{"registry blob host", "cdn04.quay.io"}, {"registry blob host", "cdn05.quay.io"}, {"registry blob host", "cdn06.quay.io"},
}

var registryCompanions = map[string][]registryHost{
	"docker.io": {{"registry endpoint", "registry-1.docker.io"}, {"registry token service", "auth.docker.io"}, {"registry blob host", "production.cloudfront.docker.com"}},
	"quay.io":   quayDeliveryHosts,
	"registry.access.redhat.com": append(slices.Clone(quayDeliveryHosts),
		registryHost{"registry signature store", "access.redhat.com"}),
	"registry.redhat.io": quayDeliveryHosts,
	"icr.io":             {{"registry blob host", "dd2.icr.io"}},
}

func CompanionHosts(registry string) []string {
	var hosts []string
	for _, companion := range registryCompanions[registry] {
		hosts = append(hosts, companion.host)
	}
	return hosts
}

func withRegistryHosts(facts []acquisition.Fact, declared acquisition.Declared) []acquisition.Fact {
	type key struct {
		kind, host string
		class      acquisition.Class
	}
	companions := map[key]*acquisition.Fact{}
	consumers := map[key][]string{}
	var order []key
	for _, fact := range facts {
		registryClass, _ := acquisition.Classify(fact.Registry, declared)
		for _, companion := range registryCompanions[fact.Registry] {
			class, _ := acquisition.Classify(companion.host, declared)
			if companion.kind == "registry blob host" && registryClass == acquisition.ClassVendor && class == acquisition.ClassPublic {
				class = acquisition.ClassVendorDelivery
			}
			name := key{companion.kind, companion.host, class}
			existing, seen := companions[name]
			if !seen {
				existing = &acquisition.Fact{Kind: companion.kind, Artifact: companion.host, Origin: companion.host, Class: class, Route: acquisition.RouteDirect, Verification: acquisition.VerifyTLS}
				companions[name] = existing
				order = append(order, name)
			}
			for _, machine := range fact.Machines {
				if !slices.Contains(existing.Machines, machine) {
					existing.Machines = append(existing.Machines, machine)
				}
			}
			consumers[name] = append(consumers[name], fact.Consumer)
		}
	}
	for _, name := range order {
		slices.Sort(consumers[name])
		companions[name].Consumer = strings.Join(slices.Compact(consumers[name]), ", ")
		facts = append(facts, *companions[name])
	}
	return facts
}
