package v1alpha1

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// ValidateInfrastructure checks the effective, complete DecodeBlueprint result.
// Address reservations and installer ownership span the entire environment,
// including resources outside a scoped apply. Capacity, trust and native
// identities still require observation before provisioning.
func ValidateInfrastructure(objects []Object) error {
	_, err := newInfrastructure(objects)
	return err
}

func newInfrastructure(objects []Object) (*infrastructure, error) {
	var domain string
	g := &infrastructure{
		index:           objectIndex(objects),
		objects:         objects,
		imageSources:    map[string][]ImageRoute{},
		secrets:         map[string][]string{},
		clusterNetworks: make(map[string][]string),
		sites:           make(map[string]bool),
		claims:          make(map[addressKey]string),
		externalVIPs:    make(map[addressKey]bool),
		installNetworks: make(map[string]addressKey),
		installLayouts:  make(map[string]installLayout),
		hardware:        make(map[string]string),
		members:         make(map[string]string),
	}
	for _, o := range objects {
		if e, ok := o.Spec.(*EnvironmentSpec); ok {
			domain = e.Domains.Clusters
			if domain == "" {
				domain = e.Domains.Base
			}
			g.lifecycleKey = e.RemoteMachinesAccessKey
			for _, s := range e.Sites {
				g.sites[s.Name] = true
			}
		}
	}
	var problems []error
	report := func(o Object, err error) {
		problem := &ObjectProblem{Identity: o.Identity(), Cause: err}
		var coded *codedError
		if errors.As(err, &coded) {
			problem.Code = coded.code
		}
		problems = append(problems, problem)
	}
	for _, o := range objects {
		if n, ok := o.Spec.(*NetworkSpec); ok {
			if err := g.addNetwork(o.Metadata.Name, n); err != nil {
				report(o, err)
			}
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	for _, o := range objects {
		if err := g.validateSecrets(o); err != nil {
			report(o, err)
		}
		if err := g.validateObject(o); err != nil {
			report(o, err)
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	for _, o := range objects {
		if c, ok := o.Spec.(*OpenShiftClusterSpec); ok {
			zone := o.Metadata.Name + "." + domain
			for _, resolver := range objects {
				if dns, ok := resolver.Spec.(*DNSServerSpec); ok && dns.Managed != nil {
					for _, f := range dns.Managed.ForwardZones {
						if f.Domain == zone || strings.HasSuffix(f.Domain, "."+zone) {
							report(resolver, fmt.Errorf("spec.managed.forwardZones overlaps local cluster zone %s", zone))
						}
					}
				}
			}
			if err := g.validateCluster(o.Metadata.Name, c); err != nil {
				report(o, err)
			}
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	for _, o := range objects {
		if m, ok := o.Spec.(*MachineSpec); ok && m.OS.ClusterInstalled != nil && g.members[o.Metadata.Name] == "" {
			report(o, errors.New("spec.os.clusterInstalled needs exactly one OpenShiftCluster"))
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	return g, nil
}

type infrastructure struct {
	objects         []Object
	imageSources    map[string][]ImageRoute
	secrets         map[string][]string
	cephRouters     map[cephRouter]bool
	lifecycleKey    *AccessKey
	clusterNetworks map[string][]string
	index           map[string]Object
	sites           map[string]bool
	networks        []deploymentNetwork
	claims          map[addressKey]string
	externalVIPs    map[addressKey]bool
	installNetworks map[string]addressKey
	installLayouts  map[string]installLayout
	hardware        map[string]string
	members         map[string]string
	local           string
}

func (g *infrastructure) validateObject(o Object) error {
	switch s := o.Spec.(type) {
	case *BareMetalHostSpec:
		p, ok := lookup[MachineProviderSpec](g.index, MachineProvider, s.ProviderRef)
		if !ok || p.Baremetal == nil {
			return errors.New("spec.providerRef requires a bare-metal provider")
		}
		defaults := p.Baremetal.Defaults
		if s.BMC.CredentialsRef == "" && (defaults == nil || defaults.BMC == nil || defaults.BMC.CredentialsRef == "") {
			return errors.New("spec.bmc.credentialsRef is missing and the provider has no default")
		}
		if tls := s.BMC.TLS; tls != nil && tls.Verification == "certificate" {
			if tls.TrustBundleRef == "" || g.hardware["pin:"+tls.TrustBundleRef] != "" {
				return errors.New("spec.bmc.tls.verification certificate requires a distinct host trustBundleRef")
			}
			g.hardware["pin:"+tls.TrustBundleRef] = o.Identity()
		}
		u, err := url.Parse(s.BMC.Address)
		if err != nil {
			return errors.New("invalid spec.bmc.address")
		}
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		if ip, err := netip.ParseAddr(host); err == nil {
			host = ip.Unmap().String()
		}
		port := u.Port()
		if u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80" {
			port = ""
		}
		ids := []string{"system:" + host + "/" + port + u.Path}
		if s.UUID != "" {
			ids = append(ids, "uuid:"+strings.ToLower(s.UUID))
		}
		if s.SerialNumber != "" {
			ids = append(ids, "serial:"+s.SerialNumber)
		}
		for _, nic := range s.NICs {
			ids = append(ids, "mac:"+nic.MACAddress)
			a := p.Baremetal.NetworkAttachments
			if nic.AttachmentRef != "" || len(a) > 1 {
				if !slices.ContainsFunc(a, func(v NetworkAttachment) bool { return v.Name == nic.AttachmentRef }) {
					return errors.New("spec.nics.attachmentRef does not resolve")
				}
			}
		}
		for _, id := range ids {
			if id != "" {
				if g.hardware[id] != "" {
					return errors.New("duplicate hardware identity")
				}
				g.hardware[id] = o.Identity()
			}
		}
	case *EgressProfileSpec:
		return g.server(Proxy, ServerReference{s.ProxyRef, s.EndpointRef})
	case *MachineSpec:
		return g.validateMachine(o.Metadata.Name, s)
	case *CephClusterSpec:
		if err := g.reserveCephServices(s, o.Metadata.Name); err != nil {
			return err
		}
		for i, host := range s.Topology.Hosts {
			if _, err := g.member(o.Metadata.Name, host.MachineRef, false); err != nil {
				return fmt.Errorf("spec.topology.hosts[%d]: %w", i, err)
			}
		}
		if err := g.validateSources(o.Identity(), []ImageSource{s.Sources.Images}); err != nil {
			return err
		}
		return g.clients(s.Networking.EgressProfileRef, nil)
	case *MachineProviderSpec:
		return g.validateProvider(s)
	case *MachineInstallProfileSpec:
		if i := s.Installer; i != nil {
			if _, ok := lookup[MachineImageSpec](g.index, MachineImage, i.ImageRef); !ok {
				return errors.New("spec.installer.imageRef does not resolve")
			}
			if err := g.server(ArtifactServer, i.ArtifactServer); err != nil {
				return err
			}
		}
		if s.Subscription != nil && s.Subscription.EntitlementRef != "" {
			if _, ok := lookup[EntitlementSpec](g.index, Entitlement, s.Subscription.EntitlementRef); !ok {
				return errors.New("spec.subscription.entitlementRef does not resolve")
			}
		}
		return g.clients(s.EgressProfileRef, s.NTP)
	case *MachineNetworkConfigSpec:
		for _, ref := range s.DNS {
			if err := g.server(DNSServer, ref); err != nil {
				return err
			}
		}
	default:
		if binding := serviceBinding(o); binding != nil {
			return g.validateService(binding)
		}
	}
	return nil
}

func (g *infrastructure) host(ref string) (*MachineSpec, error) {
	m, ok := lookup[MachineSpec](g.index, Machine, ref)
	if !ok || m.OS.Install == nil && (m.Access == nil || m.Access.Local == nil) {
		return nil, errors.New("machineRef must name the controller or a Machine with os.install")
	}
	return m, nil
}

func (g *infrastructure) validateProvider(s *MachineProviderSpec) error {
	b, err := s.Backend()
	if err != nil {
		return err
	}
	for i, attachment := range b.Attachments {
		for _, ref := range append([]string{attachment.UntaggedNetworkRef}, attachment.TaggedNetworkRefs...) {
			if _, ok := lookup[NetworkSpec](g.index, Network, ref); ref != "" && !ok {
				return fmt.Errorf("networkAttachments[%d] references an unknown Network", i)
			}
		}
	}
	return b.arm.references(g)
}

func validHostAccess(index map[string]Object, name string) bool {
	secret, ok := lookup[SecretSpec](index, Secret, name)
	return ok && secret.Type == "opaque" && slices.Contains(secret.Parts, "kubeconfig")
}

// Profile returns the selected initial hardware settings. Treat the
// returned profile as read-only, like the enclosing provider.
func (s *MachineProviderSpec) Profile(name string) *MachineProfile {
	b, err := s.Backend()
	if err != nil {
		return nil
	}
	profiles := b.arm.profiles()
	for i, p := range profiles {
		if p.Name == name {
			return &profiles[i]
		}
	}
	return nil
}

func (g *infrastructure) validateMachine(name string, s *MachineSpec) error {
	if s.SiteRef != "" && !g.sites[s.SiteRef] {
		return errors.New("spec.siteRef does not name an Environment site")
	}
	if s.OS.Provided != nil {
		if s.Access.Local != nil {
			if g.local != "" {
				return fmt.Errorf("spec.access.local already selected by Machine/%s", g.local)
			}
			g.local = name
		}
		return g.clients(s.EgressProfileRef, nil)
	}
	h := *s.Hardware
	if h.HostRef != "" {
		host, ok := lookup[BareMetalHostSpec](g.index, BareMetalHost, h.HostRef)
		if !ok {
			return errors.New("spec.hardware.hostRef does not resolve")
		}
		key := "host/" + h.HostRef
		if g.hardware[key] != "" {
			return fmt.Errorf("spec.hardware.hostRef already claimed by Machine/%s", g.hardware[key])
		}
		g.hardware[key] = name
		if s.OS.ClusterInstalled != nil && host.BMC.VirtualMedia != nil && host.BMC.VirtualMedia.Verification == "unverified" {
			return errors.New("spec.bmc.virtualMedia requires verified TLS for private cluster media")
		}
		if host.BMC.TLS != nil && host.BMC.TLS.Verification == "unverified" && h.OverwritesRoot() {
			return errors.New("overwriting a root disk requires verified BMC TLS")
		}
		if host.BMC.TLS != nil && host.BMC.TLS.Verification == "unverified" && h.ErasesOnRemoval() {
			return errors.New("erasing disks on removal requires verified BMC TLS")
		}
		h.ProviderRef, h.NICs = host.ProviderRef, host.MachineNICs()
	}
	provider, ok := lookup[MachineProviderSpec](g.index, MachineProvider, h.ProviderRef)
	var backend ProviderBackend
	if ok {
		backend, _ = provider.Backend()
	}
	if !ok || backend.SeparateAllocation != (h.HostRef != "") {
		return errors.New("spec.hardware.providerRef must resolve to a compatible provider")
	}
	if h.HostRef != "" {
		if h.MaintenanceImageRef != "" {
			if _, ok := lookup[MachineImageSpec](g.index, MachineImage, h.MaintenanceImageRef); !ok {
				return errors.New("spec.hardware.maintenanceImageRef does not resolve")
			}
		}
	} else if provider.Profile(h.ProfileRef) == nil {
		return errors.New("spec.hardware.profileRef does not name a machine profile of this provider")
	}
	available := backend.Attachments
	if backend.ManagesNetworks {
		available = slices.Clone(available)
		for _, network := range g.networks {
			if l := network.spec.Libvirt; l != nil && l.ProviderRef == h.ProviderRef {
				available = append(available, NetworkAttachment{Name: network.name, UntaggedNetworkRef: network.name, TaggedNetworkRefs: l.TaggedNetworkRefs})
			}
		}
	}
	attachments := make(map[string]NetworkAttachment)
	for i, nic := range h.NICs {
		if nic.MACAddress != "" {
			if h.HostRef == "" && backend.AssignsMAC {
				return fmt.Errorf("spec.hardware.nics[%d].macAddress is provider-assigned", i)
			}
			if h.HostRef == "" {
				if prior := g.hardware["mac:"+nic.MACAddress]; prior != "" {
					return fmt.Errorf("spec.hardware.nics[%d].macAddress already used by %s", i, prior)
				}
				g.hardware["mac:"+nic.MACAddress] = "Machine/" + name
			}
		}
		if nic.AttachmentRef == "" && len(available) == 0 && h.HostRef != "" {
			continue
		}
		idx := slices.IndexFunc(available, func(seg NetworkAttachment) bool {
			return seg.Name == nic.AttachmentRef || nic.AttachmentRef == "" && len(available) == 1
		})
		if idx < 0 {
			return fmt.Errorf("spec.hardware.nics[%d].attachmentRef does not resolve to one attachment", i)
		}
		attachments[nic.Name] = available[idx]
	}
	if s.OS.Uninstalled != nil {
		return nil
	}
	if l := provider.Libvirt; l != nil {
		if host, ok := lookup[MachineSpec](g.index, Machine, l.MachineRef); !ok || host.Access == nil || host.Access.Local == nil {
			return errors.New("spec.os installs a libvirt guest only when the provider's machineRef is the controller")
		}
	}
	if install := s.OS.Install; install != nil {
		if g.lifecycleKey == nil {
			return errors.New("spec.os.install requires Environment.spec.remoteMachinesAccessKey")
		}
		profile, ok := lookup[MachineInstallProfileSpec](g.index, MachineInstallProfile, install.ProfileRef)
		if !ok {
			return errors.New("spec.os.install.profileRef does not resolve")
		}
		if profile.VSphereClone != nil && !backend.TemplateClone {
			return errors.New("spec.os.install.profileRef selects vsphereClone without a vSphere provider")
		}
		if h.HostRef == "" && profile.requiresEncryption() && !provider.Profile(h.ProfileRef).persistentTPM() {
			return errors.New("spec.os.install requires a persistent TPM for disk encryption")
		}
		if profile.requiresFIPS() {
			key, ok := lookup[SecretSpec](g.index, Secret, g.lifecycleKey.KeyPairRef)
			if !ok || key.Generate != nil && (key.Generate.KeyType == nil || *key.Generate.KeyType == "ed25519") {
				return errors.New("spec.os.install requires a FIPS-compatible lifecycle key")
			}
		}
	}
	resolved := *s
	resolved.Hardware = &h
	return g.assignAddresses(name, &resolved, attachments)
}

func serviceBinding(o Object) *ManagedService {
	if m, ok := o.Spec.(ServiceMember); ok {
		return m.ManagedBinding()
	}
	return nil
}

func (g *infrastructure) validateService(s *ManagedService) error {
	m, err := g.host(s.MachineRef)
	if err != nil {
		return err
	}
	addresses := map[string]string{"fqdn": ""}
	if m.Network != nil {
		for _, a := range m.Network.Addresses {
			addresses[a.Name] = a.Address
		}
		for _, c := range m.Network.Contacts {
			addresses[c.Name] = c.Address
		}
	}
	bind, _ := netip.ParseAddr(s.BindAddress)
	if bind.IsValid() {
		if host := g.hostAddressless(s.MachineRef, bind); host != "" {
			return fmt.Errorf("bindAddress lies in addressless Network/%s of this Machine (NETWORKS-36)", host)
		}
	}
	for i, e := range s.Endpoints {
		address, ok := addresses[e.AddressRef]
		if !ok {
			return fmt.Errorf("endpoints[%d].addressRef does not resolve on the selected Machine", i)
		}
		if ip, err := netip.ParseAddr(address); err == nil {
			if host := g.hostAddressless(s.MachineRef, ip); host != "" {
				return fmt.Errorf("endpoints[%d] lies in addressless Network/%s of this Machine (NETWORKS-36)", i, host)
			}
		}
		// DNS resolution and host address assignment are runtime checks.
		if ip, err := netip.ParseAddr(address); err == nil && bind.IsValid() && !bind.IsUnspecified() && bind != ip {
			return fmt.Errorf("endpoints[%d] conflicts with bindAddress", i)
		}
	}
	return nil
}

func (g *infrastructure) server(kind Kind, ref ServerReference) error {
	o, ok := g.index[string(kind)+"/"+ref.ServerRef]
	if !ok {
		return fmt.Errorf("%s reference does not resolve", kind)
	}
	s := serviceBinding(o)
	if ref.EndpointRef == "" {
		if s != nil && len(s.Endpoints) > 1 {
			return fmt.Errorf("%s requires an explicit endpointRef", o.Identity())
		}
	} else if s == nil || !slices.ContainsFunc(s.Endpoints, func(e ServiceEndpoint) bool { return e.Name == ref.EndpointRef }) {
		return fmt.Errorf("endpointRef does not resolve on %s", o.Identity())
	}
	return nil
}

func (g *infrastructure) clients(profile string, ntp []ServerReference) error {
	if profile != "" {
		if _, ok := lookup[EgressProfileSpec](g.index, EgressProfile, profile); !ok {
			return errors.New("egressProfileRef does not resolve")
		}
	}
	for _, ref := range ntp {
		if err := g.server(NTPServer, ref); err != nil {
			return err
		}
	}
	return nil
}
