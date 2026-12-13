package v1alpha1

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// OpenShiftClusterSpec supplies the installation baseline. Git owns the
// target release after hand-off to the openshift-release package.
type OpenShiftClusterSpec struct {
	Release    OpenShiftRelease     `json:"release"`
	Install    OpenShiftInstall     `json:"install"`
	Networking *OpenShiftNetworking `json:"networking,omitempty"`
	Security   *OpenShiftSecurity   `json:"security,omitempty"`
	Kubelet    *OpenShiftKubelet    `json:"kubelet,omitempty"`
	Access     *OpenShiftAccess     `json:"access,omitempty" explicit:"*"`
	Placement  *OpenShiftPlacement  `json:"placement,omitempty" explicit:"*"`
	Nodes      []OpenShiftNode      `json:"nodes" explicit:"*"`
}

type OpenShiftRelease struct {
	Version string `json:"version"`
	Channel string `json:"channel,omitempty"`
}

var channelName = regexp.MustCompile(`^[a-zA-Z0-9][-a-zA-Z0-9.]{0,126}$`)
var standardChannel = regexp.MustCompile(`^(?:stable|fast|candidate|eus)-([0-9]+\.[0-9]+)$`)

// ValidChannel checks consistency only. The update service determines
// which releases are reachable, including those on custom channels.
func (r OpenShiftRelease) ValidChannel() bool {
	if !releaseNumber.MatchString(r.Version) || !channelName.MatchString(r.Channel) {
		return false
	}
	match := standardChannel.FindStringSubmatch(r.Channel)
	if match == nil {
		return true
	}
	target := match[1] + ".0"
	baseline := r.Version[:strings.LastIndexByte(r.Version, '.')] + ".0"
	return releaseNumber.MatchString(target) && !advances(target, baseline)
}

type OpenShiftInstall struct {
	Platform                    *OpenShiftPlatform   `json:"platform,omitempty"`
	Endpoints                   *OpenShiftEndpoints  `json:"endpoints,omitempty" explicit:"*"`
	Agent                       *OpenShiftAgent      `json:"agent,omitempty"`
	PullSecretRef               string               `json:"pullSecretRef"`
	NodeSSH                     OpenShiftNodeSSH     `json:"nodeSSH"`
	AdditionalTrustBundleRefs   []string             `json:"additionalTrustBundleRefs,omitzero"`
	AdditionalTrustBundlePolicy string               `json:"additionalTrustBundlePolicy,omitempty" enum:"Always,Proxyonly"`
	EgressProfileRef            string               `json:"egressProfileRef,omitempty"`
	NTP                         []ServerReference    `json:"ntp,omitzero"`
	Registries                  *OpenShiftRegistries `json:"registries,omitempty"`
}

type OpenShiftPlatform struct {
	Baremetal *OpenShiftBaremetal `json:"baremetal,omitempty"`
	VSphere   *struct{}           `json:"vsphere,omitempty"`
	None      *struct{}           `json:"none,omitempty"`
}

type OpenShiftBaremetal struct {
	ProvisioningNetwork string `json:"provisioningNetwork,omitempty" enum:"disabled,managed,unmanaged"`
}

type OpenShiftPlacement struct {
	Spread []NodeSpread `json:"spread"`
}

type NodeSpread struct {
	Role        string `json:"role" enum:"controlPlane,worker,infra"`
	Across      string `json:"across" enum:"host,site"`
	Enforcement string `json:"enforcement,omitempty" enum:"preferred,required"`
}

type OpenShiftAccess struct {
	VCenterCredentials []VCenterCredential `json:"vCenterCredentials"`
}

type VCenterCredential struct {
	ProviderRef    string `json:"providerRef"`
	VCenterRef     string `json:"vCenterRef"`
	CredentialsRef string `json:"credentialsRef"`
}

type OpenShiftEndpoints struct {
	API         *OpenShiftEndpoint `json:"api,omitempty"`
	APIInternal *OpenShiftEndpoint `json:"apiInternal,omitempty"`
	Ingress     *OpenShiftEndpoint `json:"ingress,omitempty"`
}

type OpenShiftEndpoint struct {
	Address string                   `json:"address,omitempty"`
	Source  *OpenShiftEndpointSource `json:"source,omitempty"`
}

type OpenShiftEndpointSource struct {
	Type            string `json:"type,omitempty" enum:"installer,external,loadBalancer,node"`
	LoadBalancerRef string `json:"loadBalancerRef,omitempty"`
	BindAddressRef  string `json:"bindAddressRef,omitempty"`
}

type OpenShiftAgent struct {
	RedfishVirtualMedia *RedfishVirtualMedia `json:"redfishVirtualMedia,omitempty"`
}

type RedfishVirtualMedia struct {
	ArtifactServer ServerReference `json:"artifactServer" explicit:"*"`
}

type OpenShiftNodeSSH struct {
	KeyPairRef string `json:"keyPairRef"`
}

type OpenShiftRegistries struct {
	Sources []ImageSource `json:"sources" explicit:"*"`
}

type OpenShiftNetworking struct {
	MachineNetworkRefs  []string             `json:"machineNetworkRefs,omitzero"`
	ClusterNetwork      []ClusterNetwork     `json:"clusterNetwork,omitzero"`
	ServiceNetwork      []string             `json:"serviceNetwork,omitzero"`
	OVNKubernetesConfig *OVNKubernetesConfig `json:"ovnKubernetesConfig,omitempty"`
}

type ClusterNetwork struct {
	CIDR       string `json:"cidr,omitempty"`
	HostPrefix *int   `json:"hostPrefix,omitempty"`
}

type OVNKubernetesConfig struct {
	MTU           *int              `json:"mtu,omitempty"`
	GatewayConfig *OVNGatewayConfig `json:"gatewayConfig,omitempty"`
}

type OVNGatewayConfig struct {
	RoutingViaHost *bool  `json:"routingViaHost,omitempty"`
	IPForwarding   string `json:"ipForwarding,omitempty" enum:"Restricted,Global"`
}

type OpenShiftSecurity struct {
	FIPS           *FIPSConfig              `json:"fips,omitempty"`
	DiskEncryption *OpenShiftDiskEncryption `json:"diskEncryption,omitempty"`
}

type OpenShiftDiskEncryption struct {
	Unlock OpenShiftUnlock `json:"unlock"`
	Roles  []string        `json:"roles,omitzero"`
}

type OpenShiftUnlock struct {
	TPM2 struct{} `json:"tpm2"`
}

type OpenShiftKubelet struct {
	AutoSizingReserved *bool `json:"autoSizingReserved,omitempty"`
}

type OpenShiftNode struct {
	Name       string            `json:"name"`
	FQDN       string            `json:"fqdn,omitempty"`
	Role       string            `json:"role" enum:"controlPlane,worker,infra"`
	MachineRef string            `json:"machineRef"`
	Labels     map[string]string `json:"labels,omitzero"`
	Taints     []NodeTaint       `json:"taints,omitzero"`
}

type NodeTaint struct {
	Key    string  `json:"key"`
	Effect string  `json:"effect" enum:"NoSchedule,PreferNoSchedule,NoExecute"`
	Value  *string `json:"value,omitempty"`
}

func (s OpenShiftClusterSpec) validate() error {
	if !releaseNumber.MatchString(s.Release.Version) {
		return errors.New("spec.release.version requires major.minor.patch")
	}
	if s.Release.Channel != "" && !s.Release.ValidChannel() {
		return fmt.Errorf("spec.release.channel is invalid or targets a release earlier than %s", s.Release.Version)
	}
	if platform := s.Install.Platform; platform != nil {
		bare, vs, none := platform.Baremetal != nil, platform.VSphere != nil, platform.None != nil
		if (bare || vs || none) && !exactlyOne(bare, vs, none) {
			return errors.New("spec.install.platform permits at most one platform")
		}
	}
	if s.Install.AdditionalTrustBundlePolicy != "" && len(s.Install.AdditionalTrustBundleRefs) == 0 {
		return errors.New("spec.install.additionalTrustBundlePolicy requires additionalTrustBundleRefs")
	}
	if s.Security != nil && s.Security.DiskEncryption != nil {
		for i, role := range s.Security.DiskEncryption.Roles {
			if role != "controlPlane" && role != "worker" && role != "infra" {
				return fmt.Errorf("spec.security.diskEncryption.roles[%d] is invalid", i)
			}
		}
	}
	names, machines := make(map[string]bool), make(map[string]bool)
	var controlPlane int
	for i, node := range s.Nodes {
		if !validName(node.Name) {
			return fmt.Errorf("spec.nodes[%d].name requires a DNS label", i)
		}
		if node.FQDN != "" && !validDomain(node.FQDN) {
			return fmt.Errorf("spec.nodes[%d].fqdn requires a valid DNS name", i)
		}
		if err := validateLabels(node.Labels); err != nil {
			return fmt.Errorf("spec.nodes[%d].labels: %w", i, err)
		}
		if names[node.Name] || machines[node.MachineRef] {
			return fmt.Errorf("spec.nodes[%d] repeats a node name or machineRef", i)
		}
		names[node.Name], machines[node.MachineRef] = true, true
		taints := make(map[[2]string]bool)
		for j, t := range node.Taints {
			key := [2]string{t.Key, t.Effect}
			if !validKey(t.Key) || t.Value != nil && !validValue(*t.Value) || taints[key] {
				return fmt.Errorf("spec.nodes[%d].taints[%d] needs a valid and unique key and effect pair and a valid label value", i, j)
			}
			taints[key] = true
		}
		if node.Role == "controlPlane" {
			controlPlane++
		}
	}
	if controlPlane != 1 && controlPlane != 3 && controlPlane != 4 && controlPlane != 5 {
		return errors.New("spec.nodes requires 1, 3, 4 or 5 control plane nodes")
	}
	if controlPlane == 1 && len(s.Nodes) > 1 {
		return errors.New("spec.nodes cannot mix a single control plane node with workers or infra nodes")
	}
	return s.Install.validateEndpoints(len(s.Nodes) == 1)
}

func (s OpenShiftAccess) validate() error {
	if len(s.VCenterCredentials) == 0 {
		return errors.New("vCenterCredentials cannot be empty")
	}
	seen := make(map[[2]string]bool)
	for i, c := range s.VCenterCredentials {
		id := [2]string{c.ProviderRef, c.VCenterRef}
		if !validName(c.ProviderRef) || !validName(c.VCenterRef) || !validName(c.CredentialsRef) || seen[id] {
			return fmt.Errorf("vCenterCredentials[%d] requires valid references and a unique provider and vCenter pair", i)
		}
		seen[id] = true
	}
	return nil
}

func (s OpenShiftPlacement) validate() error {
	if len(s.Spread) == 0 {
		return errors.New("spread cannot be empty")
	}
	seen := make(map[[2]string]bool)
	for i, r := range s.Spread {
		id := [2]string{r.Role, r.Across}
		if seen[id] {
			return fmt.Errorf("spread[%d] duplicates a role and domain pair", i)
		}
		seen[id] = true
	}
	return nil
}

func (e *OpenShiftEndpoint) sourceType(single bool) string {
	if e != nil && e.Source != nil && e.Source.Type != "" {
		return e.Source.Type
	}
	if single {
		return "node"
	}
	return "installer"
}

func (s OpenShiftInstall) validateEndpoints(single bool) error {
	var endpoints OpenShiftEndpoints
	if s.Endpoints != nil {
		endpoints = *s.Endpoints
	}
	if endpoints.APIInternal == nil {
		endpoints.APIInternal = endpoints.API
	}
	// Platform none is implicit for a single node or an external API.
	none := single || endpoints.API.sourceType(single) != "installer"
	if p := s.Platform; p != nil && (p.None != nil || p.VSphere != nil || p.Baremetal != nil) {
		none = p.None != nil
	}
	for _, slot := range []struct {
		name     string
		endpoint *OpenShiftEndpoint
	}{
		{"api", endpoints.API}, {"apiInternal", endpoints.APIInternal}, {"ingress", endpoints.Ingress},
	} {
		e := slot.endpoint
		source := e.sourceType(single)
		if single && (!none || source != "node" && source != "external") ||
			!single && (source == "node" || none == (source == "installer")) {
			return fmt.Errorf("spec.install.endpoints.%s source conflicts with the platform or topology", slot.name)
		}
		if source == "node" || source == "loadBalancer" {
			if e != nil && e.Address != "" {
				return fmt.Errorf("spec.install.endpoints.%s cannot override a resolved address", slot.name)
			}
		} else {
			if e == nil {
				return fmt.Errorf("spec.install.endpoints.%s is required", slot.name)
			}
			if ip, err := netip.ParseAddr(e.Address); err != nil || !usableIP(ip) {
				return fmt.Errorf("spec.install.endpoints.%s.address requires an IP address", slot.name)
			}
		}
	}
	if !none {
		api, _ := netip.ParseAddr(endpoints.API.Address)
		internal, _ := netip.ParseAddr(endpoints.APIInternal.Address)
		ingress, _ := netip.ParseAddr(endpoints.Ingress.Address)
		if api != internal || api == ingress {
			return errors.New("spec.install.endpoints requires the same API and internal API address and a distinct ingress VIP")
		}
	}
	return nil
}

func (s OpenShiftEndpointSource) validate() error {
	if s.Type == "loadBalancer" && s.LoadBalancerRef == "" {
		return errors.New("loadBalancer requires loadBalancerRef")
	}
	if s.Type != "loadBalancer" && (s.LoadBalancerRef != "" || s.BindAddressRef != "") {
		return errors.New("loadBalancerRef and bindAddressRef require a loadBalancer source")
	}
	return nil
}
