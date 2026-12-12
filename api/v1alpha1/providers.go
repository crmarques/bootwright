package v1alpha1

import (
	"errors"
	"fmt"
	"strings"
)

// InfraProviderSpec selects the provisioning mechanism for a group of machines.
// Its segments attach machine NICs to one or more networks.
type InfraProviderSpec struct {
	Baremetal *BaremetalProvider `json:"baremetal,omitempty"`
	Libvirt   *LibvirtProvider   `json:"libvirt,omitempty"`
	VSphere   *VSphereProvider   `json:"vsphere,omitempty"`
	KubeVirt  *KubeVirtProvider  `json:"kubevirt,omitempty"`
	Segments  []ProviderSegment  `json:"segments,omitzero"`
}

type BaremetalProvider struct {
	Defaults *BaremetalDefaults `json:"defaults,omitempty"`
}

type BaremetalDefaults struct {
	BMC *BMCDefaults `json:"bmc,omitempty"`
}

type BMCDefaults struct {
	CredentialsRef string    `json:"credentialsRef,omitempty"`
	TLS            *BMCTrust `json:"tls,omitempty"`
}

// BMCTrust allows a shared CA. Each verification exception belongs on the Machine.
type BMCTrust struct {
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type LibvirtProvider struct {
	MachineRef      string           `json:"machineRef"`
	CapacityReserve *CapacityReserve `json:"capacityReserve,omitempty"`
	MachineProfiles []MachineProfile `json:"machineProfiles,omitzero"`
}

type CapacityReserve struct {
	MemoryMiB *int `json:"memoryMiB,omitempty"`
	DiskGiB   *int `json:"diskGiB,omitempty"`
}

type VSphereProvider struct {
	VCenters        []VCenter          `json:"vcenters"`
	Placements      []VSpherePlacement `json:"placements"`
	MachineProfiles []MachineProfile   `json:"machineProfiles,omitzero"`
}

type VCenter struct {
	Server         string `json:"server"`
	Port           *int   `json:"port,omitempty"`
	CredentialsRef string `json:"credentialsRef"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type VSpherePlacement struct {
	Name           string      `json:"name"`
	Server         string      `json:"server"`
	Datacenter     string      `json:"datacenter"`
	ComputeCluster string      `json:"computeCluster"`
	ResourcePool   string      `json:"resourcePool"`
	Datastore      string      `json:"datastore"`
	Folder         string      `json:"folder"`
	Template       string      `json:"template,omitempty"`
	ISOStaging     *ISOStaging `json:"isoStaging,omitempty"`
}

type ISOStaging struct {
	Datastore string `json:"datastore,omitempty"`
	Folder    string `json:"folder,omitempty"`
}

type KubeVirtProvider struct {
	HostClusterRef   string            `json:"hostClusterRef,omitempty"`
	KubeconfigRef    string            `json:"kubeconfigRef,omitempty"`
	Namespace        string            `json:"namespace"`
	NamespaceLabels  map[string]string `json:"namespaceLabels,omitzero"`
	Requires         []string          `json:"requires,omitzero"`
	StorageClassName string            `json:"storageClassName,omitempty"`
	MachineProfiles  []MachineProfile  `json:"machineProfiles,omitzero"`
}

type ProviderSegment struct {
	Name               string           `json:"name"`
	UntaggedNetworkRef string           `json:"untaggedNetworkRef,omitempty"`
	TaggedNetworkRefs  []string         `json:"taggedNetworkRefs,omitzero"`
	Baremetal          *struct{}        `json:"baremetal,omitempty"`
	Libvirt            *LibvirtSegment  `json:"libvirt,omitempty"`
	VSphere            *VSphereSegment  `json:"vsphere,omitempty"`
	KubeVirt           *KubeVirtSegment `json:"kubevirt,omitempty"`
}

type LibvirtSegment struct {
	Bridge string `json:"bridge"`
}

type VSphereSegment struct {
	Portgroup string `json:"portgroup"`
}

type KubeVirtSegment struct {
	HostNetwork HostNetwork `json:"hostNetwork"`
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
	PlacementRef string        `json:"placementRef,omitempty"`
}

type ProfileDisk struct {
	Name    string `json:"name"`
	SizeGiB int    `json:"sizeGiB"`
	Media   string `json:"media,omitempty" enum:"ssd,hdd"`
}

type ProfileTPM struct {
	Persistent *bool `json:"persistent,omitempty"`
}

func (s InfraProviderSpec) validate() error {
	if !exactlyOne(s.Baremetal != nil, s.Libvirt != nil, s.VSphere != nil, s.KubeVirt != nil) {
		return errors.New("spec requires exactly one of baremetal, libvirt, vsphere or kubevirt")
	}
	if host := s.KubeVirt; host != nil {
		if !exactlyOne(host.HostClusterRef != "", host.KubeconfigRef != "") {
			return errors.New("spec.kubevirt requires one of hostClusterRef or kubeconfigRef")
		}
		if host.KubeconfigRef != "" && (host.NamespaceLabels != nil || host.Requires != nil) {
			return errors.New("spec.kubevirt namespaceLabels and requires need hostClusterRef")
		}
		for label := range host.NamespaceLabels {
			if strings.HasPrefix(label, "bootwright.io/") {
				return errors.New("spec.kubevirt.namespaceLabels uses a reserved prefix")
			}
		}
	}
	names := make(map[string]bool)
	for i, seg := range s.Segments {
		if names[seg.Name] {
			return fmt.Errorf("spec.segments[%d] repeats a segment name", i)
		}
		names[seg.Name] = true
		if (seg.Baremetal == nil) != (s.Baremetal == nil) || (seg.Libvirt == nil) != (s.Libvirt == nil) ||
			(seg.VSphere == nil) != (s.VSphere == nil) || (seg.KubeVirt == nil) != (s.KubeVirt == nil) {
			return fmt.Errorf("spec.segments[%d] must select only the provider's network type", i)
		}
		if (seg.KubeVirt != nil || seg.VSphere != nil) && seg.UntaggedNetworkRef == "" {
			return fmt.Errorf("spec.segments[%d].untaggedNetworkRef is required", i)
		}
		if seg.KubeVirt != nil && len(seg.TaggedNetworkRefs) > 0 {
			return fmt.Errorf("spec.segments[%d].taggedNetworkRefs is invalid on KubeVirt", i)
		}
	}
	switch {
	case s.Libvirt != nil:
		return s.validateProfiles(s.Libvirt.MachineProfiles, 7)
	case s.VSphere != nil:
		return s.validateProfiles(s.VSphere.MachineProfiles, 59)
	case s.KubeVirt != nil:
		return s.validateProfiles(s.KubeVirt.MachineProfiles, 0)
	}
	return nil
}

func (s InfraProviderSpec) validateProfiles(profiles []MachineProfile, maxDisks int) error {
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
