package v1alpha1

// Platform names of the installer's install-config.
const (
	PlatformNone      = "none"
	PlatformBaremetal = "baremetal"
	PlatformVSphere   = "vsphere"
)

// Switched off until the installer inputs and the vCenter Secret of a
// vSphere cluster exist (OPENSHIFT-49).
var vsphereInstallable = false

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
