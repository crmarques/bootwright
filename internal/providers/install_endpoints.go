package providers

import api "github.com/crmarques/bootwright/api/v1alpha1"

// A slot without an address is not checked. Only the virtual IPs that the
// installer itself holds can answer before the first boot, so only those are
// probed.
func installEndpoints(resolved api.ResolvedEndpoints, zone string) ([]object, []object) {
	endpoints, vips := []object{}, []object{}
	for _, slot := range []struct {
		name string
		api.ResolvedEndpoint
	}{
		{"api." + zone, resolved.API},
		{"api-int." + zone, resolved.APIInternal},
		{"console-openshift-console.apps." + zone, resolved.Ingress},
	} {
		if slot.Address != "" {
			endpoints = append(endpoints, object{"name": slot.name, "address": slot.Address})
		}
	}
	for _, slot := range []struct {
		name string
		api.ResolvedEndpoint
	}{{"api", resolved.API}, {"ingress", resolved.Ingress}} {
		if slot.Source == "installer" && slot.Address != "" {
			vips = append(vips, object{"slot": slot.name, "address": slot.Address, "bridge": ""})
		}
	}
	return endpoints, vips
}
