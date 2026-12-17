package v1alpha1

import (
	"errors"
	"slices"
)

// ProviderBackend states what the selected MachineProvider arm is and can do.
type ProviderBackend struct {
	Name        string
	Attachments []NetworkAttachment
	// SeparateAllocation: machines take their hardware from a BareMetalHost.
	SeparateAllocation bool
	// ManagesNetworks: the provider's own Networks attach as NICs.
	ManagesNetworks  bool
	RequiresUntagged bool
	AllowsTagged     bool
	DiskLimit        int
	Placements       bool
	PersistentTPM    bool
	DiskMedia        bool
	// AssignsMAC: the provider, not the declaration, chooses each NIC MAC.
	AssignsMAC    bool
	TemplateClone bool
	// Install: the boot allowance and controller margin of one install round.
	Install InstallBounds
	arm     providerArm
}

// The arm methods avoid the name validate so the decoder never runs them.
type providerArm interface {
	admit() error
	admitAttachments() error
	profiles() []MachineProfile
	references(g *infrastructure) error
	secretRefs(check func(path, ref string, types ...string))
	fixed() []any
}

// Immutable lists the arm's immutable fields: the arm, every attachment name
// and the arm's own immutable values. Keyed lists are sorted by name.
func (b ProviderBackend) Immutable() []any {
	names := make([]string, 0, len(b.Attachments))
	for _, a := range b.Attachments {
		names = append(names, a.Name)
	}
	slices.Sort(names)
	return append([]any{b.Name, names}, b.arm.fixed()...)
}

// Backend is the only switch over the closed MachineProvider union; a new
// substrate adds one case here and one provider_<arm>.go file.
func (s MachineProviderSpec) Backend() (ProviderBackend, error) {
	if !exactlyOne(s.Baremetal != nil, s.Libvirt != nil, s.VSphere != nil, s.KubeVirt != nil) {
		return ProviderBackend{}, errors.New("spec requires exactly one of baremetal, libvirt, vsphere or kubevirt")
	}
	switch {
	case s.Baremetal != nil:
		return s.Baremetal.backend(), nil
	case s.Libvirt != nil:
		return s.Libvirt.backend(), nil
	case s.VSphere != nil:
		return s.VSphere.backend(), nil
	default:
		return s.KubeVirt.backend(), nil
	}
}

func commonAttachments[T any](items []T, view func(T) NetworkAttachment) []NetworkAttachment {
	var out []NetworkAttachment
	for _, a := range items {
		out = append(out, view(a))
	}
	return out
}
