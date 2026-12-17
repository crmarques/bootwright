package v1alpha1

func (p *BaremetalProvider) backend() ProviderBackend {
	return ProviderBackend{
		Name:         "baremetal",
		Attachments:  p.NetworkAttachments,
		AllowsTagged: true,
		arm:          p,
	}
}

func (p *BaremetalProvider) admit() error { return nil }

func (p *BaremetalProvider) admitAttachments() error { return nil }

func (p *BaremetalProvider) profiles() []MachineProfile { return nil }
