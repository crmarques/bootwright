package v1alpha1

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
)

func (g *infrastructure) member(cluster, ref string, openshift bool) (*MachineSpec, error) {
	m, ok := lookup[MachineSpec](g.index, Machine, ref)
	if !ok || m.OS.Uninstalled != nil || (m.OS.ClusterInstalled != nil) != openshift {
		return nil, errors.New("machineRef must select a Machine with the correct OS owner")
	}
	if prior := g.members[ref]; prior != "" {
		return nil, fmt.Errorf("machineRef already belongs to cluster %s", prior)
	}
	g.members[ref] = cluster
	return m, nil
}

type vCenterKey struct{ provider, center string }

func (g *infrastructure) validateCluster(name string, c *OpenShiftClusterSpec) error {
	var nets []string
	if c.Networking != nil {
		nets = c.Networking.MachineNetworkRefs
	}
	var attached []string
	for _, ref := range nets {
		if _, ok := lookup[NetworkSpec](g.index, Network, ref); !ok {
			return errors.New("spec.networking.machineNetworkRefs does not resolve")
		}
	}
	required := make(map[vCenterKey]bool)
	sites := make(map[[2]string]bool)
	var physical bool
	var bits int
	for i, node := range c.Nodes {
		m, err := g.member(name, node.MachineRef, true)
		if err != nil {
			return fmt.Errorf("spec.nodes[%d]: %w", i, err)
		}
		install := g.installNetworks[node.MachineRef]
		if bits != 0 && bits != install.ip.BitLen() {
			return fmt.Errorf("spec.nodes[%d] uses another IP family", i)
		}
		bits = install.ip.BitLen()
		network := install.network
		if len(nets) > 0 && !slices.Contains(nets, network) {
			return fmt.Errorf("spec.nodes[%d] install address is outside machineNetworkRefs", i)
		}
		if err := g.checkNodeNetwork(c, i, node.MachineRef); err != nil {
			return err
		}
		if !slices.Contains(attached, network) {
			attached = append(attached, network)
		}
		if c.Placement != nil {
			for _, rule := range c.Placement.Spread {
				if rule.Enforcement != "required" || rule.Across != "site" || rule.Role != node.Role {
					continue
				}
				key := [2]string{node.Role, m.SiteRef}
				if m.SiteRef == "" || sites[key] {
					return fmt.Errorf("spec.nodes[%d] requires a distinct site for this role", i)
				}
				sites[key] = true
			}
		}
		h := m.Hardware
		if h.HostRef != "" {
			physical = true
			continue
		}
		p, _ := lookup[MachineProviderSpec](g.index, MachineProvider, h.ProviderRef)
		if p.KubeVirt != nil && p.KubeVirt.HostClusterRef == name {
			return fmt.Errorf("spec.nodes[%d] cannot use its own cluster as the KubeVirt host", i)
		}
		profile := p.Profile(h.ProfileRef)
		if c.Security != nil && c.Security.DiskEncryption != nil {
			roles := c.Security.DiskEncryption.Roles
			if (len(roles) == 0 || slices.Contains(roles, node.Role)) && !profile.persistentTPM() {
				return fmt.Errorf("spec.nodes[%d] requires a persistent TPM for disk encryption", i)
			}
		}
		if p.VSphere != nil {
			for _, placement := range p.VSphere.Placements {
				if profile.PlacementRef == "" || placement.Name == profile.PlacementRef {
					required[vCenterKey{h.ProviderRef, placement.VCenterRef}] = true
				}
			}
		}
	}
	if c.Security != nil && c.Security.FIPS != nil && c.Security.FIPS.Enabled != nil && *c.Security.FIPS.Enabled {
		key, ok := lookup[SecretSpec](g.index, Secret, c.Install.NodeSSH.KeyPairRef)
		if ok && key.Generate != nil && (key.Generate.KeyType == nil || *key.Generate.KeyType == "ed25519") {
			return &codedError{"openshift.fips-key-incompatible", errors.New("spec.install.nodeSSH.keyPairRef requires a FIPS-compatible key; the installer refuses ssh-ed25519 in FIPS mode")}
		}
	}
	allVSphere := c.AllVSphereNodes(g.index)
	if err := c.checkVCenters(required, allVSphere); err != nil {
		return err
	}
	if c.EffectivePlatform(allVSphere) == PlatformVSphere {
		if _, err := c.VSphereDomain(g.index, func(ref string) string { return g.installNetworks[ref].ip.String() }); err != nil {
			return err
		}
	}
	if server, ok := c.Install.MediaServer(); ok {
		if err := g.server(ArtifactServer, server); err != nil {
			return err
		}
	} else if physical {
		return errors.New("spec.install.agent.redfishVirtualMedia.artifactServer is required for a BMC")
	}
	if r := c.Install.Registries; r != nil {
		if err := g.validateSources(OpenShiftCluster.ID(name), r.Sources); err != nil {
			return err
		}
	}
	if err := g.clients(c.Install.EgressProfileRef, c.Install.NTP); err != nil {
		return err
	}
	g.clusterNetworks[name] = attached
	return g.clusterAddresses(name, c, attached, bits)
}

func (c *OpenShiftClusterSpec) checkVCenters(required map[vCenterKey]bool, allVSphere bool) error {
	if c.EffectivePlatform(allVSphere) != PlatformVSphere {
		if c.Access != nil {
			return errors.New("spec.access.vCenterCredentials requires a vSphere cluster")
		}
		return nil
	}
	if !allVSphere || c.Access == nil || len(required) == 0 || len(c.Access.VCenterCredentials) != len(required) {
		return errors.New("spec.access.vCenterCredentials requires one entry for each vCenter used by this cluster")
	}
	for i, credential := range c.Access.VCenterCredentials {
		if !required[vCenterKey{credential.ProviderRef, credential.VCenterRef}] {
			return fmt.Errorf("spec.access.vCenterCredentials[%d] does not name a vCenter used by this cluster", i)
		}
	}
	return nil
}

func (g *infrastructure) clusterAddresses(name string, c *OpenShiftClusterSpec, nets []string, bits int) error {
	if bits != 0 {
		effective := clusterRanges(c.Networking, bits)
		if ovn := effective.OVNKubernetesConfig; ovn != nil && ovn.MTU != nil && *ovn.MTU <= 0 {
			return errors.New("spec.networking.ovnKubernetesConfig.mtu must be positive")
		}
		cidrs := slices.Clone(effective.ServiceNetwork)
		var seen []netip.Prefix
		for _, n := range effective.ClusterNetwork {
			if p, err := netip.ParsePrefix(n.CIDR); err == nil && (*n.HostPrefix < p.Bits() || *n.HostPrefix > bits) {
				return errors.New("spec.networking.clusterNetwork hostPrefix outside pod range")
			}
			if n.CIDR != "" {
				cidrs = append(cidrs, n.CIDR)
			}
		}
		for _, cidr := range cidrs {
			p, err := netip.ParsePrefix(cidr)
			if err != nil || p.Masked().String() != cidr || p.Addr().BitLen() != bits {
				return errors.New("spec.networking requires canonical prefixes of the node IP family")
			}
			if slices.ContainsFunc(seen, p.Overlaps) {
				return errors.New("spec.networking has overlapping pod or service networks")
			}
			seen = append(seen, p)
			for _, n := range g.networks {
				if slices.ContainsFunc(n.prefixes, p.Overlaps) {
					return &codedError{"networks.invalid", fmt.Errorf("spec.networking pod or service network overlaps Network/%s", n.name)}
				}
			}
		}
	}
	endpoints := c.Install.Endpoints
	if endpoints == nil {
		return nil
	}
	for i, e := range []*OpenShiftEndpoint{endpoints.API, endpoints.APIInternal, endpoints.Ingress} {
		if e == nil {
			continue
		}
		address := e.Address
		source := e.sourceType(len(c.Nodes) == 1)
		switch source {
		case "installer":
			if i == 1 { // This VIP shares the API reservation.
				continue
			}
			if _, err := g.reserve(OpenShiftCluster.ID(name), e.Address, func(n deploymentNetwork) bool { return slices.Contains(nets, n.name) }); err != nil {
				return fmt.Errorf("spec.install.endpoints: %w", err)
			}
		case "loadBalancer":
			if _, ok := lookup[LoadBalancerSpec](g.index, LoadBalancer, e.Source.LoadBalancerRef); !ok {
				return errors.New("spec.install.endpoints loadBalancerRef does not resolve")
			}
			address = e.resolve(g.index, false, "")
			if address == "" {
				return errors.New("spec.install.endpoints bindAddressRef must resolve to one load balancer address")
			}
		case "node":
			continue // The single node has already reserved its address.
		}
		ip, err := netip.ParseAddr(address)
		if err != nil || ip.BitLen() != bits {
			return errors.New("spec.install.endpoints address family must match the nodes")
		}
		// External endpoints can be outside the machine network. Reserve
		// reachable endpoints once so pools cannot overlap those addresses.
		if source == "external" || source == "loadBalancer" {
			owner := OpenShiftCluster.ID(name)
			if source == "loadBalancer" {
				owner = LoadBalancer.ID(e.Source.LoadBalancerRef)
			}
			if i == 1 && endpoints.API != nil {
				apiIP, _ := netip.ParseAddr(endpoints.API.Address)
				if ip == apiIP {
					continue
				}
			}
			for _, n := range g.networks {
				if slices.Contains(nets, n.name) && n.contains(ip) {
					if source == "loadBalancer" && g.claims[addressKey{n.name, ip}] == owner {
						continue
					}
					if _, err := g.reserve(owner, address, func(candidate deploymentNetwork) bool { return candidate.name == n.name }); err != nil {
						return fmt.Errorf("spec.install.endpoints: %w", err)
					}
				}
			}
		}
	}
	return nil
}

func (n NetworkSpec) effectiveMTU() int {
	if n.MTU != nil {
		return *n.MTU
	}
	return 1500
}

// Derive the family after the install address has been identified. Keep
// lower-level graph inspection read-only even when given authored objects.
func clusterRanges(input *OpenShiftNetworking, bits int) *OpenShiftNetworking {
	pod, service, host := "10.128.0.0/14", "172.30.0.0/16", 23
	if bits == 128 {
		pod, service, host = "fd01::/48", "fd02::/112", 64
	}
	var n OpenShiftNetworking
	if input != nil {
		n = *input
		n.ClusterNetwork = slices.Clone(input.ClusterNetwork)
	}
	if len(n.ServiceNetwork) == 0 {
		n.ServiceNetwork = []string{service}
	}
	if len(n.ClusterNetwork) == 0 {
		n.ClusterNetwork = []ClusterNetwork{{}}
	}
	for i := range n.ClusterNetwork {
		c := &n.ClusterNetwork[i]
		if c.CIDR == "" {
			c.CIDR = pod
		}
		setIfNil(&c.HostPrefix, host)
	}
	return &n
}
