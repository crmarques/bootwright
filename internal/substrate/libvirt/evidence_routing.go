package libvirt

type RoutingEvidence struct {
	Answered   bool   `json:"answered"`
	Enabled    bool   `json:"enabled"`
	Forwarding bool   `json:"forwarding"`
	Loaded     bool   `json:"loaded"`
	Name       string `json:"name"`
	Owned      bool   `json:"owned"`
	Present    bool   `json:"present"`
	State      string `json:"state"`
	Table      string `json:"table"`
}

const routingRemedy = "repeat the apply to restore the owned routing unit and its table; remove any nftables table of its name that another tool created"

func (e RoutingEvidence) holdsAnything() bool {
	return e.Present || e.Owned || e.Enabled || e.Loaded || e.State != "" || e.Table != ""
}

func matchRouting(observed RoutingEvidence, request HostRequest, running bool) error {
	if !observed.Answered || observed.Name != request.RoutingUnit {
		return libvirtEvidenceMismatch.Fail("the provider host evidence does not prove its frozen routing unit", routingRemedy)
	}
	if request.Routing == nil {
		if observed.holdsAnything() {
			return libvirtHostDrifted.Fail("the provider host still holds a routing unit or table its request no longer wants", routingRemedy)
		}
		return nil
	}
	if !observed.Present || !observed.Owned || !observed.Enabled {
		return libvirtHostDrifted.Fail("the provider's routing unit is not owned and enabled", routingRemedy)
	}
	if !running {
		return nil
	}
	if observed.State != "active" || observed.Table != RoutingTable(request.RoutingUnit) || !observed.Loaded {
		return libvirtHostDrifted.Fail("the provider's routing unit is not active with exactly its frozen table loaded", routingRemedy)
	}
	if request.Routing.Forwarding && !observed.Forwarding {
		return libvirtHostDrifted.Fail("the provider host does not forward IPv4, which its routed and translated VLAN legs need", routingRemedy)
	}
	return nil
}

func routingAbsent(observed RoutingEvidence) error {
	if observed.Name != "" && !observed.Answered || observed.holdsAnything() {
		return libvirtRemovalIncomplete.Fail("the provider host removal evidence does not prove its routing unit and table gone", "")
	}
	return nil
}

func routingOwned(observed RoutingEvidence) (bool, error) {
	if !observed.Present && observed.Table == "" {
		return false, nil
	}
	if !observed.Answered || !observed.Owned {
		return false, libvirtOwnershipConflict.Fail("a routing unit or nftables table of the provider's name exists without this provider's ownership", "")
	}
	return true, nil
}
