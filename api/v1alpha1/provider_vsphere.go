package v1alpha1

import (
	"fmt"
	"slices"
	"time"
)

func (p *VSphereProvider) backend() ProviderBackend {
	return ProviderBackend{
		Name:             "vsphere",
		Attachments:      commonAttachments(p.NetworkAttachments, func(a VSphereAttachment) NetworkAttachment { return a.NetworkAttachment }),
		RequiresUntagged: true,
		AllowsTagged:     true,
		DiskLimit:        59,
		Placements:       true,
		TemplateClone:    true,
		Install:          InstallBounds{Round: time.Hour, Margin: 24 * time.Minute},
		arm:              p,
	}
}

func (p *VSphereProvider) admit() error { return nil }

func (p *VSphereProvider) admitAttachments() error { return nil }

func (p *VSphereProvider) profiles() []MachineProfile { return p.MachineProfiles }

func (p *VSphereProvider) fixed() []any {
	var vcenters, placements []string
	for _, vc := range p.VCenters {
		vcenters = append(vcenters, vc.Name)
	}
	for _, pl := range p.Placements {
		placements = append(placements, pl.Name)
	}
	slices.Sort(vcenters)
	slices.Sort(placements)
	return []any{vcenters, placements}
}

func (p *VSphereProvider) references(*infrastructure) error { return nil }

func (p *VSphereProvider) secretRefs(check func(path, ref string, types ...string)) {
	for i, vc := range p.VCenters {
		check(fmt.Sprintf("vsphere.vcenters[%d].credentialsRef", i), vc.CredentialsRef, "usernamePassword")
		check(fmt.Sprintf("vsphere.vcenters[%d].trustBundleRef", i), vc.TrustBundleRef, "caBundle")
	}
}
