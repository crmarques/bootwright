package v1alpha1

func (p *VSphereProvider) backend() ProviderBackend {
	return ProviderBackend{
		Name:             "vsphere",
		Attachments:      commonAttachments(p.NetworkAttachments, func(a VSphereAttachment) NetworkAttachment { return a.NetworkAttachment }),
		RequiresUntagged: true,
		AllowsTagged:     true,
		DiskLimit:        59,
		Placements:       true,
		TemplateClone:    true,
		arm:              p,
	}
}

func (p *VSphereProvider) admit() error { return nil }

func (p *VSphereProvider) admitAttachments() error { return nil }

func (p *VSphereProvider) profiles() []MachineProfile { return p.MachineProfiles }

func (p *VSphereProvider) references(*infrastructure) error { return nil }
