package v1alpha1

import (
	"fmt"
	"time"
)

func (p *LibvirtProvider) backend() ProviderBackend {
	return ProviderBackend{
		Name:            "libvirt",
		Attachments:     commonAttachments(p.NetworkAttachments, func(a LibvirtAttachment) NetworkAttachment { return a.NetworkAttachment }),
		ManagesNetworks: true,
		AllowsTagged:    true,
		DiskLimit:       7,
		DiskMedia:       true,
		Install:         InstallBounds{Round: 10 * time.Minute, Margin: 11 * time.Minute},
		AssignsMAC:      true,
		arm:             p,
	}
}

func (p *LibvirtProvider) admit() error { return nil }

func (p *LibvirtProvider) admitAttachments() error {
	for i, a := range p.NetworkAttachments {
		if !bridgeName.MatchString(a.Bridge) {
			return fmt.Errorf("spec.libvirt.networkAttachments[%d].bridge requires a valid host bridge", i)
		}
	}
	return nil
}

func (p *LibvirtProvider) profiles() []MachineProfile { return p.MachineProfiles }

func (p *LibvirtProvider) fixed() []any { return []any{p.MachineRef} }

func (p *LibvirtProvider) references(g *infrastructure) error {
	_, err := g.host(p.MachineRef)
	return err
}

func (p *LibvirtProvider) secretRefs(func(path, ref string, types ...string)) {}
