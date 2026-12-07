package addons

import (
	"fmt"
	"slices"
)

func validateSharedIdentities(cluster string, members []selectedMember, add selectionReporter) {
	seen := make(map[string]bool, len(members))
	var earlier []selectedMember
	for _, m := range members {
		if m.shadows {
			add(m, "api.invariant", fmt.Sprintf("ClusterAddon/%s has the name of built-in package %s", m.name, m.name), fmt.Sprintf("rename ClusterAddon/%s; bootwright catalog add-ons list names the built-in packages", m.name))
			continue
		}
		subject := m.subject()
		if m.pkg == nil || seen[subject] {
			continue
		}
		for _, other := range earlier {
			for _, shared := range sharedIdentities(m, other) {
				add(m, "api.invariant", fmt.Sprintf("%s uses %s %s, which %s also uses on OpenShiftCluster/%s", subject, shared.what, shared.name, other.subject(), cluster), shared.remedy(m, other))
			}
		}
		seen[subject] = true
		earlier = append(earlier, m)
	}
}

type sharedIdentity struct{ what, name, kind string }

func (s sharedIdentity) remedy(m, other selectedMember) string {
	switch s.kind {
	case "namespace":
		if m.authored && m.pkg.OLM != nil && m.pkg.OLM.Namespace == s.name {
			return fmt.Sprintf("set olm.namespace.name of %s to a namespace that no other package or add-on selected for the cluster uses", m.subject())
		}
		return fmt.Sprintf("select one of %s and %s for the cluster to give namespace %s one owner", m.subject(), other.subject(), s.name)
	case "package":
		return fmt.Sprintf("select one of %s and %s for the cluster, because OLM package %s installs once", m.subject(), other.subject(), s.name)
	}
	base, owner := "olm.", m.subject()
	if !m.authored {
		base, owner = "spec.packages."+m.name+".subscription.", "ClusterAddonBinding/"+m.binding
	}
	if s.kind == "source" {
		if m.authored {
			base += "subscription."
		}
		return fmt.Sprintf("set %ssource of %s to a catalog that no other add-on selected for the cluster owns", base, owner)
	}
	remedy := fmt.Sprintf("set %scatalogSource.name of %s to a CatalogSource name that no other package or add-on selected for the cluster uses", base, owner)
	if !m.authored {
		remedy += fmt.Sprintf("; set %ssource to that name or omit it", base)
	}
	return remedy
}

func selectionNamespaces(pkg *Package) []string {
	names := slices.Clone(pkg.PlacementNamespaces)
	if pkg.OLM != nil {
		names = append(names, pkg.OLM.Namespace)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func sharedIdentities(m, other selectedMember) []sharedIdentity {
	var shared []sharedIdentity
	otherNamespaces := selectionNamespaces(other.pkg)
	for _, namespace := range selectionNamespaces(m.pkg) {
		if namespace != "" && slices.Contains(otherNamespaces, namespace) {
			shared = append(shared, sharedIdentity{"namespace", namespace, "namespace"})
		}
	}
	if m.pkg.OLM == nil || other.pkg.OLM == nil {
		return shared
	}
	if m.pkg.OLM.Package == other.pkg.OLM.Package {
		shared = append(shared, sharedIdentity{"OLM package", m.pkg.OLM.Package, "package"})
	}

	subscription, otherSubscription := m.config.Get("subscription"), other.config.Get("subscription")
	owned, otherOwned := subscription.Get("catalogSource", "name").Text(), otherSubscription.Get("catalogSource", "name").Text()
	authored := m.authored || other.authored
	switch {
	case owned != "" && owned == otherOwned:
		shared = append(shared, sharedIdentity{"CatalogSource", owned, "catalog"})
	case authored && owned != "" && owned == otherSubscription.Get("source").Text():
		shared = append(shared, sharedIdentity{"CatalogSource", owned, "catalog"})
	case authored && otherOwned != "" && otherOwned == subscription.Get("source").Text():
		shared = append(shared, sharedIdentity{"CatalogSource", otherOwned, "source"})
	}
	return shared
}
