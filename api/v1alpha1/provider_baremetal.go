package v1alpha1

func (p *BaremetalProvider) backend() ProviderBackend {
	return ProviderBackend{
		Name:               "baremetal",
		Attachments:        p.NetworkAttachments,
		SeparateAllocation: true,
		AllowsTagged:       true,
		arm:                p,
	}
}

func (p *BaremetalProvider) admit() error { return nil }

func (p *BaremetalProvider) admitAttachments() error { return nil }

func (p *BaremetalProvider) profiles() []MachineProfile { return nil }

func (p *BaremetalProvider) fixed() []any { return nil }

func (p *BaremetalProvider) references(*infrastructure) error { return nil }

func (p *BaremetalProvider) secretRefs(check func(path, ref string, types ...string)) {
	if p.Defaults == nil || p.Defaults.BMC == nil {
		return
	}
	check("baremetal.defaults.bmc.credentialsRef", p.Defaults.BMC.CredentialsRef, "usernamePassword")
	if t := p.Defaults.BMC.TLS; t != nil {
		check("baremetal.defaults.bmc.tls.trustBundleRef", t.TrustBundleRef, "caBundle")
	}
}
