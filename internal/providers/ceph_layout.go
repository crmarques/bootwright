package providers

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

type cephLayout struct {
	core      object
	sources   []object
	docs      map[string]object
	delegated map[string][]string
	labels    map[string][]string
	sites     map[string]string
	names     map[string]string
}

func (d storage) cidrs(refs []string) ([]string, error) {
	out := []string{}
	for _, ref := range refs {
		n, ok := d.index["Network/"+ref].Spec.(*api.NetworkSpec)
		if !ok {
			return nil, layoutError
		}
		for _, subnet := range []*api.Subnet{n.IPv4, n.IPv6} {
			if subnet != nil {
				out = append(out, subnet.CIDR)
			}
		}
	}
	return out, nil
}

func cephFSID(owner, name string) string {
	// UUIDv8 with context-local, deterministic identity. Never derive from a
	// cluster name alone, even when rebuilding the same blueprint.
	h := digest([]string{"ceph", owner, name})
	return fmt.Sprintf("%s-%s-8%s-8%s-%s", h[:8], h[8:12], h[13:16], h[17:20], h[20:32])
}

func (d storage) layout(owner string) (cephLayout, error) {
	spec := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
	e := d.environment()
	var layout cephLayout
	if e == nil || e.RemoteMachinesAccessKey == nil || owner == "" {
		return layout, unverifiedCeph
	}
	domain := cmp.Or(e.Domains.Machines, e.Domains.Base)
	pub, err := d.cidrs(spec.Networking.PublicNetworkRefs)
	if err != nil {
		return layout, err
	}
	internal, err := d.cidrs(spec.Networking.ClusterNetworkRefs)
	if err != nil {
		return layout, err
	}
	layout.labels = map[string][]string{}
	layout.docs = map[string]object{}
	layout.delegated = map[string][]string{}
	layout.sites = map[string]string{}
	layout.names = map[string]string{}
	for _, h := range spec.Topology.Hosts {
		layout.names[h.MachineRef] = h.Name(domain)
	}
	bootstrap := layout.names[spec.Topology.BootstrapMachineRef]
	location := spec.Topology.Stretch
	hosts := []object{}
	var monIP string
	refs := slices.Clone(spec.Topology.Hosts)
	slices.SortFunc(refs, func(a, b api.CephHost) int {
		return strings.Compare(layout.names[a.MachineRef], layout.names[b.MachineRef])
	})
	profiles := map[string]object{}
	for _, h := range refs {
		m := d.index["Machine/"+h.MachineRef].Spec.(*api.MachineSpec)
		name := layout.names[h.MachineRef]
		if location != nil && m.SiteRef == "" {
			return layout, unverifiedCeph
		}
		layout.sites[name] = m.SiteRef
		for _, label := range h.Labels {
			layout.labels[label] = append(layout.labels[label], name)
		}
		devices := []object{}
		host := object{"name": name, "machine": h.MachineRef, "labels": h.Labels, "location": object{}, "port": 22}
		if m.OS.Provided != nil {
			ssh, err := SSHContact(h.MachineRef, m, d.b.Objects)
			if err != nil {
				return layout, err
			}
			host["user"], host["address"], host["port"] = ssh.User, ssh.Address, ssh.Port
			host["sshKeyRef"], host["knownHostsRef"] = m.Access.SSH.KeyPairRef, h.MachineRef
			host["provided"], host["selinux"] = true, "external"
		} else {
			if m.OS.Install == nil || m.Hardware == nil {
				return layout, unverifiedCeph
			}
			nw, err := d.network(h.MachineRef)
			if err != nil {
				return layout, err
			}
			host["address"], host["user"], host["sshKeyRef"] = nw.Install, "lifecycle", e.RemoteMachinesAccessKey.KeyPairRef
			host["selinux"] = "managed"
			if m.Hardware.HostRef == "" {
				if devices, err = d.guestDisks(h.MachineRef, m.Hardware); err != nil {
					return layout, err
				}
			} else {
				host["physical"] = true
			}
			for _, disk := range m.Hardware.DataDisks {
				v := object{"path": "/dev/disk/by-serial/" + disk.SerialNumber, "serial": disk.SerialNumber, "sizeBytes": disk.SizeBytes}
				if disk.WWN != "" {
					v["path"], v["wwn"] = "/dev/disk/by-id/wwn-"+disk.WWN, disk.WWN
				}
				devices = append(devices, v)
			}
			if name == bootstrap {
				monIP = nw.Install
			}
			profile := m.OS.Install.ProfileRef
			p := d.index["MachineInstallProfile/"+profile].Spec.(*api.MachineInstallProfileSpec)
			var ent *api.EntitlementSpec
			if p.Subscription != nil {
				ent, _ = d.index["Entitlement/"+p.Subscription.EntitlementRef].Spec.(*api.EntitlementSpec)
			}
			source, err := d.platformSource(spec, profile, p, ent)
			if err != nil {
				return layout, err
			}
			profiles[profile] = source
			host["profile"] = profile
		}
		if location != nil && h.MachineRef != location.TiebreakerMachineRef {
			host["location"] = object{"root": "default", "datacenter": m.SiteRef}
		}
		host["devices"] = devices
		hosts = append(hosts, host)
	}
	for _, host := range hosts {
		profile := textField(host, "profile")
		if profile == "" {
			if len(profiles) != 1 {
				return layout, unverifiedCeph
			}
			profile = slices.Sorted(maps.Keys(profiles))[0]
		}
		source := maps.Clone(profiles[profile])
		source["host"] = host["name"]
		layout.sources = append(layout.sources, source)
		delete(host, "profile")
	}
	dist := currentCephDistribution()
	if monIP == "" || dist.LicenceRequired && (spec.Vendor.License == nil || !orDefault(spec.Vendor.License.Accept, false)) {
		return layout, unverifiedCeph
	}
	repo := dist.Repository
	if spec.Sources.PackageRepository != nil {
		repo = spec.Sources.PackageRepository.URL
	}
	cluster := object{"version": "ceph-core-v1", "action": "cluster", "owner": owner, "fsid": cephFSID(d.active.ID, d.cluster), "cluster": d.cluster, "bootstrap": bootstrap, "hosts": hosts, "monIP": monIP, "publicNetworks": pub, "clusterNetworks": internal, "controller": d.active.Name, "clusterSSHTransport": "verifiedTunnel", "clusterSSHUser": cmp.Or(spec.Access.SSH.User, "cephadm"), "clusterKeyRef": spec.Access.SSH.KeyPairRef, "registryRef": spec.Sources.Images.RegistryRef, "callHome": cmp.Or(spec.Vendor.CallHome, "disabled"), "security": object{"fips": orDefault(spec.Security.FIPS, false)}, "release": spec.Release.HostPackageVersion, "ansiblePackageVersion": spec.Orchestration.PreflightPackageVersion, "packageRepository": repo, "cephadm": object{"packageVersion": spec.Release.HostPackageVersion, "path": "/usr/sbin/cephadm"}}
	cluster["budgets"] = object{"bootstrapCallSeconds": 1860, "dashboardLoginSeconds": 180, "grafanaLoginSeconds": 300, "guestBootSeconds": 125, "hostPackagesSeconds": 1980, "hostPhaseSeconds": 120, "hostRoleStepSeconds": 10, "marginSeconds": 60, "monitoringLoginSeconds": 360, "nativeCallSeconds": 660, "readinessWaitSeconds": 900}
	if location != nil {
		sites := slices.Clone(location.DataSiteRefs)
		slices.Sort(sites)
		tie := layout.names[location.TiebreakerMachineRef]
		cluster["stretch"] = object{"dataSites": sites, "failureDomain": "datacenter", "rule": "stretch-rule", "tiebreaker": tie, "tiebreakerSite": layout.sites[tie]}
	}
	if spec.Topology.SingleHostDefaults {
		cluster["singleHostDefaults"] = true
	}
	if x := spec.Security.CephX; x != nil {
		cluster["security"].(object)["cephxKeyType"] = x.KeyType
	}
	if config := cephConfig(spec.Config); len(config) > 0 {
		cluster["config"] = config
	}
	layout.core = cluster
	var services []object
	for _, service := range spec.Orchestration.Services {
		doc, placement, err := layout.place(service)
		if err != nil {
			return layout, err
		}
		typ := textField(doc, "service_type")
		if slices.Contains(api.CephUnrealizedServices, typ) {
			return layout, unverifiedCeph
		}
		ref := typ
		if id := textField(doc, "service_id"); id != "" {
			ref += "." + id
		}
		if _, ok := layout.docs[ref]; ok {
			return layout, unverifiedCeph
		}
		layout.docs[ref] = doc
		switch typ {
		case "mon", "mgr", "osd", "mds":
			if typ == "mon" && location != nil {
				if doc["spec"] != nil {
					return layout, unverifiedCeph
				}
				crush := object{}
				for _, host := range placement {
					crush[host] = []string{"datacenter=" + layout.sites[host]}
				}
				doc["spec"] = object{"crush_locations": crush}
			}
			services = append(services, doc)
		default:
			layout.delegated[ref] = placement
		}
	}
	if spec.Access.Dashboard.OIDC != nil {
		layout.delegated["oauth2-proxy"] = slices.Sorted(maps.Keys(layout.sites))
	}
	var delegated []object
	for _, name := range slices.Sorted(maps.Keys(layout.delegated)) {
		delegated = append(delegated, object{"name": name, "hosts": layout.delegated[name]})
	}
	cluster["services"] = services
	if len(delegated) > 0 {
		cluster["delegated"] = delegated
	}
	return layout, nil
}

// CEPH-106: a guest disk is the provider's own declaration, never hardware.
// A vSphere host holds no OSD (CEPH-105).
func (d storage) guestDisks(name string, hw *api.MachineHardware) ([]object, error) {
	p, ok := d.index["MachineProvider/"+hw.ProviderRef].Spec.(*api.MachineProviderSpec)
	if !ok {
		return nil, unverifiedCeph
	}
	b, err := p.Backend()
	profile := p.Profile(hw.ProfileRef)
	if err != nil || profile == nil || b.Name != "libvirt" && b.Name != "vsphere" {
		return nil, unverifiedCeph
	}
	devices := []object{}
	if b.Name != "libvirt" {
		return devices, nil
	}
	for _, disk := range d.allocation(name, *profile).InstalledSCSIDisks() {
		devices = append(devices, object{"path": "/dev/" + disk.Target, "serial": libvirtDiskSerial(d.active.ID, name, disk.Name), "sizeBytes": int64(disk.SizeGiB) << 30, "rotational": disk.Media == "hdd"})
	}
	return devices, nil
}

func cephConfig(c *api.CephConfig) object {
	config := object{}
	if c == nil {
		return config
	}
	if g := c.Global; g != nil {
		config["global"] = object{"osd_pool_default_size": g.Size, "osd_pool_default_min_size": g.MinSize}
	}
	if o := c.OSD; o != nil {
		config["osd"] = object{"osd_memory_target_autotune": o.Autotune, "osd_memory_target": o.Target}
	}
	return config
}

// The platform packages of an installed host come from the Satellite of its
// Entitlement, else from the BaseOS and AppStream repositories that its
// profile configures (CEPH-93). A configured repository is reached directly
// when the cluster's EgressProfile bypasses its host.
func (d storage) platformSource(spec *api.CephClusterSpec, profile string, p *api.MachineInstallProfileSpec, ent *api.EntitlementSpec) (object, error) {
	sat, repositories, ok := api.CephPlatformSource(p, ent)
	if !ok {
		return nil, unverifiedCeph
	}
	if sat != nil {
		return object{"profile": profile, "certificateRef": sat.TrustBundleRef, "subscription": object{"hostname": sat.Hostname, "contentBaseURL": satelliteContentURL(sat)}}, nil
	}
	var bypass []string
	if ref := spec.Networking.EgressProfileRef; ref != "" {
		egress, found := d.index["EgressProfile/"+ref].Spec.(*api.EgressProfileSpec)
		if !found {
			return nil, unverifiedCeph
		}
		bypass = egress.NoProxy
	}
	route := func(base string) (object, error) {
		u, err := url.Parse(base)
		if err != nil || u.Hostname() == "" {
			return nil, unverifiedCeph
		}
		return object{"url": base, "proxied": spec.Networking.EgressProfileRef != "" && !directDestination(u.Hostname(), bypass)}, nil
	}
	baseos, err := route(repositories.BaseOS)
	if err != nil {
		return nil, err
	}
	appstream, err := route(repositories.AppStream)
	if err != nil {
		return nil, err
	}
	return object{"profile": profile, "repositories": object{"baseos": baseos, "appstream": appstream}}, nil
}

func platformProxied(source object) bool {
	repositories, _ := source["repositories"].(object)
	for _, name := range []string{"baseos", "appstream"} {
		if route, _ := repositories[name].(object); route["proxied"] == true {
			return true
		}
	}
	return false
}

func (l cephLayout) place(raw object) (object, []string, error) {
	encoded, err := json.Marshal(raw)
	var doc object
	if err != nil || json.Unmarshal(encoded, &doc) != nil {
		return nil, nil, unverifiedCeph
	}
	placement, _ := doc["placement"].(object)
	if placement == nil {
		return nil, nil, unverifiedCeph
	}
	for key := range placement {
		if !slices.Contains(api.CephPlacementKeys, key) {
			return nil, nil, unverifiedCeph
		}
	}
	var names []string
	if label := textField(placement, "label"); label != "" {
		if placement["hosts"] != nil {
			return nil, nil, unverifiedCeph
		}
		names = slices.Clone(l.labels[label])
		delete(placement, "label")
	} else {
		list, _ := placement["hosts"].([]any)
		for _, v := range list {
			entry, ok := v.(string)
			host := l.names[entry]
			if _, named := l.sites[entry]; named {
				host = entry
			}
			if _, named := l.sites[host]; !ok || !named || slices.Contains(names, host) {
				return nil, nil, unverifiedCeph
			}
			names = append(names, host)
		}
	}
	if len(names) == 0 {
		return nil, nil, unverifiedCeph
	}
	placement["hosts"] = names
	if placement["count_per_host"] == float64(1) {
		delete(placement, "count_per_host")
	}
	return doc, names, nil
}

func (l cephLayout) hostRequest(host string) object {
	scope := maps.Clone(l.core)
	delete(scope, "action")
	delete(scope, "delegated")
	names := []string{}
	images, _ := scope["auxiliary"].([]object)
	for _, a := range images {
		names = append(names, textField(a, "name"))
	}
	pulls := []object{}
	for group := range slices.Chunk(names, 3) {
		pulls = append(pulls, object{"group": "pull-" + strings.ReplaceAll(strings.Join(group, "-"), "_", "-"), "names": group})
	}
	return object{"cluster": scope, "version": "ceph-host-v1", "host": host, "imagesSeconds": 4285, "pulls": pulls}
}
