package v1alpha1

func (p *KubeVirtProvider) backend() ProviderBackend {
	return ProviderBackend{
		Name:        "kubevirt",
		Attachments: commonAttachments(p.NetworkAttachments, func(a KubeVirtAttachment) NetworkAttachment { return a.NetworkAttachment }),
	}
}
