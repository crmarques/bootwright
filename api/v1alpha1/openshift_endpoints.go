package v1alpha1

// ResolvedEndpoint is one slot after its source applies. A slot with no
// address keeps it empty.
type ResolvedEndpoint struct{ Source, Address string }

type ResolvedEndpoints struct{ API, APIInternal, Ingress ResolvedEndpoint }

// ResolveEndpoints turns each endpoint source into an address: the single
// node's install address for `node`, the named bind address for
// `loadBalancer`, and the literal for the others.
func (c *OpenShiftClusterSpec) ResolveEndpoints(index map[string]Object, nodeAddress string) ResolvedEndpoints {
	var slots OpenShiftEndpoints
	if c.Install.Endpoints != nil {
		slots = *c.Install.Endpoints
	}
	if slots.APIInternal == nil {
		slots.APIInternal = slots.API
	}
	single := len(c.Nodes) == 1
	slot := func(e *OpenShiftEndpoint) ResolvedEndpoint {
		return ResolvedEndpoint{e.sourceType(single), e.resolve(index, single, nodeAddress)}
	}
	return ResolvedEndpoints{slot(slots.API), slot(slots.APIInternal), slot(slots.Ingress)}
}

func (e *OpenShiftEndpoint) resolve(index map[string]Object, single bool, nodeAddress string) string {
	switch e.sourceType(single) {
	case "node":
		return nodeAddress
	case "loadBalancer":
		if e == nil || e.Source == nil {
			return ""
		}
		lb, ok := lookup[LoadBalancerSpec](index, LoadBalancer, e.Source.LoadBalancerRef)
		if !ok {
			return ""
		}
		address := ""
		for _, bind := range lb.BindAddresses {
			if e.Source.BindAddressRef == "" && len(lb.BindAddresses) == 1 || e.Source.BindAddressRef != "" && bind.Name == e.Source.BindAddressRef {
				address = bind.Address
			}
		}
		return address
	}
	if e == nil {
		return ""
	}
	return e.Address
}

// CanonicalEndpoints uses the implicit spelling of a default source and
// shared API endpoint. A distinct load balancer or bind reference still
// identifies a distinct owner, even when two current addresses agree.
func (c *OpenShiftClusterSpec) CanonicalEndpoints() *OpenShiftEndpoints {
	single := len(c.Nodes) == 1
	var implicit *OpenShiftEndpoint
	compact := func(e *OpenShiftEndpoint) *OpenShiftEndpoint {
		if e == nil {
			return nil
		}
		slot := *e
		if e.Source != nil && e.sourceType(single) == implicit.sourceType(single) && e.Source.LoadBalancerRef == "" && e.Source.BindAddressRef == "" {
			slot.Source = nil
		}
		if slot.Address == "" && slot.Source == nil {
			return nil
		}
		return &slot
	}
	if c.Install.Endpoints == nil {
		return nil
	}
	slots := *c.Install.Endpoints
	slots.API, slots.APIInternal, slots.Ingress = compact(slots.API), compact(slots.APIInternal), compact(slots.Ingress)
	if slots.APIInternal != nil && slots.API != nil && slots.API.Address == slots.APIInternal.Address {
		a, b := slots.API.Source, slots.APIInternal.Source
		if a == b || a != nil && b != nil && *a == *b {
			slots.APIInternal = nil
		}
	}
	if slots == (OpenShiftEndpoints{}) {
		return nil
	}
	return &slots
}
