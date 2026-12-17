package providers

import (
	"cmp"
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
)

var installUnverified = errors.New("installer identity or inputs unverified")

type installNode struct {
	spec    api.OpenShiftNode
	machine *api.MachineSpec
	host    string
	net     nodeNetwork
	tpm     bool
}

type installDocuments struct {
	install, agent object
	manifests      []object
	nodes          []installNode
	rendezvous     string
	vsphere        *api.VSphereDomain
}

func (p *runtime) mediaServer(ref api.ServerReference) (string, string, string, error) {
	svc, ok := p.index["ArtifactServer/"+ref.ServerRef].Spec.(*api.ArtifactServerSpec)
	if !ok {
		return "", "", "", layoutError
	}
	machine, ok := p.index["Machine/"+svc.MachineRef].Spec.(*api.MachineSpec)
	if !ok || machine.Access == nil || machine.Access.Local == nil {
		return "", "", "", layoutError
	}
	addr, err := api.ServiceAddress(p.b.Objects, api.ManagedService{MachineRef: svc.MachineRef, BindAddress: svc.BindAddress, Endpoints: svc.Endpoints}, ref.EndpointRef)
	if err != nil {
		return "", "", "", err
	}
	return "https://" + net.JoinHostPort(addr, strconv.Itoa(api.ServicePort(api.ArtifactServer, svc.Port))), services.ContentRoot(p.active.Name, api.ArtifactServer, ref.ServerRef) + "/public", svc.TLS.SecretRef, nil
}

func (d *installDocuments) manifest(file, version, kind, name string, spec object) {
	doc := object{"apiVersion": version, "kind": kind, "metadata": object{"name": name}, "spec": spec}
	d.manifests = append(d.manifests, object{"apiVersion": version, "kind": kind, "file": file, "name": name, "content": doc})
}

func (p *runtime) documents(name string) (installDocuments, error) {
	d := installDocuments{manifests: []object{}}
	o := p.index["OpenShiftCluster/"+name]
	spec, ok := o.Spec.(*api.OpenShiftClusterSpec)
	if !ok {
		return d, layoutError
	}
	apps, ok := delivery.TargetFact(p.b, o, "appsDomain")
	if !ok {
		return d, layoutError
	}
	domain := strings.TrimPrefix(apps, "apps."+name+".")
	in := spec.Install
	var hosts []object
	nodes := slices.Clone(spec.Nodes)
	slices.SortFunc(nodes, func(a, b api.OpenShiftNode) int { return strings.Compare(a.Name, b.Name) })
	masters := 0
	networks := map[string]bool{}
	for _, node := range nodes {
		machine, ok := p.index["Machine/"+node.MachineRef].Spec.(*api.MachineSpec)
		if !ok || machine.Hardware == nil {
			return d, layoutError
		}
		nw, err := p.network(node.MachineRef)
		if err != nil {
			return d, err
		}
		role := "worker"
		if node.Role == "controlPlane" {
			role = "master"
			masters++
			if d.rendezvous == "" {
				d.rendezvous = nw.Install
			}
		}
		host := cmp.Or(node.FQDN, node.Name+"."+name+"."+domain)
		entry := object{"hostname": host, "role": role, "interfaces": nw.Interfaces, "networkConfig": nw.State}
		if disk := machine.Hardware.RootDisk; disk != nil && disk.Discover == nil {
			hint := object{}
			if disk.SerialNumber != "" {
				hint["serialNumber"] = disk.SerialNumber
			}
			if disk.WWN != "" {
				hint["wwn"] = disk.WWN
			}
			if len(hint) == 0 {
				return d, installUnverified
			}
			entry["rootDeviceHints"] = hint
		}
		hosts = append(hosts, entry)
		tpm := false
		if spec.Security != nil && spec.Security.DiskEncryption != nil {
			roles := spec.Security.DiskEncryption.Roles
			tpm = len(roles) == 0 || slices.Contains(roles, node.Role)
		}
		d.nodes = append(d.nodes, installNode{node, machine, host, nw, tpm})
		if spec.Networking == nil || len(spec.Networking.MachineNetworkRefs) == 0 {
			for _, obj := range p.b.Objects {
				n, ok := obj.Spec.(*api.NetworkSpec)
				if !ok || len(n.SiteRefs) > 0 && !slices.Contains(n.SiteRefs, machine.SiteRef) {
					continue
				}
				for _, subnet := range []*api.Subnet{n.IPv4, n.IPv6} {
					if subnet == nil {
						continue
					}
					_, block, err := net.ParseCIDR(subnet.CIDR)
					if err == nil && block.Contains(net.ParseIP(nw.Install)) {
						networks[obj.Metadata.Name] = true
					}
				}
			}
		}
	}
	if masters == 0 {
		return d, layoutError
	}
	d.agent = object{"apiVersion": "v1beta1", "kind": "AgentConfig", "metadata": object{"name": name}, "rendezvousIP": d.rendezvous, "hosts": hosts}
	if len(in.NTP) > 0 {
		servers, err := p.servers("NTPServer", in.NTP)
		if err != nil {
			return d, err
		}
		d.agent["additionalNTPSources"] = servers
		for _, role := range []string{"master", "worker"} {
			if role == "master" || len(nodes) > masters {
				d.manifests = append(d.manifests, chronyManifest(role, servers))
			}
		}
	}
	networking := object{"networkType": "OVNKubernetes"}
	var refs []string
	if cfg := spec.Networking; cfg != nil {
		refs = cfg.MachineNetworkRefs
		if len(cfg.ClusterNetwork) > 0 {
			networking["clusterNetwork"] = cfg.ClusterNetwork
		}
		if len(cfg.ServiceNetwork) > 0 {
			networking["serviceNetwork"] = cfg.ServiceNetwork
		}
		if cfg.OVNKubernetesConfig != nil {
			d.manifest("bootwright-00-ovn-network.yaml", "operator.openshift.io/v1", "Network", "cluster", object{"defaultNetwork": object{"type": "OVNKubernetes", "ovnKubernetesConfig": cfg.OVNKubernetesConfig}})
		}
	}
	if len(refs) == 0 {
		for ref := range networks {
			refs = append(refs, ref)
		}
		slices.Sort(refs)
	}
	var subnets []object
	for _, ref := range refs {
		n, ok := p.index["Network/"+ref].Spec.(*api.NetworkSpec)
		if !ok {
			return d, layoutError
		}
		for _, sub := range []*api.Subnet{n.IPv4, n.IPv6} {
			if sub != nil {
				subnets = append(subnets, object{"cidr": sub.CIDR})
			}
		}
	}
	if len(subnets) == 0 {
		return d, layoutError
	}
	networking["machineNetwork"] = subnets
	platform := object{"none": object{}}
	switch spec.EffectivePlatform(spec.AllVSphereNodes(p.index)) {
	case api.PlatformVSphere:
		resolved := spec.ResolveEndpoints(p.index, "")
		if resolved.API.Address == "" || resolved.Ingress.Address == "" {
			return d, layoutError
		}
		installs := map[string]string{}
		for _, n := range d.nodes {
			installs[n.spec.MachineRef] = n.net.Install
		}
		domain, err := spec.VSphereDomain(p.index, func(ref string) string { return installs[ref] })
		if err != nil {
			return d, err
		}
		d.vsphere = &domain
		platform = object{"vsphere": vspherePlatform(domain, resolved.API.Address, resolved.Ingress.Address)}
	case api.PlatformBaremetal:
		resolved := spec.ResolveEndpoints(p.index, "")
		if resolved.API.Address == "" || resolved.Ingress.Address == "" {
			return d, layoutError
		}
		bm := object{"apiVIPs": []string{resolved.API.Address}, "ingressVIPs": []string{resolved.Ingress.Address}}
		if in.Platform != nil && in.Platform.Baremetal != nil {
			if v := in.Platform.Baremetal.ProvisioningNetwork; v != "" {
				bm["provisioningNetwork"] = strings.ToUpper(v[:1]) + v[1:]
			}
		}
		platform = object{"baremetal": bm}
	}
	d.install = object{"apiVersion": "v1", "baseDomain": domain, "metadata": object{"name": name}, "controlPlane": object{"name": "master", "replicas": masters}, "compute": []object{{"name": "worker", "replicas": len(nodes) - masters}}, "networking": networking, "platform": platform, "pullSecret": "", "sshKey": ""}
	if spec.Security != nil && spec.Security.FIPS != nil {
		d.install["fips"] = openshiftFIPS(spec)
	}
	if in.AdditionalTrustBundlePolicy != "" {
		d.install["additionalTrustBundlePolicy"] = in.AdditionalTrustBundlePolicy
	}
	if spec.Kubelet != nil && orDefault(spec.Kubelet.AutoSizingReserved, false) {
		for _, role := range []string{"master", "worker"} {
			if role == "worker" && len(nodes) == masters {
				continue
			}
			d.manifest("bootwright-kubelet-"+role+".yaml", "machineconfiguration.openshift.io/v1", "KubeletConfig", "bootwright-"+role, object{"autoSizingReserved": true, "machineConfigPoolSelector": object{"matchLabels": object{"pools.operator.machineconfiguration.openshift.io/" + role: ""}}})
		}
	}
	return d, nil
}

// openshiftIdentity proves which cluster answers: the ClusterVersion's
// cluster id, once the version reports Available.
func openshiftIdentity(ctx context.Context, c cluster) (string, error) {
	version, err := c.get(ctx, api.ResourceCheck{APIVersion: "config.openshift.io/v1", Kind: "ClusterVersion", Name: "version"})
	if err != nil {
		return "", err
	}
	id := textField(version, "spec.clusterID")
	if id == "" || !condition(version, "Available", "True", "") {
		return "", runner.InvalidAccess
	}
	return id, nil
}

func (p *runtime) oc(cluster string) (string, error) {
	return p.clusterTool(cluster, "oc")
}
func (p *runtime) clusterTool(cluster, tool string) (string, error) {
	c, ok := p.index["OpenShiftCluster/"+cluster].Spec.(*api.OpenShiftClusterSpec)
	if !ok {
		return "", installUnverified
	}
	version := p.installationVersion(cluster, c.Release.Version)
	state, err := p.active.Records()
	if err != nil {
		return "", err
	}
	rec := state.Records["OpenShiftCluster/"+cluster]
	if rec.Outcome == "done" {
		version = verifiedRelease(rec)
		if version == "" {
			return "", installUnverified
		}
		if !p.sealed || p.op.Tools["running/"+version].Version != "" {
			return p.selectedClient(tool, "running/"+version)
		}
	}
	return p.tool(tool, version)
}

// proxyChoice is the selected route to a Proxy. A credential is named, never read.
type proxyChoice struct {
	http, https, ca, credentials string
	noProxy                      []string
}

func (p *runtime) proxyChoice(ref string) (proxyChoice, error) {
	profile, ok := p.index["EgressProfile/"+ref].Spec.(*api.EgressProfileSpec)
	if !ok {
		return proxyChoice{}, layoutError
	}
	spec, ok := p.index["Proxy/"+profile.ProxyRef].Spec.(*api.ProxySpec)
	if !ok {
		return proxyChoice{}, layoutError
	}
	choice := proxyChoice{noProxy: profile.NoProxy}
	if v := spec.External; v != nil {
		if v.TLS != nil && v.TLS.Verification == "unverified" {
			return proxyChoice{}, installUnverified
		}
		choice.http, choice.https, choice.credentials = v.HTTPProxy, v.HTTPSProxy, v.CredentialsRef
		if v.TLS != nil {
			choice.ca = v.TLS.TrustBundleRef
		}
		return choice, nil
	}
	m := spec.Managed
	addr, err := api.ServiceAddress(p.b.Objects, m.ManagedService, profile.EndpointRef)
	if err != nil {
		return proxyChoice{}, err
	}
	choice.http = "http://" + net.JoinHostPort(addr, strconv.Itoa(api.ServicePort(api.Proxy, m.Port)))
	choice.https = choice.http
	return choice, nil
}

func (c proxyChoice) render(noProxy []string) (object, object) {
	config, build := object{}, object{}
	if c.http != "" {
		config["httpProxy"] = c.http
		build["HTTP_PROXY"] = c.http
	}
	if c.https != "" {
		config["httpsProxy"] = c.https
		build["HTTPS_PROXY"] = c.https
	}
	if len(noProxy) > 0 {
		value := strings.Join(noProxy, ",")
		config["noProxy"] = value
		build["NO_PROXY"] = value
	}
	return config, build
}

// A build inherits only the selected route. Never pass the controller's
// process environment or credentials embedded in a proxy URL. A consumer that
// cannot lend a credential refuses a Proxy that asks for one.
func (p *runtime) proxy(ref string) (object, object, string, error) {
	choice, err := p.proxyChoice(ref)
	if err != nil {
		return nil, nil, "", err
	}
	if choice.credentials != "" {
		return nil, nil, "", installUnverified
	}
	entries := make([]string, len(choice.noProxy))
	for i, entry := range choice.noProxy {
		entries[i] = api.NoProxyEntry(entry)
	}
	config, build := choice.render(entries)
	return config, build, choice.ca, nil
}

// The installer bypasses the proxy for the declared entries, the cluster's own
// domain and its machine networks. The cluster network operator adds the
// cluster and service networks, api-int, .svc and .cluster.local itself.
func installNoProxy(declared []string, domain string, machineNetworks []string) []string {
	var entries []string
	for _, entry := range declared {
		entry = api.NoProxyEntry(entry)
		if entry == "*" {
			return []string{"*"}
		}
		entries = append(entries, entry)
	}
	for _, entry := range append(machineNetworks, "."+domain) {
		if !slices.Contains(entries, entry) {
			entries = append(entries, entry)
		}
	}
	return entries
}

func (d clusterInstall) openshiftAccess(nodes []installNode) []engine.Access {
	target := d.index["OpenShiftCluster/"+d.name]
	apiURL, ok := delivery.TargetFact(d.b, target, "apiUrl")
	apps, found := delivery.TargetFact(d.b, target, "appsDomain")
	if !ok || !found {
		return nil
	}
	out := []engine.Access{
		{Name: "api", Value: apiURL},
		{Name: "apiInternal", Value: strings.Replace(apiURL, "//api.", "//api-int.", 1)},
		{Name: "console", Value: "https://console-openshift-console." + apps},
	}
	members := make([]engine.Access, len(nodes))
	for i, n := range nodes {
		members[i] = engine.Access{Name: "node", Value: n.host, Detail: n.spec.Role}
	}
	slices.SortFunc(members, func(a, b engine.Access) int { return strings.Compare(a.Value, b.Value) })
	out = append(out, members...)
	return append(out, engine.Access{Name: "login", Value: "kubeadmin", Detail: "kubeadmin-password", Secret: "OpenShiftCluster/" + d.name})
}
