package v1alpha1

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// MachineProviderSpec selects the provisioning mechanism for a group of machines.
// Its networkAttachments attach machine NICs to one or more networks.
type MachineProviderSpec struct {
	Baremetal *BaremetalProvider `json:"baremetal,omitempty" arm:"true"`
	Libvirt   *LibvirtProvider   `json:"libvirt,omitempty" arm:"true"`
	VSphere   *VSphereProvider   `json:"vsphere,omitempty" arm:"true"`
	KubeVirt  *KubeVirtProvider  `json:"kubevirt,omitempty" arm:"true"`
}

type BaremetalProvider struct {
	NetworkAttachments []NetworkAttachment `json:"networkAttachments,omitzero" explicit:"*"`
	Defaults           *BaremetalDefaults  `json:"defaults,omitempty"`
}

type BaremetalDefaults struct {
	BMC *BMCDefaults `json:"bmc,omitempty"`
}

type BMCDefaults struct {
	CredentialsRef string    `json:"credentialsRef,omitempty"`
	TLS            *BMCTrust `json:"tls,omitempty"`
}

// BMCTrust allows a shared CA. Each verification exception belongs on the BareMetalHost.
type BMCTrust struct {
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type LibvirtProvider struct {
	NetworkAttachments []LibvirtAttachment `json:"networkAttachments,omitzero" explicit:"*"`
	MachineRef         string              `json:"machineRef" explicit:"*"`
	CapacityReserve    *CapacityReserve    `json:"capacityReserve,omitempty"`
	MachineProfiles    []MachineProfile    `json:"machineProfiles,omitzero"`
}

type CapacityReserve struct {
	MemoryMiB *int `json:"memoryMiB,omitempty"`
	DiskGiB   *int `json:"diskGiB,omitempty"`
}

type VSphereProvider struct {
	NetworkAttachments []VSphereAttachment `json:"networkAttachments,omitzero" explicit:"*"`
	VCenters           []VCenter           `json:"vcenters" explicit:"*"`
	Placements         []VSpherePlacement  `json:"placements" explicit:"*"`
	MachineProfiles    []MachineProfile    `json:"machineProfiles,omitzero"`
}

type VCenter struct {
	Name           string `json:"name"`
	Server         string `json:"server"`
	Port           *int   `json:"port,omitempty"`
	CredentialsRef string `json:"credentialsRef"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type VSpherePlacement struct {
	Name           string `json:"name"`
	VCenterRef     string `json:"vCenterRef"`
	Datacenter     string `json:"datacenter"`
	ComputeCluster string `json:"computeCluster"`
	ResourcePool   string `json:"resourcePool"`
	Datastore      string `json:"datastore"`
	Folder         string `json:"folder"`

	ISOStaging *ISOStaging `json:"isoStaging,omitempty"`
}

type ISOStaging struct {
	Datastore string `json:"datastore,omitempty"`
	Folder    string `json:"folder,omitempty"`
}

type KubeVirtProvider struct {
	NetworkAttachments []KubeVirtAttachment `json:"networkAttachments,omitzero" explicit:"*"`
	HostClusterRef     string               `json:"hostClusterRef,omitempty" explicit:"*"`
	KubeconfigRef      string               `json:"kubeconfigRef,omitempty" explicit:"*"`
	Namespace          string               `json:"namespace" explicit:"*"`
	NamespaceSource    string               `json:"namespaceSource,omitempty" enum:"managed,existing"`
	NamespaceLabels    map[string]string    `json:"namespaceLabels,omitzero"`
	Requires           []string             `json:"requires,omitzero"`
	StorageClassName   string               `json:"storageClassName,omitempty"`
	MachineProfiles    []MachineProfile     `json:"machineProfiles,omitzero"`
}

type NetworkAttachment struct {
	Name               string   `json:"name"`
	UntaggedNetworkRef string   `json:"untaggedNetworkRef,omitempty"`
	TaggedNetworkRefs  []string `json:"taggedNetworkRefs,omitzero"`
}

type LibvirtAttachment struct {
	NetworkAttachment
	Bridge string `json:"bridge"`
}
type VSphereAttachment struct {
	NetworkAttachment
	Portgroup string `json:"portgroup"`
}
type KubeVirtAttachment struct {
	NetworkAttachment
	HostNetwork HostNetwork `json:"hostNetwork"`
}

// attachments exposes the common network view used by address validation.
func (s MachineProviderSpec) attachments() []NetworkAttachment {
	var out []NetworkAttachment
	switch {
	case s.Baremetal != nil:
		return s.Baremetal.NetworkAttachments
	case s.Libvirt != nil:
		for _, a := range s.Libvirt.NetworkAttachments {
			out = append(out, a.NetworkAttachment)
		}
	case s.VSphere != nil:
		for _, a := range s.VSphere.NetworkAttachments {
			out = append(out, a.NetworkAttachment)
		}
	case s.KubeVirt != nil:
		for _, a := range s.KubeVirt.NetworkAttachments {
			out = append(out, a.NetworkAttachment)
		}
	}
	return out
}

type HostNetwork struct {
	APIGroup  string `json:"apiGroup,omitempty"`
	Kind      string `json:"kind,omitempty" enum:"ClusterUserDefinedNetwork,NetworkAttachmentDefinition"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
}

type MachineProfile struct {
	Name         string        `json:"name"`
	CPU          int           `json:"cpu"`
	MemoryMiB    int           `json:"memoryMiB"`
	DiskGiB      int           `json:"diskGiB"`
	DataDisks    []ProfileDisk `json:"dataDisks,omitzero"`
	TPM          *ProfileTPM   `json:"tpm,omitempty"`
	PlacementRef string        `json:"placementRef,omitempty" explicit:"*"`
}

type ProfileDisk struct {
	Name    string `json:"name"`
	SizeGiB int    `json:"sizeGiB"`
	Media   string `json:"media,omitempty" enum:"ssd,hdd"`
}

type ProfileTPM struct {
	Persistent *bool `json:"persistent,omitempty"`
}

func (p *MachineProfile) persistentTPM() bool {
	return p != nil && p.TPM != nil && (p.TPM.Persistent == nil || *p.TPM.Persistent)
}

func (s MachineProviderSpec) validate() error {
	if !exactlyOne(s.Baremetal != nil, s.Libvirt != nil, s.VSphere != nil, s.KubeVirt != nil) {
		return errors.New("spec requires exactly one of baremetal, libvirt, vsphere or kubevirt")
	}
	if host := s.KubeVirt; host != nil {
		if !validName(host.Namespace) {
			return errors.New("spec.kubevirt.namespace must be a DNS label")
		}
		if !exactlyOne(host.HostClusterRef != "", host.KubeconfigRef != "") {
			return errors.New("spec.kubevirt requires one of hostClusterRef or kubeconfigRef")
		}
		if host.NamespaceSource == "existing" && (len(host.NamespaceLabels) == 0 || host.Namespace == "default" || strings.HasPrefix(host.Namespace, "openshift") || strings.HasPrefix(host.Namespace, "kube-")) {
			return errors.New("existing KubeVirt namespace must be dedicated and have explicit namespaceLabels")
		}
		if host.KubeconfigRef != "" && (host.NamespaceLabels != nil || host.Requires != nil || host.NamespaceSource != "") {
			return errors.New("spec.kubevirt namespaceLabels and requires need hostClusterRef")
		}
		for label := range host.NamespaceLabels {
			if strings.HasPrefix(label, "bootwright.io/") {
				return errors.New("spec.kubevirt.namespaceLabels uses a reserved prefix")
			}
		}
	}
	names := make(map[string]bool)
	arm := "baremetal"
	switch {
	case s.Libvirt != nil:
		arm = "libvirt"
	case s.KubeVirt != nil:
		arm = "kubevirt"
	case s.VSphere != nil:
		arm = "vsphere"
	}
	for i, seg := range s.attachments() {
		field := fmt.Sprintf("spec.%s.networkAttachments[%d]", arm, i)
		if !validName(seg.Name) || names[seg.Name] {
			return fmt.Errorf("%s requires a valid, unique attachment name", field)
		}
		names[seg.Name] = true
		if seg.UntaggedNetworkRef == "" && len(seg.TaggedNetworkRefs) == 0 {
			return fmt.Errorf("%s carries no networks", field)
		}
		seen := map[string]bool{}
		for _, ref := range seg.TaggedNetworkRefs {
			if seen[ref] {
				return fmt.Errorf("%s repeats a tagged network", field)
			}
			seen[ref] = true
		}
		if (s.KubeVirt != nil || s.VSphere != nil) && seg.UntaggedNetworkRef == "" {
			return fmt.Errorf("%s.untaggedNetworkRef is required", field)
		}
		if seg.UntaggedNetworkRef != "" && slices.Contains(seg.TaggedNetworkRefs, seg.UntaggedNetworkRef) {
			return fmt.Errorf("%s cannot tag the untagged Network", field)
		}
		if s.KubeVirt != nil && len(seg.TaggedNetworkRefs) > 0 {
			return fmt.Errorf("%s.taggedNetworkRefs is invalid on KubeVirt", field)
		}
	}
	switch {
	case s.Libvirt != nil:
		for i, a := range s.Libvirt.NetworkAttachments {
			if !bridgeName.MatchString(a.Bridge) {
				return fmt.Errorf("spec.libvirt.networkAttachments[%d].bridge requires a valid host bridge", i)
			}
		}
		return s.validateProfiles(s.Libvirt.MachineProfiles, 7)
	case s.VSphere != nil:
		return s.validateProfiles(s.VSphere.MachineProfiles, 59)
	case s.KubeVirt != nil:
		return s.validateProfiles(s.KubeVirt.MachineProfiles, 0)
	}
	return nil
}

func (s HostNetwork) validate() error {
	if s.Kind == "NetworkAttachmentDefinition" {
		if s.APIGroup != "" && s.APIGroup != "k8s.cni.cncf.io" || s.Namespace != "" && !validName(s.Namespace) {
			return errors.New("NetworkAttachmentDefinition requires its API group and a valid namespace")
		}
	} else if s.Namespace != "" || s.APIGroup != "" && s.APIGroup != "k8s.ovn.org" {
		return errors.New("ClusterUserDefinedNetwork is cluster-scoped and uses k8s.ovn.org")
	}
	return nil
}

func inventoryPath(s string) bool {
	return path.IsAbs(s) && path.Clean(s) == s && s != "/"
}

func (s VSphereProvider) validate() error {
	if len(s.VCenters) == 0 || len(s.Placements) == 0 {
		return errors.New("vSphere requires a vCenter and placement")
	}
	names, servers := make(map[string]bool), make(map[string]bool)
	for i, vc := range s.VCenters {
		if !validName(vc.Name) || names[vc.Name] || !validHost(vc.Server) || servers[vc.Server] || vc.Port != nil && (*vc.Port < 1 || *vc.Port > 65535) {
			return fmt.Errorf("vcenters[%d] requires a unique name, unique host and valid port", i)
		}
		names[vc.Name], servers[vc.Server] = true, true
	}
	placements := make(map[string]bool)
	for i, p := range s.Placements {
		if placements[p.Name] || !names[p.VCenterRef] {
			return fmt.Errorf("placements[%d] requires a unique name and known vCenterRef", i)
		}
		placements[p.Name] = true
		for _, value := range []string{p.Datacenter, p.ComputeCluster, p.ResourcePool, p.Datastore, p.Folder} {
			if !inventoryPath(value) {
				return fmt.Errorf("placements[%d] requires absolute inventory paths", i)
			}
		}
	}
	for i, p := range s.MachineProfiles {
		if !placements[p.PlacementRef] && !(p.PlacementRef == "" && len(placements) == 1) {
			return fmt.Errorf("machineProfiles[%d].placementRef must resolve to one placement", i)
		}
	}
	return nil
}

func (s MachineProviderSpec) validateProfiles(profiles []MachineProfile, maxDisks int) error {
	names := make(map[string]bool)
	for i, p := range profiles {
		if names[p.Name] || p.CPU < 1 || p.CPU > 1024 || p.MemoryMiB < 1 || p.DiskGiB < 1 || p.DiskGiB > 65536 {
			return fmt.Errorf("machineProfiles[%d] has a duplicate name or invalid capacity", i)
		}
		names[p.Name] = true
		if s.VSphere == nil && p.PlacementRef != "" {
			return fmt.Errorf("machineProfiles[%d].placementRef requires vSphere", i)
		}
		if s.KubeVirt == nil && p.TPM != nil && p.TPM.Persistent != nil {
			return fmt.Errorf("machineProfiles[%d].tpm.persistent requires KubeVirt", i)
		}
		if len(p.DataDisks) > maxDisks {
			return fmt.Errorf("machineProfiles[%d] exceeds the provider's disk limit", i)
		}
		disks := map[string]bool{"root": true}
		for j, d := range p.DataDisks {
			if !validName(d.Name) || disks[d.Name] || d.SizeGiB < 1 || d.SizeGiB > 65536 || (d.Media != "" && s.Libvirt == nil) {
				return fmt.Errorf("machineProfiles[%d].dataDisks[%d] has an invalid name, size or media", i, j)
			}
			disks[d.Name] = true
		}
	}
	return nil
}
