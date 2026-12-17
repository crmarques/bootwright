package v1alpha1

func (p *BaremetalProvider) backend() ProviderBackend {
	return ProviderBackend{
		Name:        "baremetal",
		Attachments: p.NetworkAttachments,
	}
}
