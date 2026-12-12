package v1alpha1

import (
	"errors"
	"fmt"
)

// OpenShiftClusterSpec supplies the installation baseline. Git owns the
// target release after hand-off to the openshift-release package.
type OpenShiftClusterSpec struct {
	Release    OpenShiftRelease     `json:"release"`
	Install    OpenShiftInstall     `json:"install"`
	Networking *OpenShiftNetworking `json:"networking,omitempty"`
	Security   *OpenShiftSecurity   `json:"security,omitempty"`
	Kubelet    *OpenShiftKubelet    `json:"kubelet,omitempty"`
	Nodes      []OpenShiftNode      `json:"nodes"`
}

type OpenShiftRelease struct {
	Version string `json:"version"`
	Channel string `json:"channel,omitempty"`
}

type OpenShiftInstall struct {
	Platform                    *OpenShiftPlatform   `json:"platform,omitempty"`
	Endpoints                   *OpenShiftEndpoints  `json:"endpoints,omitempty"`
	Agent                       *OpenShiftAgent      `json:"agent,omitempty"`
	PullSecretRef               string               `json:"pullSecretRef"`
	NodeSSH                     OpenShiftNodeSSH     `json:"nodeSSH"`
	AdditionalTrustBundleRefs   []string             `json:"additionalTrustBundleRefs,omitzero"`
	AdditionalTrustBundlePolicy string               `json:"additionalTrustBundlePolicy,omitempty" enum:"Always,Proxyonly"`
	Proxy                       *ProxyReference      `json:"proxy,omitempty"`
	NTP                         []ServerReference    `json:"ntp,omitzero"`
	Registries                  *OpenShiftRegistries `json:"registries,omitempty"`
}

type OpenShiftPlatform struct {
	Baremetal *OpenShiftBaremetal `json:"baremetal,omitempty"`
	VSphere   *OpenShiftVSphere   `json:"vsphere,omitempty"`
	None      *struct{}           `json:"none,omitempty"`
}

type OpenShiftBaremetal struct {
	ProvisioningNetwork string `json:"provisioningNetwork,omitempty" enum:"disabled,managed,unmanaged"`
}

type OpenShiftVSphere struct {
	VCenterCredentials []VCenterCredential `json:"vcenterCredentials"`
}

type VCenterCredential struct {
	Server         string `json:"server"`
	CredentialsRef string `json:"credentialsRef"`
}

type OpenShiftEndpoints struct {
	API     *OpenShiftEndpoint `json:"api,omitempty"`
	APIInt  *OpenShiftEndpoint `json:"api-int,omitempty"`
	Ingress *OpenShiftEndpoint `json:"ingress,omitempty"`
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
	ArtifactServerEndpoint ServerReference `json:"artifactServerEndpoint"`
}

type OpenShiftNodeSSH struct {
	KeyPairRef string `json:"keyPairRef"`
}

type OpenShiftRegistries struct {
	Mirror             *RegistryMirror       `json:"mirror,omitempty"`
	ImageDigestSources []ImageDigestSource   `json:"imageDigestSources,omitzero"`
	Credentials        []RegistryCredentials `json:"credentials,omitzero"`
}

type RegistryMirror struct {
	RegistryRef string `json:"registryRef,omitempty"`
	EndpointRef string `json:"endpointRef,omitempty"`
}

type ImageDigestSource struct {
	Source       string   `json:"source"`
	Mirrors      []string `json:"mirrors"`
	SourcePolicy string   `json:"sourcePolicy,omitempty" enum:"NeverContactSource,AllowContactingSource"`
}

type RegistryCredentials struct {
	Registry       string `json:"registry"`
	CredentialsRef string `json:"credentialsRef"`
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
		if names[node.Name] || machines[node.MachineRef] {
			return fmt.Errorf("spec.nodes[%d] repeats a node name or machineRef", i)
		}
		names[node.Name], machines[node.MachineRef] = true, true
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
