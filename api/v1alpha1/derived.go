package v1alpha1

import (
	"cmp"
	"net/netip"
	"strings"
)

// ApplyDerivedDefaults fills only unambiguous choices on effective objects
// after graph validation. It never changes the authored tree.
func ApplyDerivedDefaults(objects []Object) {
	providers := map[string]*MachineProviderSpec{}
	attachments := map[string][]string{}
	filesystems := map[string]*CephFilesystemSpec{}
	var clusters string
	for _, o := range objects {
		switch s := o.Spec.(type) {
		case *EnvironmentSpec:
			clusters = cmp.Or(s.Domains.Clusters, s.Domains.Base)
		case *CephFilesystemSpec:
			filesystems[o.Metadata.Name] = s
		case *MachineProviderSpec:
			name := o.Metadata.Name
			providers[name] = s
			for _, a := range s.attachments() {
				attachments[name] = append(attachments[name], a.Name)
			}
		case *NetworkSpec:
			if v := s.Libvirt; v != nil {
				attachments[v.ProviderRef] = append(attachments[v.ProviderRef], o.Metadata.Name)
			}
		}
	}
	for _, o := range objects {
		switch s := o.Spec.(type) {
		case *NetworkSpec:
			if s.Libvirt != nil && s.Libvirt.HostAddress == "" {
				if ip, _ := s.LibvirtAddress(); ip.IsValid() {
					s.Libvirt.HostAddress = ip.String()
				}
			}
		case *CephFilesystemSpec:
			for i := range s.SubvolumeGroups {
				g := &s.SubvolumeGroups[i]
				g.PoolLayoutRef = cmp.Or(g.PoolLayoutRef, s.DefaultDataPoolRef)
			}
		case *CephSubvolumeSpec:
			if fs := filesystems[s.FilesystemRef]; fs != nil && s.PoolLayoutRef == "" {
				s.PoolLayoutRef = fs.GroupPool(s.GroupRef)
			}
		case *CephRBDImageSpec:
			s.DataPoolRef = cmp.Or(s.DataPoolRef, s.PoolRef)
		case *CephObjectGatewaySpec:
			// An explicit endpoint requests public endpoint verification.
			if s.Endpoint != nil {
				s.Endpoint.FQDN = s.EndpointName(o.Metadata.Name, clusters)
			}
		case *BareMetalHostSpec:
			if names := attachments[s.ProviderRef]; len(names) == 1 {
				for i := range s.NICs {
					n := &s.NICs[i]
					n.AttachmentRef = cmp.Or(n.AttachmentRef, names[0])
				}
			}
			if p := providers[s.ProviderRef]; p != nil && p.Baremetal != nil && p.Baremetal.Defaults != nil {
				s.BMC.inherit(p.Baremetal.Defaults.BMC)
			}
		case *MachineSpec:
			if h := s.Hardware; h != nil && h.ProviderRef != "" && len(attachments[h.ProviderRef]) == 1 {
				for i := range h.NICs {
					n := &h.NICs[i]
					n.AttachmentRef = cmp.Or(n.AttachmentRef, attachments[h.ProviderRef][0])
				}
			}
			if a := s.Access; a != nil && a.SSH != nil && a.SSH.AddressRef == "" {
				a.SSH.AddressRef = "fqdn"
				if s.Network != nil {
					for _, c := range s.Network.Contacts {
						if c.Name == "ssh" {
							a.SSH.AddressRef = "ssh"
							break
						}
					}
				}
			}
		case *OpenShiftClusterSpec:
			for i := range s.Nodes {
				n := &s.Nodes[i]
				n.FQDN = cmp.Or(n.FQDN, n.Name+"."+o.Metadata.Name+"."+clusters)
			}
			if parts := strings.Split(s.Release.Version, "."); len(parts) >= 2 {
				s.Release.Channel = cmp.Or(s.Release.Channel, "stable-"+strings.Join(parts[:2], "."))
			}
		}
		if svc := serviceBinding(o); svc != nil && svc.BindAddress == "" {
			_, bind, err := ServiceListener(objects, *svc)
			if err == nil {
				svc.BindAddress = bind
				if a, ok := o.Spec.(*ArtifactServerSpec); ok {
					a.BindAddress = bind
				}
			}
		}
	}
}

func (b *MachineBMC) inherit(d *BMCDefaults) {
	if d == nil {
		return
	}
	b.CredentialsRef = cmp.Or(b.CredentialsRef, d.CredentialsRef)
	if d.TLS == nil || d.TLS.TrustBundleRef == "" {
		return
	}
	if b.TLS == nil {
		b.TLS = &BMCTLS{Verification: "verified"}
	}
	if b.TLS.Verification == "" || b.TLS.Verification == "verified" {
		b.TLS.TrustBundleRef = cmp.Or(b.TLS.TrustBundleRef, d.TLS.TrustBundleRef)
	}
}

// ServiceListener resolves endpoint addresses in declaration order and
// derives the bind IP under SERVICES-6 without consulting host DNS.
func ServiceListener(objects []Object, s ManagedService) ([]string, string, error) {
	var addresses []string
	var bind string
	allV6, shared := true, true
	for _, e := range s.Endpoints {
		address, err := ServiceAddress(objects, s, e.Name)
		if err != nil {
			return nil, "", err
		}
		addr, err := netip.ParseAddr(address)
		if err == nil {
			address = addr.String()
		}
		allV6 = allV6 && addr.Is6()
		if bind == "" {
			bind = address
		}
		shared = shared && err == nil && address == bind
		addresses = append(addresses, address)
	}
	if !shared {
		bind = "0.0.0.0"
		if allV6 {
			bind = "::"
		}
	}
	return addresses, cmp.Or(s.BindAddress, bind), nil
}
