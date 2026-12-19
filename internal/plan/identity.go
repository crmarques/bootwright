package plan

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
)

// Include values reached through immutable references, excluding credentials,
// live host membership and routing. The engine checks this before observation.
func (g *graph) immutable(o api.Object) (string, error) {
	var fixed []any
	switch s := o.Spec.(type) {
	case *api.MachineProviderSpec:
		backend, err := s.Backend()
		if err != nil {
			return "", fmt.Errorf("%s: %w", o.Identity(), err)
		}
		fixed = backend.Immutable()
		if backend.ManagesNetworks {
			networks := map[string]api.NetworkSpec{}
			for id, obj := range g.index {
				n, ok := obj.Spec.(*api.NetworkSpec)
				if !ok || n.Libvirt == nil || n.Libvirt.ProviderRef != o.Metadata.Name {
					continue
				}
				cfg := *n
				cfg.SiteRefs = nil
				networks[id] = cfg
			}
			fixed = append(fixed, networks)
		}
	case *api.MachineSpec:
		fixed = []any{s.SiteRef, s.OS.Install != nil, s.OS.ClusterInstalled != nil, s.OS.Provided != nil, s.OS.Uninstalled != nil}
		h := s.Hardware
		if h == nil {
			break
		}
		fixed = append(fixed, h.HostRef, h.ProviderRef, h.ProfileRef, h.Firmware)
		if h.RootDisk != nil {
			root := *h.RootDisk
			root.OnRemoval = ""
			if root.OnInstall == "requireBlank" {
				root.OnInstall = ""
			}
			fixed = append(fixed, root)
		}
		disks := slices.Clone(h.DataDisks)
		for i := range disks {
			disks[i].OnRemoval = ""
			if disks[i].OnInstall == "retain" {
				disks[i].OnInstall = ""
			}
		}
		slices.SortFunc(disks, func(a, b api.DataDisk) int { return strings.Compare(a.SerialNumber, b.SerialNumber) })
		fixed = append(fixed, disks)
		if n := s.Network; n != nil {
			addresses := slices.Clone(n.Addresses)
			matches := slices.Clone(n.InterfaceMatches)
			slices.SortFunc(addresses, func(a, b api.MachineAddress) int { return strings.Compare(a.Name, b.Name) })
			slices.SortFunc(matches, func(a, b api.InterfaceMatch) int { return strings.Compare(a.Interface, b.Interface) })
			fixed = append(fixed, n.ConfigRef, n.InstallAddressRef, addresses, matches)
		}
		nics := slices.Clone(h.NICs)
		if h.HostRef != "" {
			host, ok := g.index["BareMetalHost/"+h.HostRef].Spec.(*api.BareMetalHostSpec)
			if !ok {
				return "", fmt.Errorf("unresolved host for %s", o.Identity())
			}
			fixed = append(fixed, host.ProviderRef, host.BMC.Address, strings.ToLower(host.UUID), host.SerialNumber)
			nics = host.MachineNICs()
		}
		slices.SortFunc(nics, func(a, b api.MachineNIC) int { return strings.Compare(a.Name, b.Name) })
		fixed = append(fixed, nics)
	case *api.OpenShiftClusterSpec:
		nodes, access := clusterMembers(s)
		for i := range nodes {
			nodes[i].Labels = nil
			nodes[i].Taints = nil
		}
		for i := range access {
			access[i].CredentialsRef = ""
		}
		fixed = []any{s.Install.Platform, s.Install.Endpoints, s.Networking, s.Security, nodes, access}
		for _, item := range g.index {
			if e, ok := item.Spec.(*api.EnvironmentSpec); ok {
				fixed = append(fixed, e.Domains.Clusters, e.Domains.Base)
				break
			}
		}
	case *api.GitServerSpec:
		if s.Managed != nil {
			binding := g.index["AddonBinding/"+s.Managed.AddonBindingRef].Spec.(*api.AddonBindingSpec)
			fixed = []any{"managed", s.Managed.URL, s.Managed.AddonBindingRef, s.Managed.Namespace, binding.Addon.Name}
		} else {
			fixed = []any{"external", s.External.URL}
		}
	case *api.GitRepositorySpec:
		fixed = []any{s.ServerRef, s.Project, s.Branch}
	case api.ServiceMember:
		var external bool
		switch svc := s.(type) {
		case *api.ProxySpec:
			external = svc.External != nil
		case *api.RegistrySpec:
			external = svc.External != nil
		case *api.NTPServerSpec:
			external = svc.External != nil
		case *api.DNSServerSpec:
			external = svc.External != nil
		}
		fixed = []any{external}
		if managed := s.ManagedBinding(); managed != nil {
			fixed = append(fixed, "managed", managed.MachineRef)
		}
	case *api.GitOpsEngineSpec:
		fixed = []any{s.Managed.AddonBindingRef}
	case *api.GitOpsBindingSpec:
		fixed = []any{s.RepositoryRef, s.EngineRef, s.Destination.Kind}
	case *api.AddonBindingSpec:
		fixed = []any{s.Addon.Name, s.Targets.Kind, s.Direct != nil, s.GitOps != nil}
		if p := s.GitOps; p != nil {
			fixed = append(fixed, p.RepositoryRef, p.Path, p.PerCluster != nil && *p.PerCluster)
		}
	case *api.CephPlacementPolicySpec:
		fixed = []any{s.ClusterRef, s.CrushDeviceClass}
	case *api.CephPoolSpec:
		fixed = []any{s.ClusterRef, cmp.Or(s.NativeName, o.Metadata.Name), s.Role}
		if s.Erasure != nil {
			policy := *s.Erasure
			policy.Plugin = cmp.Or(policy.Plugin, "isa")
			if policy.StripeUnit == nil {
				size := 4096
				policy.StripeUnit = &size
			}
			fixed = append(fixed, policy)
		}
	case *api.CephFilesystemSpec:
		fixed = []any{s.ClusterRef, s.MetadataPoolRef, s.DefaultDataPoolRef}
	case *api.CephSubvolumeSpec:
		fixed = []any{s.ClusterRef, s.FilesystemRef, s.GroupRef}
	case *api.CephRBDImageSpec:
		fixed = []any{s.ClusterRef, s.PoolRef, cmp.Or(s.DataPoolRef, s.PoolRef)}
	case *api.CephClientSpec:
		fixed = []any{s.ClusterRef, s.PoolRef, s.FilesystemRef, s.SubvolumeRef}
	case *api.CephObjectGatewaySpec:
		pools := api.CephGatewayPools{}
		if s.Pools != nil {
			pools = *s.Pools
		}
		fixed = []any{s.ClusterRef, s.ServiceRef, s.Realm, s.ZoneGroup, s.Zone, pools}
	case *api.CephNFSExportSpec:
		fixed = []any{s.ClusterRef, s.ServiceRef, s.FilesystemRef, s.SubvolumeRef}
	case *api.CephSMBResourceSpec:
		fixed = []any{s.ClusterRef, s.SMBClusterRef, s.FilesystemRef, s.SubvolumeRef}
	case *api.CephNVMeoFSubsystemSpec:
		fixed = []any{s.ClusterRef, s.ServiceRef, s.NQN}
	case *api.CephReplicationSpec:
		fixed = []any{s.ClusterRef, s.PeerClusterRef}
	case *api.CephObjectUserSpec:
		fixed = []any{s.ClusterRef, s.ObjectGatewayRef}
	case *api.CephObjectBucketSpec:
		fixed = []any{s.ClusterRef, s.ObjectGatewayRef, s.OwnerRef}
	case *api.CephClusterSpec:
		fixed = []any{s.Topology.BootstrapMachineRef, s.Topology.Stretch, s.Networking.PublicNetworkRefs, s.Networking.ClusterNetworkRefs, s.Security.FIPS != nil && *s.Security.FIPS, s.Vendor, s.Security.CephX, s.Config, s.Topology.SingleHostDefaults}
		fixed = append(fixed, cephFixed(s)...)
	default:
		return "", nil
	}
	data, err := json.Marshal(fixed)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

// CEPH-96: the fields that cephadm cannot change in place, in a form that
// order does not move. The enable_auth of a mgmt-gateway document stays out:
// only a sign-on addition sets it (CEPH-95). A host name is checked by
// CEPH-84.
func cephFixed(s *api.CephClusterSpec) []any {
	hosts := slices.Clone(s.Topology.Hosts)
	for i := range hosts {
		hosts[i].Hostname = ""
		hosts[i].Labels = slices.Sorted(slices.Values(hosts[i].Labels))
	}
	slices.SortFunc(hosts, func(a, b api.CephHost) int { return strings.Compare(a.MachineRef, b.MachineRef) })
	secrets := slices.Clone(s.Orchestration.ServiceSecrets)
	slices.SortFunc(secrets, func(a, b api.CephServiceSecret) int {
		return strings.Compare(a.ServiceRef+" "+a.Path, b.ServiceRef+" "+b.Path)
	})
	services := map[string]any{}
	for i, doc := range s.Orchestration.Services {
		typ, _ := doc["service_type"].(string)
		key := typ
		if id, _ := doc["service_id"].(string); id != "" {
			key += "." + id
		}
		if _, held := services[key]; held {
			key = fmt.Sprintf("%s#%d", key, i)
		}
		if spec, ok := doc["spec"].(map[string]any); ok && typ == "mgmt-gateway" {
			doc = maps.Clone(doc)
			spec = maps.Clone(spec)
			delete(spec, "enable_auth")
			doc["spec"] = spec
		}
		services[key] = doc
	}
	return []any{s.Sources, s.AuxiliaryImages, s.Networking.EgressProfileRef, s.Access.SSH, s.Access.GrafanaRef, hosts, services, secrets}
}

func clusterMembers(s *api.OpenShiftClusterSpec) ([]api.OpenShiftNode, []api.VCenterCredential) {
	nodes := slices.Clone(s.Nodes)
	slices.SortFunc(nodes, func(a, b api.OpenShiftNode) int { return strings.Compare(a.Name, b.Name) })
	var access []api.VCenterCredential
	if s.Access != nil {
		access = slices.Clone(s.Access.VCenterCredentials)
		slices.SortFunc(access, func(a, b api.VCenterCredential) int {
			return strings.Compare(a.ProviderRef+"/"+a.VCenterRef, b.ProviderRef+"/"+b.VCenterRef)
		})
	}
	return nodes, access
}

// Installer choices are part of the approved creation and retry plan.
// They do not redirect verification or invalidate a completed installation.
func (g *graph) clusterInputs(step *Step, s *api.OpenShiftClusterSpec) ([]api.VCenterCredential, error) {
	nodes, access := clusterMembers(s)
	for i := range nodes {
		taints := slices.Clone(nodes[i].Taints)
		slices.SortFunc(taints, func(a, b api.NodeTaint) int {
			if a.Key != b.Key {
				return strings.Compare(a.Key, b.Key)
			}
			return strings.Compare(a.Effect, b.Effect)
		})
		nodes[i].Taints = taints
	}
	settings := s.Install
	settings.Platform, settings.Endpoints = nil, nil
	data, err := json.Marshal([]any{s.Release, settings, s.Placement, s.Kubelet, nodes, g.b.ImageSources[step.ID]})
	if err != nil {
		return nil, err
	}
	step.Initial = fmt.Sprintf("%x", sha256.Sum256(data))
	return access, nil
}

// CEPH-RESOURCES-37/44. Membership is live. Each member keeps its
// original backing identity across omission and re-addition.
func immutableMembers(spec any) map[string]string {
	switch s := spec.(type) {
	case *api.CephNVMeoFSubsystemSpec:
		m := map[string]string{}
		for _, ns := range s.Namespaces {
			m[fmt.Sprint(ns.NSID)] = ns.ImageRef
		}
		return m
	case *api.CephReplicationSpec:
		m := map[string]string{}
		for _, pair := range s.PoolPairs {
			m[pair.PoolRef] = pair.PeerPoolRef + "/" + pair.Mode
		}
		return m
	}
	return nil
}

// NeedsHistoricalIdentity identifies steps that older plans recorded
// without a digest. Never infer the original fields from today's object.
func NeedsHistoricalIdentity(object string) bool {
	kind, _, _ := strings.Cut(object, "/")
	switch api.Kind(kind) {
	case api.CephPlacementPolicy, api.CephPool, api.CephFilesystem, api.CephSubvolume, api.CephRBDImage, api.CephClient, api.CephObjectGateway, api.CephNFSExport, api.CephSMBResource, api.CephNVMeoFSubsystem, api.CephReplication, api.GitOpsBinding, api.GitOpsEngine, api.Proxy, api.Registry, api.NTPServer, api.DNSServer, api.ArtifactServer:
		return true
	}
	return false
}

func HistoricalIdentity(b *blueprint.Admission, object string) (string, map[string]string, error) {
	for _, o := range b.Objects {
		if o.Identity() == object && NeedsHistoricalIdentity(object) {
			digest, err := (&graph{b: b}).immutable(o)
			if err != nil {
				return "", nil, err
			}
			if digest != "" {
				return digest, immutableMembers(o.Spec), nil
			}
		}
	}
	return "", nil, fmt.Errorf("apply.pending-object: missing recorded identity for %s", object)
}
