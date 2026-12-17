package v1alpha1

func (p *LibvirtProvider) backend() ProviderBackend {
	return ProviderBackend{
		Name:        "libvirt",
		Attachments: commonAttachments(p.NetworkAttachments, func(a LibvirtAttachment) NetworkAttachment { return a.NetworkAttachment }),
	}
}
