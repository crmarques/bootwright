package v1alpha1

import (
	"errors"
	"fmt"
	"net/netip"
)

// Platform names of the installer's install-config.
const (
	PlatformNone      = "none"
	PlatformBaremetal = "baremetal"
	PlatformVSphere   = "vsphere"
)

// VSphereDomain is the one failure domain of a vSphere cluster.
type VSphereDomain struct {
	VCenter        VCenter
	Placement      VSpherePlacement
	Portgroup      string
	CredentialsRef string
}

func platformUnsupported(i int, reason string) error {
	return &codedError{"openshift.platform-unsupported", fmt.Errorf("spec.nodes[%d] %s; a vSphere cluster installs on one placement and one portgroup", i, reason)}
}

// VSphereDomain resolves the vCenter, placement and install portgroup that
// every node shares (OPENSHIFT-60). install returns a node's install address.
func (c *OpenShiftClusterSpec) VSphereDomain(index map[string]Object, install func(machineRef string) string) (VSphereDomain, error) {
	var out VSphereDomain
	provider := ""
	for i, node := range c.Nodes {
		m, ok := lookup[MachineSpec](index, Machine, node.MachineRef)
		if !ok || m.Hardware == nil || m.Hardware.HostRef != "" {
			return out, platformUnsupported(i, "is not a vSphere machine")
		}
		p, ok := lookup[MachineProviderSpec](index, MachineProvider, m.Hardware.ProviderRef)
		if !ok || p.VSphere == nil {
			return out, platformUnsupported(i, "is not a vSphere machine")
		}
		place, ok := p.VSphere.placement(p.Profile(m.Hardware.ProfileRef))
		if !ok {
			return out, platformUnsupported(i, "has no single placement")
		}
		center, ok := p.VSphere.vCenter(place.VCenterRef)
		if !ok {
			return out, platformUnsupported(i, "names no vCenter")
		}
		portgroup, ok := p.VSphere.installPortgroup(index, m.Hardware.NICs, install(node.MachineRef))
		if !ok {
			return out, platformUnsupported(i, "has no install address on the untagged network of one portgroup")
		}
		if i == 0 {
			provider, out = m.Hardware.ProviderRef, VSphereDomain{VCenter: center, Placement: place, Portgroup: portgroup}
			continue
		}
		if provider != m.Hardware.ProviderRef || place.Name != out.Placement.Name {
			return out, platformUnsupported(i, "uses another placement than spec.nodes[0]")
		}
		if portgroup != out.Portgroup {
			return out, platformUnsupported(i, "has its install address on another portgroup than spec.nodes[0]")
		}
	}
	if c.Access != nil {
		for _, credential := range c.Access.VCenterCredentials {
			if credential.ProviderRef == provider && credential.VCenterRef == out.VCenter.Name {
				out.CredentialsRef = credential.CredentialsRef
			}
		}
	}
	if provider == "" || out.CredentialsRef == "" {
		return out, errors.New("spec.access.vCenterCredentials requires one entry for each vCenter used by this cluster")
	}
	return out, nil
}

func (p *VSphereProvider) placement(profile *MachineProfile) (VSpherePlacement, bool) {
	ref := ""
	if profile != nil {
		ref = profile.PlacementRef
	}
	if ref == "" && len(p.Placements) == 1 {
		return p.Placements[0], true
	}
	for _, place := range p.Placements {
		if ref != "" && place.Name == ref {
			return place, true
		}
	}
	return VSpherePlacement{}, false
}

func (p *VSphereProvider) vCenter(name string) (VCenter, bool) {
	for _, vc := range p.VCenters {
		if vc.Name == name {
			return vc, true
		}
	}
	return VCenter{}, false
}

// A machine that the cluster creates gets only the portgroup, so the install
// network must reach it untagged.
func (p *VSphereProvider) installPortgroup(index map[string]Object, nics []MachineNIC, address string) (string, bool) {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return "", false
	}
	found := ""
	for _, nic := range nics {
		for _, a := range p.NetworkAttachments {
			if nic.AttachmentRef != a.Name && (nic.AttachmentRef != "" || len(p.NetworkAttachments) != 1) {
				continue
			}
			n, ok := lookup[NetworkSpec](index, Network, a.UntaggedNetworkRef)
			if !ok || !n.holds(ip) {
				continue
			}
			if found != "" && found != a.Portgroup {
				return "", false
			}
			found = a.Portgroup
		}
	}
	return found, found != ""
}

func (s NetworkSpec) holds(ip netip.Addr) bool {
	for _, subnet := range []*Subnet{s.IPv4, s.IPv6} {
		if subnet == nil {
			continue
		}
		if prefix, err := netip.ParsePrefix(subnet.CIDR); err == nil && prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (s OpenShiftInstall) explicitPlatform() string {
	switch p := s.Platform; {
	case p == nil:
		return ""
	case p.VSphere != nil:
		return PlatformVSphere
	case p.None != nil:
		return PlatformNone
	case p.Baremetal != nil:
		return PlatformBaremetal
	}
	return ""
}

// EffectivePlatform is the one platform that validation and the installer
// inputs share: the declared platform, else none for a single node or an
// endpoint that the installer does not hold, else vsphere for guests of
// vCenter only, else baremetal.
func (c *OpenShiftClusterSpec) EffectivePlatform(allVSphere bool) string {
	if p := c.Install.explicitPlatform(); p != "" {
		return p
	}
	single := len(c.Nodes) == 1
	var api *OpenShiftEndpoint
	if c.Install.Endpoints != nil {
		api = c.Install.Endpoints.API
	}
	if single || api.sourceType(false) != "installer" {
		return PlatformNone
	}
	if allVSphere {
		return PlatformVSphere
	}
	return PlatformBaremetal
}

// AllVSphereNodes reports whether every node is a guest of a vSphere provider.
func (c *OpenShiftClusterSpec) AllVSphereNodes(index map[string]Object) bool {
	for _, node := range c.Nodes {
		m, ok := lookup[MachineSpec](index, Machine, node.MachineRef)
		if !ok || m.Hardware == nil || m.Hardware.HostRef != "" {
			return false
		}
		if p, ok := lookup[MachineProviderSpec](index, MachineProvider, m.Hardware.ProviderRef); !ok || p.VSphere == nil {
			return false
		}
	}
	return true
}
