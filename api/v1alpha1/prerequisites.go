package v1alpha1

// Follow typed references only. A vendor document, free-form value or name
// inside a profile cannot introduce a dependency on an unrelated object.
func (g *infrastructure) prerequisites(o Object) []string {
	deps := g.secrets[o.Identity()]
	add := func(k Kind, names ...string) {
		for _, name := range names {
			if name != "" {
				deps = append(deps, string(k)+"/"+name)
			}
		}
	}
	for _, route := range g.imageSources[o.Identity()] {
		for _, pull := range route.Attempts {
			add(Registry, pull.RegistryRef)
		}
	}
	clients := func(profile string, ntp []ServerReference) {
		add(EgressProfile, profile)
		for _, r := range ntp {
			add(NTPServer, r.ServerRef)
		}
	}
	if m := serviceBinding(o); m != nil {
		add(Machine, m.MachineRef)
	}
	switch s := o.Spec.(type) {
	case *SecretSpec:
		if c := s.Generate; c != nil {
			add(Secret, c.AuthorityRefs...)
			if c.IssuerRef != nil {
				add(Secret, *c.IssuerRef)
			}
		}
	case *MachineNetworkConfigSpec:
		for _, r := range s.DNS {
			add(DNSServer, r.ServerRef)
		}
	case *NetworkSpec:
		if l := s.Libvirt; l != nil {
			add(MachineProvider, l.ProviderRef)
			add(Network, l.TaggedNetworkRefs...)
			// Routing is symmetric and belongs to the hypervisor. A
			// reverse route does not create a lifecycle dependency.
		}
	case *MachineProviderSpec:
		if l := s.Libvirt; l != nil {
			add(Machine, l.MachineRef)
		}
		if k := s.KubeVirt; k != nil {
			add(Secret, k.KubeconfigRef)
		}
	case *BareMetalHostSpec:
		add(MachineProvider, s.ProviderRef)
	case *EgressProfileSpec:
		add(Proxy, s.ProxyRef)
	case *MachineSpec:
		clients(s.EgressProfileRef, nil)
		if n := s.Network; n != nil {
			add(MachineNetworkConfig, n.ConfigRef)
		}
		if h := s.Hardware; h != nil {
			add(MachineImage, h.MaintenanceImageRef)
			if h.ProviderRef != "" {
				for _, n := range g.networks {
					if l := n.spec.Libvirt; l != nil && l.ProviderRef == h.ProviderRef {
						add(Network, n.name)
					}
				}
			}
		}
		for claim, owner := range g.claims {
			if owner == o.Identity() {
				add(Network, claim.network)
			}
		}
		if i := s.OS.Install; i != nil {
			add(MachineInstallProfile, i.ProfileRef)
			if g.lifecycleKey != nil {
				add(Secret, g.lifecycleKey.KeyPairRef)
			}
		}
	case *MachineInstallProfileSpec:
		clients(s.EgressProfileRef, s.NTP)
		if i := s.Installer; i != nil {
			add(MachineImage, i.ImageRef)
			add(ArtifactServer, i.ArtifactServer.ServerRef)
		}
		if sub := s.Subscription; sub != nil {
			add(Entitlement, sub.EntitlementRef)
		}
	case *OpenShiftClusterSpec:
		i := s.Install
		clients(i.EgressProfileRef, i.NTP)
		if a := i.Agent; a != nil && a.RedfishVirtualMedia != nil {
			add(ArtifactServer, a.RedfishVirtualMedia.ArtifactServer.ServerRef)
		}
		if endpoints := i.Endpoints; endpoints != nil {
			for _, e := range []*OpenShiftEndpoint{endpoints.API, endpoints.APIInternal, endpoints.Ingress} {
				if e != nil && e.Source != nil {
					add(LoadBalancer, e.Source.LoadBalancerRef)
				}
			}
		}
		if s.Networking != nil {
			add(Network, s.Networking.MachineNetworkRefs...)
		}
		if s.Access != nil {
			for _, c := range s.Access.VCenterCredentials {
				add(MachineProvider, c.ProviderRef)
			}
		}
	case *CephClusterSpec:
		clients(s.Networking.EgressProfileRef, nil)
		add(Network, s.Networking.PublicNetworkRefs...)
		add(Network, s.Networking.ClusterNetworkRefs...)
		add(Secret, s.Access.SSH.KeyPairRef, s.Access.Dashboard.AdminRef, s.Access.MonitoringRef, s.Access.GrafanaRef)
		for _, svc := range s.Orchestration.ServiceSecrets {
			add(Secret, svc.SecretRef)
		}
		if a := s.Access.Dashboard.OIDC; a != nil {
			add(OIDCProvider, a.ProviderRef)
			add(Secret, a.ClientSecretRef, a.CookieSecretRef)
		}
	case *CephPoolSpec:
		add(CephPlacementPolicy, s.PlacementPolicyRef)
	case *CephRBDImageSpec:
		add(CephPool, s.PoolRef, s.DataPoolRef)
	case *CephClientSpec:
		add(CephPool, s.PoolRef)
		add(CephFilesystem, s.FilesystemRef)
		add(CephSubvolume, s.SubvolumeRef)
	case *CephSubvolumeSpec:
		add(CephFilesystem, s.FilesystemRef)
		add(CephPool, s.PoolLayoutRef)
	case *CephObjectGatewaySpec:
		if p := s.Pools; p != nil {
			add(CephPool, p.IndexPoolRef, p.DataPoolRef, p.DataExtraPoolRef)
		}
		if a := s.Authentication; a != nil {
			if a.LDAP != nil {
				add(LDAPServer, a.LDAP.ServerRef)
			}
			if a.STS != nil {
				add(Secret, a.STS.KeyRef)
			}
		}
	case *CephObjectUserSpec:
		add(Secret, s.AccessKeyRef)
	case *CephNFSExportSpec:
		add(CephFilesystem, s.FilesystemRef)
		add(CephSubvolume, s.SubvolumeRef)
	case *CephSMBResourceSpec:
		add(CephSMBResource, s.SMBClusterRef)
		// ValidateCeph resolved each native source before dependency expansion.
		sources, _ := s.sources(g.index)
		add(CephSMBResource, sources...)
		add(CephFilesystem, s.FilesystemRef)
		add(CephSubvolume, s.SubvolumeRef)
		for _, v := range s.Secrets {
			add(Secret, v.SecretRef)
		}
	case *CephNVMeoFSubsystemSpec:
		for _, ns := range s.Namespaces {
			add(CephRBDImage, ns.ImageRef)
		}
	case *CephReplicationSpec:
		add(CephCluster, s.PeerClusterRef)
		for _, p := range s.PoolPairs {
			add(CephPool, p.PoolRef, p.PeerPoolRef)
			add(CephRBDImage, p.ImageRefs...)
			if p.Mode == "pool" {
				for _, obj := range g.index {
					if image, ok := obj.Spec.(*CephRBDImageSpec); ok && image.ClusterRef == s.ClusterRef && image.PoolRef == p.PoolRef {
						add(CephRBDImage, obj.Metadata.Name)
					}
				}
			}
		}
	case *GitServerSpec:
		if s.Managed != nil {
			add(Secret, s.Managed.ManagementTokenRef)
		}
		if e := s.External; e != nil {
			add(Secret, e.ReadCredentialsRef, e.WriteCredentialsRef, e.TrustBundleRef)
		}
	case *GitRepositorySpec:
		add(GitServer, s.ServerRef)
	case *GitOpsBindingSpec:
		add(GitRepository, s.RepositoryRef)
		add(Secret, s.ReadCredentialsRef)
	}
	return deps
}
