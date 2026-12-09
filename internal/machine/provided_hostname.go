package machine

import api "github.com/crmarques/bootwright/api/v1alpha1"

const ProvidedHostnameFamily = "os-provided-hostname"

func ProvidedHostnameRequested(object api.Object) bool {
	return object.Spec().Get("os", "provided", "hostname").Present()
}

func ProvidedHostname(object api.Object, controller string) string {
	if !ProvidedHostnameRequested(object) || !api.MachineProvided(object) || object.Name() == controller {
		return ""
	}
	entry, found := object.Spec().Get("network", "addresses").Named("name", "fqdn")
	if !found || entry.Get("address").Text() == "" {
		return ""
	}
	if _, err := PlacementFor(object, controller); err != nil {
		return ""
	}
	return entry.Get("address").Text()
}

func validateProvidedHostname(object api.Object, catalog api.Catalog) []api.Issue {
	if !ProvidedHostnameRequested(object) {
		return nil
	}
	const field = "$.spec.os.provided.hostname"
	controller := ControllerName(catalog)
	if object.Name() == controller {
		return []api.Issue{invariant(field, "provided hostname adjustment renames a remote Machine; the controller keeps its own hostname", "remove spec.os.provided.hostname")}
	}
	if entry, found := object.Spec().Get("network", "addresses").Named("name", "fqdn"); !found || entry.Get("address").Text() == "" {
		return []api.Issue{invariant(field, "provided hostname adjustment sets the Machine's fqdn address, and the Machine has none", "add an address named fqdn under spec.network.addresses")}
	}
	if _, err := PlacementFor(object, controller); err != nil {
		return []api.Issue{invariant(field, "provided hostname adjustment requires pinned lifecycle SSH access", "author spec.access.lifecycle or a pinned root login in spec.access.ssh")}
	}
	return nil
}
