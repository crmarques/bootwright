package v1alpha1

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

var deviceSerial = regexp.MustCompile(`^[a-zA-Z0-9._:+-]{1,128}$`)

// ValidateCeph checks references and native identities in a decoded Blueprint.
// It does not contact a host, infer existing ownership or validate arbitrary
// vendor options. Live facts and the pinned cephadm schema remain apply gates.
func ValidateCeph(objects []Object) error {
	var problems []error
	if err := validateKeyRoles(objects); err != nil {
		problems = append(problems, err)
	}
	report := func(o Object, err error) {
		problems = append(problems, &ObjectProblem{Identity: o.Identity(), Cause: err})
	}
	g := cephValidation{index: objectIndex(objects), clusters: map[string]*cephInventory{}, claimed: map[[4]string]bool{}}
	for _, o := range objects {
		if e, ok := o.Spec.(*EnvironmentSpec); ok {
			g.machines = cmp.Or(e.Domains.Machines, e.Domains.Base)
			g.clustersDomain = cmp.Or(e.Domains.Clusters, e.Domains.Base)
			g.sites = e.Sites
		}
	}
	for _, o := range objects {
		if spec, ok := o.Spec.(*CephClusterSpec); ok {
			services, err := spec.serviceIndex()
			if err != nil {
				report(o, err)
				continue
			}
			c := &cephInventory{spec: spec, services: services}
			g.clusters[o.Metadata.Name] = c
			if err := g.inventory(c); err != nil {
				report(o, err)
				continue
			}
			if err := g.auxiliaryImages(o.Metadata.Name, c); err != nil {
				report(o, err)
			}
		}
	}
	if len(problems) > 0 {
		return errors.Join(problems...)
	}
	for _, o := range objects {
		if member, resource := o.Spec.(CephMember); resource {
			ref := member.CephClusterRef()
			c := g.clusters[ref]
			if c == nil {
				report(o, errors.New("spec.clusterRef does not resolve"))
				continue
			}
			if err := g.resource(o, c, ref); err != nil {
				report(o, err)
				continue
			}
		}
	}
	if len(problems) > 0 {
		return errors.Join(problems...)
	}
	// Only resolved OSD paths prove a consumer for a retained physical disk.
	for _, o := range objects {
		m, ok := o.Spec.(*MachineSpec)
		if !ok || m.Hardware == nil {
			continue
		}
		for i, d := range m.Hardware.DataDisks {
			if cmp.Or(d.OnInstall, "retain") == "retain" && cmp.Or(d.OnRemoval, "retain") == "retain" && !g.claimed[[4]string{"", "disk", o.Metadata.Name, d.SerialNumber}] {
				field := fmt.Sprintf("spec.hardware.dataDisks[%d]", i)
				problems = append(problems, &ObjectProblem{Identity: o.Identity(), Field: field, Code: "machines.invalid", Cause: fmt.Errorf("%s has no consumer and retains the disk at install and removal", field)})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(g.clusters)) {
		c := g.clusters[name]
		for key, svc := range c.services {
			if svc.kind == "rgw" && !g.claimed[[4]string{name, "gateway service", key, ""}] {
				report(g.index["CephCluster/"+name], errors.New("unbound RGW service"))
				break
			}
		}
	}
	return errors.Join(problems...)
}

type cephValidation struct {
	index                    map[string]Object
	clusters                 map[string]*cephInventory
	machines, clustersDomain string
	sites                    []Site
	claimed                  map[[4]string]bool
}
type cephInventory struct {
	spec       *CephClusterSpec
	services   map[string]cephService
	osdHosts   int
	osdDisks   int
	placements map[string]int
	sited      map[string]map[string]int
}

// A Blueprint name and a native identifier have different scopes. In
// particular, equal pool names in distinct clusters are valid mirror peers.
func (g *cephValidation) claim(cluster, kind, key, child string) bool {
	k := [4]string{cluster, kind, key, child}
	if g.claimed[k] {
		return false
	}
	g.claimed[k] = true
	return true
}

func (g *cephValidation) secret(ref, kind string) bool {
	s, ok := lookup[SecretSpec](g.index, Secret, ref)
	return ok && !isAuthority(s) && s.Type == kind
}

func (g *cephValidation) password(ref, part string, token bool) bool {
	s, ok := lookup[SecretSpec](g.index, Secret, ref)
	if !ok {
		return false
	}
	switch s.Type {
	case "usernamePassword":
		return part == "password"
	case "token":
		return token && part == "token"
	case "opaque":
		return slices.Contains(s.Parts, part)
	}
	return false
}

func (g *cephValidation) clusterReferences(s *CephClusterSpec) error {
	for _, ref := range []struct{ name, kind string }{

		{s.Access.SSH.KeyPairRef, "sshKeyPair"},
		{s.Access.Dashboard.AdminRef, "usernamePassword"}, {s.Access.MonitoringRef, "usernamePassword"}, {s.Access.GrafanaRef, "token"},
	} {
		if ref.name != "" && !g.secret(ref.name, ref.kind) {
			return fmt.Errorf("missing or incompatible %s Secret", ref.kind)
		}
	}
	if a := s.Access.Dashboard.OIDC; a != nil {
		if _, ok := lookup[OIDCProviderSpec](g.index, OIDCProvider, a.ProviderRef); !ok || !g.secret(a.ClientSecretRef, "token") || !g.secret(a.CookieSecretRef, "token") {
			return fmt.Errorf("spec.access.dashboard.oidc requires an OIDC provider and token Secrets")
		}
	}
	seen := map[string]bool{}
	for _, source := range s.Access.AllowedSources {
		prefix, err := netip.ParsePrefix(source)
		m, ok := lookup[MachineSpec](g.index, Machine, source)
		usable := err == nil && prefix.Bits() > 0 && prefix == prefix.Masked() || err != nil && ok && m.Network != nil && len(m.Network.Addresses)+len(m.Network.Contacts) > 0
		if !usable || seen[source] || len(s.Access.AllowedSources) > 64 {
			return fmt.Errorf("spec.access.allowedSources needs distinct CIDRs with a nonzero prefix length or Machines with an address")
		}
		seen[source] = true
	}
	if s.Security.FIPS != nil && *s.Security.FIPS {
		key, ok := lookup[SecretSpec](g.index, Secret, s.Access.SSH.KeyPairRef)
		if !ok || key.Generate != nil && (key.Generate.KeyType == nil || *key.Generate.KeyType == "ed25519") {
			return fmt.Errorf("spec.access.ssh.keyPairRef requires a FIPS-compatible key")
		}
	}
	for i, b := range s.Orchestration.ServiceSecrets {
		var ok bool
		switch b.Path {
		case "/spec/monitor_password", "/spec/keepalived_password":
			ok = g.password(b.SecretRef, b.Part, true)
		case "/spec/root_ca_cert":
			ok = g.secret(b.SecretRef, "caBundle")
		default:
			ok = g.secret(b.SecretRef, "tlsCertificate")
		}
		if !ok {
			return fmt.Errorf("spec.orchestration.serviceSecrets[%d] references a missing or incompatible Secret part", i)
		}
	}
	return nil
}

func (g *cephValidation) networks(refs []string) ([]deploymentNetwork, error) {
	var ranges []deploymentNetwork
	for _, name := range refs {
		network, ok := lookup[NetworkSpec](g.index, Network, name)
		if !ok {
			return nil, fmt.Errorf("unresolved Ceph network reference")
		}
		n := deploymentNetwork{name: name, spec: network}
		for _, sub := range []*Subnet{network.IPv4, network.IPv6} {
			if sub != nil {
				p, err := netip.ParsePrefix(sub.CIDR)
				if err != nil {
					return nil, fmt.Errorf("invalid Ceph network")
				}
				n.prefixes = append(n.prefixes, p)
			}
		}
		ranges = append(ranges, n)
	}
	return ranges, nil
}

// A Machine that Bootwright installs is a Ceph host at its install address:
// the request uses that address as the host address and the monitor address.
func cephHostAddress(m *MachineSpec, ranges []deploymentNetwork, installOnly bool) bool {
	if m.Network == nil {
		return false
	}
	matches := func(addr string) bool {
		ip, _ := netip.ParseAddr(addr)
		return slices.ContainsFunc(ranges, func(n deploymentNetwork) bool { return n.reachable(m.SiteRef) && n.contains(ip) })
	}
	onlyInstall := installOnly && m.OS.Install != nil
	for _, a := range m.Network.Addresses {
		install := a.Name == m.Network.InstallAddressRef || len(m.Network.Addresses) == 1 && m.Network.InstallAddressRef == ""
		if (install || !onlyInstall) && matches(a.Address) {
			return true
		}
	}
	if m.OS.Provided != nil {
		for _, a := range m.Network.Contacts {
			if matches(a.Address) {
				return true
			}
		}
	}
	return false
}

func (g *cephValidation) inventory(c *cephInventory) error {
	s := c.spec
	if err := g.clusterReferences(s); err != nil {
		return err
	}
	public, err := g.networks(s.Networking.PublicNetworkRefs)
	if err != nil {
		return err
	}
	private, err := g.networks(s.Networking.ClusterNetworkRefs)
	if err != nil {
		return err
	}
	if err := c.checkPlacementHosts(g.machines); err != nil {
		return err
	}
	monitors, osds, capacity := map[string]int{}, map[string]int{}, map[string]int64{}
	c.placements = map[string]int{}
	c.sited = map[string]map[string]int{}
	for _, h := range s.Topology.Hosts {
		m, ok := lookup[MachineSpec](g.index, Machine, h.MachineRef)
		fqdn := h.Name(g.machines)
		if !ok || !g.claim("", "endpoint", fqdn, "") || m.OS.Install == nil && m.OS.Provided == nil || !cephHostAddress(m, public, true) {
			return fmt.Errorf("spec.topology.hosts requires distinct installed or provided Machines on a public network")
		}
		if h.Hostname != "" && (m.OS.Provided == nil || !validDomain(h.Hostname) || strings.IndexByte(h.Hostname, '.') < 0) {
			return fmt.Errorf("spec.topology.hosts[].hostname requires a full host name and a provided Machine")
		}
		guest, err := g.guest(m, h.MachineRef)
		if err != nil {
			return err
		}
		if m.OS.Install != nil {
			profile, ok := lookup[MachineInstallProfileSpec](g.index, MachineInstallProfile, m.OS.Install.ProfileRef)
			if s.Security.FIPS != nil && *s.Security.FIPS && (!ok || !profile.requiresFIPS()) {
				return fmt.Errorf("spec.topology.hosts requires FIPS-enabled installation profiles")
			}
			if ok {
				var entitlement *EntitlementSpec
				if profile.Subscription != nil {
					entitlement, _ = lookup[EntitlementSpec](g.index, Entitlement, profile.Subscription.EntitlementRef)
				}
				if _, _, has := CephPlatformSource(profile, entitlement); !has {
					return fmt.Errorf("MachineInstallProfile/%s gives Ceph host %s no platform package source: declare a Satellite Entitlement or one BaseOS and one AppStream repositories.configure entry", m.OS.Install.ProfileRef, h.MachineRef)
				}
			}
		}
		monitor, osd, other := false, false, false
		for key, svc := range c.services {
			if !svc.selects(h, fqdn) {
				continue
			}
			if len(s.Access.AllowedSources) > 0 && slices.Contains(CephListenerServices, svc.kind) && m.OS.Install != nil {
				profile, ok := lookup[MachineInstallProfileSpec](g.index, MachineInstallProfile, m.OS.Install.ProfileRef)
				if !ok || !profile.enablesFirewall() {
					return fmt.Errorf("spec.access.allowedSources requires installation profiles that enable the firewall")
				}
			}
			c.placements[key]++
			if c.sited[key] == nil {
				c.sited[key] = map[string]int{}
			}
			c.sited[key][m.SiteRef]++
			switch svc.kind {
			case "mon":
				monitor = true
			case "osd":
				osd = true
				var size int64
				if guest != nil {
					size, err = g.guestDevices(guest, h.MachineRef, svc.config)
					if err != nil {
						return err
					}
				} else if size, ok = g.osdDevices(m, h.MachineRef, svc.config); m.OS.Install == nil || !ok {
					return fmt.Errorf("spec.orchestration.services osd must select unused declared data disks of installed hosts by persistent path")
				}
				capacity[m.SiteRef] += size
				data, _ := svc.config["data_devices"].(map[string]any)
				paths, _ := data["paths"].([]any)
				c.osdDisks += len(paths)
			default:
				other = true
			}
		}
		if h.MachineRef == s.Topology.BootstrapMachineRef && (!monitor || m.OS.Install == nil) {
			return fmt.Errorf("spec.topology.bootstrapMachineRef must be an installed Machine that receives a monitor")
		}
		if monitor {
			monitors[m.SiteRef]++
		}
		if osd {
			if len(private) > 0 && !cephHostAddress(m, private, false) {
				return fmt.Errorf("OSD host requires a cluster network address")
			}
			osds[m.SiteRef]++
			c.osdHosts++
		}
		if stretch := s.Topology.Stretch; stretch != nil {
			data := slices.Contains(stretch.DataSiteRefs, m.SiteRef)
			if !slices.ContainsFunc(g.sites, func(site Site) bool { return site.Name == m.SiteRef }) {
				return fmt.Errorf("stretch host requires a declared site")
			}
			if h.MachineRef == stretch.TiebreakerMachineRef {
				if data || !monitor || osd || other {
					return fmt.Errorf("stretch tiebreaker must be monitor-only at a third site")
				}
			} else if !data {
				return fmt.Errorf("stretch host must be at a data site")
			}
		}
	}
	if len(c.placements) != len(c.services) {
		return fmt.Errorf("spec.orchestration.services placement selects no hosts")
	}
	if s.Topology.SingleHostDefaults && c.osdDisks < 2 {
		return fmt.Errorf("spec.topology.singleHostDefaults requires osd services that select at least two data disks")
	}
	if s.Topology.Stretch != nil {
		for _, site := range s.Topology.Stretch.DataSiteRefs {
			if monitors[site] < 2 || osds[site] < 2 {
				return fmt.Errorf("spec.topology.stretch needs two monitors and two OSD hosts per data site")
			}
		}
		return c.stretchAdmission(s.Topology.Stretch, capacity)
	}
	return nil
}

// Resolve the host sets used for inventory checks. Vendor cardinality,
// scheduling and live placement are verified independently.
func (s cephService) selects(h CephHost, fqdn string) bool {
	if label, ok := s.placement["label"]; ok {
		name, _ := label.(string)
		return slices.Contains(h.Labels, name)
	}
	hosts, _ := s.placement["hosts"].([]any)
	return slices.ContainsFunc(hosts, func(entry any) bool { return entry == fqdn || entry == h.MachineRef })
}

// A hosts list names Ceph hosts of this cluster by host name or Machine
// name, each at most once.
func (c *cephInventory) checkPlacementHosts(suffix string) error {
	known := map[string]string{}
	for _, h := range c.spec.Topology.Hosts {
		fqdn := h.Name(suffix)
		known[fqdn], known[h.MachineRef] = fqdn, fqdn
	}
	for _, key := range slices.Sorted(maps.Keys(c.services)) {
		hosts, _ := c.services[key].placement["hosts"].([]any)
		seen := map[string]bool{}
		for _, entry := range hosts {
			name, _ := entry.(string)
			fqdn, ok := known[name]
			if !ok {
				return fmt.Errorf("spec.orchestration.services %s placement.hosts names %q, which is no Ceph host of this cluster", key, name)
			}
			if seen[fqdn] {
				return fmt.Errorf("spec.orchestration.services %s placement.hosts repeats %q", key, fqdn)
			}
			seen[fqdn] = true
		}
	}
	return nil
}

type cephGuest struct {
	arm, provider string
	profile       MachineProfile
}

// guest resolves the provider profile of a Ceph host on a virtual Machine
// (CEPH-105), or nil for a bare-metal or provided host.
func (g *cephValidation) guest(m *MachineSpec, name string) (*cephGuest, error) {
	if m.Hardware == nil || m.Hardware.ProviderRef == "" {
		return nil, nil
	}
	ref := m.Hardware.ProviderRef
	p, ok := lookup[MachineProviderSpec](g.index, MachineProvider, ref)
	if !ok {
		return nil, fmt.Errorf("spec.topology.hosts names Machine %s of MachineProvider %s, which is not declared", name, ref)
	}
	b, err := p.Backend()
	if err != nil {
		return nil, fmt.Errorf("spec.topology.hosts names Machine %s of MachineProvider %s, which is not declared", name, ref)
	}
	if b.Name == "kubevirt" {
		return nil, fmt.Errorf("spec.topology.hosts names Machine %s of KubeVirt provider %s: a Ceph host must be a bare-metal, libvirt or vSphere Machine that Bootwright installs, or a provided Machine", name, ref)
	}
	profile := p.Profile(m.Hardware.ProfileRef)
	if profile == nil {
		return nil, fmt.Errorf("spec.topology.hosts names Machine %s with profile %s, which MachineProvider %s does not declare", name, m.Hardware.ProfileRef, ref)
	}
	return &cephGuest{b.Name, ref, *profile}, nil
}

// guestDevices admits only the SCSI targets of the profile's media disks
// and sums the sizes of the data disks.
func (g *cephValidation) guestDevices(v *cephGuest, host string, config map[string]any) (int64, error) {
	if v.arm != "libvirt" {
		return 0, fmt.Errorf("spec.orchestration.services osd places Ceph host %s on %s provider %s, which gives a data disk no identity that Bootwright declares: place OSDs on bare-metal or libvirt Machines", host, v.arm, v.provider)
	}
	disks := v.profile.InstalledSCSIDisks()
	var total int64
	for _, field := range []string{"data_devices", "db_devices", "wal_devices"} {
		if _, ok := config[field]; !ok && field != "data_devices" {
			continue
		}
		devices, _ := config[field].(map[string]any)
		paths, _ := devices["paths"].([]any)
		if len(devices) != 1 || len(paths) == 0 {
			return 0, fmt.Errorf("spec.orchestration.services osd %s must select disks by paths", field)
		}
		for _, entry := range paths {
			p, _ := entry.(string)
			i := slices.IndexFunc(disks, func(d GuestDisk) bool { return "/dev/"+d.Target == p })
			if i < 0 {
				return 0, fmt.Errorf("spec.orchestration.services osd path %q names no data disk with media of profile %s on Ceph host %s: a libvirt OSD disk is a SCSI disk of the profile, /dev/sdb onward in profile order", p, v.profile.Name, host)
			}
			if !g.claim("", "disk", host, disks[i].Name) {
				return 0, fmt.Errorf("spec.orchestration.services osd selects disk %s of Ceph host %s twice", p, host)
			}
			if field == "data_devices" {
				total += int64(disks[i].SizeGiB) << 30
			}
		}
	}
	return total, nil
}

// osdDevices checks the selected disks and sums the sizes of the data disks.
func (g *cephValidation) osdDevices(m *MachineSpec, host string, config map[string]any) (int64, bool) {
	var total int64
	if m.Hardware == nil {
		return 0, false
	}
	for _, field := range []string{"data_devices", "db_devices", "wal_devices"} {
		if _, ok := config[field]; !ok && field != "data_devices" {
			continue
		}
		devices, _ := config[field].(map[string]any)
		paths, _ := devices["paths"].([]any)
		if len(devices) != 1 || len(paths) == 0 {
			return 0, false
		}
		for _, entry := range paths {
			p, _ := entry.(string)
			value, ok := strings.CutPrefix(p, "/dev/disk/by-id/")
			bySerial, exact := strings.CutPrefix(p, "/dev/disk/by-serial/")
			if exact {
				value = bySerial
			}
			if (!ok && !exact) || strings.Contains(value, "/") || value == "." || value == ".." || exact && !deviceSerial.MatchString(value) {
				return 0, false
			}
			serial, size := "", int64(0)
			for _, disk := range m.Hardware.DataDisks {
				match := disk.WWN != "" && value == "wwn-"+disk.WWN || disk.SerialNumber != "" && strings.HasSuffix(value, disk.SerialNumber)
				if exact {
					match = disk.WWN == "" && disk.SerialNumber == value
				}
				if match {
					if serial != "" {
						return 0, false
					}
					serial, size = disk.SerialNumber, disk.SizeBytes
				}
			}
			if serial == "" || !g.claim("", "disk", host, serial) {
				return 0, false
			}
			if field == "data_devices" {
				total += size
			}
		}
	}
	return total, true
}

type cephRouter struct {
	network string
	id      int
}

// Reserve appliances and cluster endpoints against the same address ledger.
// A keepalived-only ingress advertises its backend's IP without allocating a second one.
func (g *infrastructure) reserveCephServices(s *CephClusterSpec, name string) error {
	if g.cephRouters == nil {
		g.cephRouters = map[cephRouter]bool{}
	}
	services, err := s.serviceIndex()
	if err != nil {
		return err
	}
	type reservation struct{ owner, network, service string }
	reserved := map[string]reservation{}
	for _, key := range slices.Sorted(maps.Keys(services)) {
		svc := services[key]
		ips, err := svc.virtualIPs()
		if err != nil {
			return err
		}
		router := 50
		if raw, ok := svc.config["first_virtual_router_id"]; ok {
			router, _ = raw.(int)
		}
		owner := key
		if svc.kind == "ingress" && svc.config["keepalive_only"] == true {
			owner = svc.backend
		}
		for i, item := range ips {
			ip, _ := item.(string)
			if p, err := netip.ParsePrefix(ip); err == nil {
				ip = p.Addr().String()
			}
			a, err := netip.ParseAddr(ip)
			if err != nil {
				return fmt.Errorf("spec.orchestration.services contains an invalid virtual IP")
			}
			ip = a.String()
			r, used := reserved[ip]
			if !used {
				network, err := g.reserve("CephCluster/"+name, ip, func(n deploymentNetwork) bool { return slices.Contains(s.Networking.PublicNetworkRefs, n.name) })
				if err != nil {
					return fmt.Errorf("spec.orchestration.services virtual IP: %w", err)
				}
				r = reservation{owner, network.name, key}
				reserved[ip] = r
			} else if r.owner != owner || r.service == key || r.service != owner && key != owner {
				return fmt.Errorf("spec.orchestration.services repeats a virtual IP")
			} else {
				// At most the backend and its keepalived ingress may share.
				reserved[ip] = reservation{network: r.network}
			}
			if svc.kind == "ingress" {
				id := cephRouter{r.network, router + i}
				if id.id < 1 || id.id > 255 || g.cephRouters[id] {
					return fmt.Errorf("spec.orchestration.services has an invalid or repeated virtual router ID on a public network")
				}
				g.cephRouters[id] = true
			}
		}
	}
	return nil
}

func (s *CephFilesystemSpec) fitsMDS(svc cephService, hosts int) bool {
	active, standby := 1, 0
	if m := s.MDS; m != nil {
		if m.ActiveCount != nil {
			active = *m.ActiveCount
		}
		if m.StandbyCountWanted != nil {
			standby = *m.StandbyCountWanted
		}
		if m.StandbyReplay != nil && *m.StandbyReplay {
			standby = max(standby, active)
		}
	}
	daemons := hosts
	if raw, ok := svc.placement["count_per_host"]; ok {
		count, _ := raw.(int)
		if count < 1 {
			return false
		}
		daemons *= count
	}
	if raw, ok := svc.placement["count"]; ok {
		count, _ := raw.(int)
		daemons = min(daemons, count)
	}
	return daemons >= active && daemons-active >= standby
}
