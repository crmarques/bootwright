package v1alpha1

func (p *VSphereProvider) backend() ProviderBackend {
	return ProviderBackend{
		Name:        "vsphere",
		Attachments: commonAttachments(p.NetworkAttachments, func(a VSphereAttachment) NetworkAttachment { return a.NetworkAttachment }),
	}
}
