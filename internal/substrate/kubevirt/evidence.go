package kubevirt

import (
	"slices"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	maxEvidenceBytes = 64 << 10
)

// HostEvidence is what one provider proof read: the server and cluster the
// kubeconfig reached, the root class, upload proxy and nodes the Machines use,
// and each check that failed or could not be read.
type HostEvidence struct {
	Absent            bool                           `json:"absent"`
	Failures          []HostFailure                  `json:"failures"`
	KubeSystemUID     adapterprotocol.UID            `json:"kubeSystemUID"`
	MACPool           MACPoolState                   `json:"macPool"`
	Networks          []NetworkEvidence              `json:"networks"`
	Postcondition     bool                           `json:"postcondition"`
	ReadWriteMany     bool                           `json:"readWriteMany"`
	Request           adapterprotocol.Digest         `json:"request"`
	RootAccessModes   []AccessMode                   `json:"rootAccessModes"`
	RootVolumeMode    VolumeMode                     `json:"rootVolumeMode"`
	SchedulableNodes  int                            `json:"schedulableNodes"`
	Server            adapterprotocol.Origin         `json:"server"`
	StorageClass      adapterprotocol.KubernetesName `json:"storageClass"`
	TemplateSnapshots []SnapshotEvidence             `json:"templateSnapshots,omitempty"`
	UploadProxy       adapterprotocol.Text           `json:"uploadProxy"`
	Version           adapterprotocol.Text           `json:"version"`
}

// SnapshotEvidence records the backing identifiers a snapshot read checked.
type SnapshotEvidence struct {
	ClusterUID               adapterprotocol.UID            `json:"clusterUID"`
	Driver                   adapterprotocol.KubernetesName `json:"driver"`
	Namespace                adapterprotocol.KubernetesName `json:"namespace"`
	RestoreBytes             uint64                         `json:"restoreBytes"`
	SnapshotContentUID       adapterprotocol.UID            `json:"snapshotContentUID"`
	SnapshotName             adapterprotocol.KubernetesName `json:"snapshotName"`
	SnapshotUID              adapterprotocol.UID            `json:"snapshotUID"`
	VolumeSnapshot           adapterprotocol.KubernetesName `json:"volumeSnapshot"`
	VolumeSnapshotContent    adapterprotocol.KubernetesName `json:"volumeSnapshotContent"`
	VolumeSnapshotContentUID adapterprotocol.UID            `json:"volumeSnapshotContentUID"`
	VolumeSnapshotUID        adapterprotocol.UID            `json:"volumeSnapshotUID"`
}

func (s SnapshotEvidence) proves(ref SnapshotRef, cluster string) bool {
	return string(s.ClusterUID) == cluster && string(s.Namespace) == ref.Namespace && string(s.SnapshotName) == ref.Name &&
		string(s.SnapshotUID) == ref.UID && s.SnapshotContentUID != "" && s.VolumeSnapshot != "" &&
		s.VolumeSnapshotUID != "" && s.VolumeSnapshotContent != "" && s.VolumeSnapshotContentUID != "" &&
		s.Driver != "" && s.RestoreBytes > 0
}

type NetworkEvidence struct {
	Attachment    adapterprotocol.KubernetesName `json:"attachment"`
	CNIType       CNIType                        `json:"cniType"`
	MACSpoofCheck *bool                          `json:"macSpoofCheck,omitempty"`
	MTU           int                            `json:"mtu,omitempty"`
	Present       bool                           `json:"present"`
	Topology      Topology                       `json:"topology,omitempty"`
}

// Receipt is one object this block owns: the UID its create reply returned or
// a read recovered, and how ownership was established (created, uid-matched,
// mark-recovered, or owner-referenced for what the VirtualMachine created).
type Receipt struct {
	Basis ReceiptBasis                   `json:"basis"`
	Kind  ObjectKind                     `json:"kind"`
	Name  adapterprotocol.KubernetesName `json:"name"`
	UID   adapterprotocol.UID            `json:"uid"`
}

// VolumeEvidence is one DataVolume or claim the VirtualMachine owns, by kind
// and name, and whether a read that answered still found it.
type VolumeEvidence struct {
	Kind    ObjectKind                     `json:"kind"`
	Name    adapterprotocol.KubernetesName `json:"name"`
	Present bool                           `json:"present"`
}

// MachineEvidence is one observation of a VirtualMachine. Answered says every
// read was answered: without it nothing here proves absence. Owned is a
// present VirtualMachine this block's receipt or mark proves its own; Foreign
// a same-named one that is not.
type MachineEvidence struct {
	Absent           bool                           `json:"absent"`
	Answered         bool                           `json:"answered"`
	Foreign          bool                           `json:"foreign"`
	Instance         InstancePhase                  `json:"instance"`
	KubeSystemUID    adapterprotocol.UID            `json:"kubeSystemUID"`
	Owned            bool                           `json:"owned"`
	Postcondition    bool                           `json:"postcondition"`
	Receipts         []Receipt                      `json:"receipts"`
	Request          adapterprotocol.Digest         `json:"request"`
	Server           adapterprotocol.Origin         `json:"server"`
	TemplateSnapshot *SnapshotEvidence              `json:"templateSnapshot,omitempty"`
	VirtualMachine   adapterprotocol.KubernetesName `json:"virtualMachine"`
	Volumes          []VolumeEvidence               `json:"volumes"`
}

// ValidateHostPresence accepts a proof only when every check held: the host
// answered as OpenShift Virtualization with a cluster identity, the root class
// can be migrated, a node can run a VirtualMachine, the upload proxy is
// published and every network is present and of the kind its reference names.
func ValidateHostPresence(data []byte, request HostRequest, digest string) error {
	evidence, err := decodeHostEvidence(data, digest)
	if err != nil {
		return err
	}
	switch {
	case evidence.Absent:
		return kubevirtHostUnproved.Fail("the KubeVirt provider evidence reports its proof released, not proved", "")
	case len(evidence.Failures) > 0:
		return kubevirtHostUnproved.Fail("the KubeVirt provider "+request.Identity.Object+" was not proved: "+evidence.Failures[0].Sentence(),
			"correct the host or spec.kubevirt on InfraProvider/"+request.Identity.Object+", then run the apply again")
	case !evidence.Postcondition:
		return kubevirtHostUnproved.Fail("the KubeVirt provider proof did not prove its postcondition", "")
	case !origin(string(evidence.Server)) || evidence.KubeSystemUID == "":
		return kubevirtHostUnproved.Fail("the KubeVirt provider proof names no server or cluster identity", "")
	case evidence.StorageClass == "" || !evidence.ReadWriteMany || !slices.Contains(evidence.RootAccessModes, AccessRWX):
		return kubevirtHostUnproved.Fail("the KubeVirt provider proof names no migratable root class", "")
	case evidence.SchedulableNodes < 1:
		return kubevirtHostUnproved.Fail("the KubeVirt provider proof names no node schedulable for virtual machines", "")
	case evidence.UploadProxy.Empty():
		return kubevirtHostUnproved.Fail("the KubeVirt provider proof names no upload proxy", "")
	case len(evidence.Networks) != len(request.Networks):
		return kubevirtHostUnproved.Fail("the KubeVirt provider proof does not cover every network", "")
	case len(evidence.TemplateSnapshots) != len(request.TemplateSnapshots):
		return kubevirtHostUnproved.Fail("the KubeVirt provider proof does not cover every template snapshot", "")
	}
	for index, ref := range request.TemplateSnapshots {
		if !evidence.TemplateSnapshots[index].proves(ref, string(evidence.KubeSystemUID)) {
			return kubevirtHostUnproved.Fail("the KubeVirt provider proof does not prove template snapshot "+ref.Namespace+"/"+ref.Name, "")
		}
	}
	for index, network := range request.Networks {
		if held := evidence.Networks[index]; string(held.Attachment) != network.Attachment || !held.Present || !attachmentKind(network, held) {
			return kubevirtHostUnproved.Fail("the KubeVirt provider proof does not prove attachment "+network.Attachment, "")
		}
	}
	return nil
}

func attachmentKind(network Network, held NetworkEvidence) bool {
	if network.Derived != "" {
		return held.CNIType == CNIOVNLocalnet && held.Topology == TopologyLocal
	}
	return held.CNIType == CNIBridge || held.CNIType == CNICNVBridge
}

// ValidateHostAbsence accepts only the released proof: a removal that read
// nothing and took nothing back.
func ValidateHostAbsence(data []byte, digest string) error {
	evidence, err := decodeHostEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Absent || !evidence.Postcondition {
		return kubevirtHostUnproved.Fail("the KubeVirt provider adapter did not publish its proof released", "")
	}
	return nil
}

// ValidateMachinePresence accepts evidence only when it proves the frozen
// VirtualMachine present, owned by a receipt carrying its UID, its root
// DataVolume present, and the cluster identity the proof recorded.
func ValidateMachinePresence(data []byte, request MachineRequest, digest string) error {
	evidence, err := freshMachineEvidence(data, digest)
	if err != nil {
		return err
	}
	switch {
	case !evidence.Answered:
		return kubevirtHostSilent.Fail("the host cluster did not answer for the VirtualMachine", "")
	case !evidence.Postcondition || evidence.Absent:
		return kubevirtMachineUnproved.Fail("the KubeVirt machine adapter did not prove its postcondition", "")
	case string(evidence.VirtualMachine) != request.Name:
		return kubevirtEvidenceMismatch.Fail("the KubeVirt machine evidence names another VirtualMachine", "")
	case !evidence.Owned || evidence.Foreign:
		return kubevirtMachineForeign.Fail("the VirtualMachine "+request.Namespace+"/"+request.Name+" is not this context's", "")
	case !origin(string(evidence.Server)) || evidence.KubeSystemUID == "":
		return kubevirtMachineUnproved.Fail("the KubeVirt machine evidence names no server or cluster identity", "")
	case receipt(evidence, KindVM, request.Name) == nil:
		return kubevirtMachineUnproved.Fail("the KubeVirt machine evidence records no receipt for its VirtualMachine", "")
	case !volumePresent(evidence, KindDataVolume, request.RootVolume):
		return kubevirtMachineUnproved.Fail("the VirtualMachine's root DataVolume is missing", "")
	case request.TemplateSnapshot != nil && (evidence.TemplateSnapshot == nil || !evidence.TemplateSnapshot.proves(*request.TemplateSnapshot, string(evidence.KubeSystemUID))):
		return kubevirtMachineUnproved.Fail("the VirtualMachine's root does not prove the frozen template snapshot", "")
	case request.TemplateSnapshot != nil && (receipt(evidence, KindClaim, request.RootVolume) == nil ||
		!volumePresent(evidence, KindClaim, request.RootVolume)):
		return kubevirtMachineUnproved.Fail("the template clone has no recorded root claim", "")
	}
	return nil
}

// ValidateMachineAbsence accepts evidence only when a host that answered every
// read reports the VirtualMachine, its instance and every DataVolume and claim
// it owned gone.
func ValidateMachineAbsence(data []byte, digest string) error {
	evidence, err := freshMachineEvidence(data, digest)
	if err != nil {
		return err
	}
	switch {
	case !evidence.Answered:
		return kubevirtHostSilent.Fail("the host cluster did not answer, so the VirtualMachine's removal is not proved", "")
	case !evidence.Absent || !evidence.Postcondition:
		return kubevirtRemovalUnproved.Fail("the KubeVirt machine adapter did not prove removal", "")
	case evidence.VirtualMachine != "" || evidence.Instance != "" || evidence.Foreign:
		return kubevirtRemovalUnproved.Fail("the KubeVirt removal evidence still reports the VirtualMachine", "")
	}
	read := 0
	for _, volume := range evidence.Volumes {
		if volume.Present {
			return kubevirtRemovalUnproved.Fail("the KubeVirt removal evidence still reports "+string(volume.Kind)+" "+string(volume.Name), "")
		}
		if volume.Kind == KindDataVolume {
			read++
		}
	}
	if read < 2 {
		return kubevirtRemovalUnproved.Fail("the KubeVirt removal evidence did not read both DataVolumes", "")
	}
	return nil
}

// ValidateMachineUnremoved accepts observed evidence only when a removal took
// nothing back: the owned VirtualMachine and its root DataVolume are present.
func ValidateMachineUnremoved(data []byte, request MachineRequest, digest string) error {
	evidence, err := decodeMachineRemains(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Answered || string(evidence.VirtualMachine) != request.Name || !evidence.Owned ||
		!volumePresent(evidence, KindDataVolume, request.RootVolume) {
		return kubevirtRemovalUnproved.Fail("the VirtualMachine no longer holds everything its removal takes back", "")
	}
	return nil
}

// ValidateMachineRemovalUnfinished accepts observed evidence only when a
// removal took back part of what it owns: the owned VirtualMachine without its
// root, or no VirtualMachine but a DataVolume or claim it owned. A foreign
// same-named VirtualMachine leaves the effect unknown.
func ValidateMachineRemovalUnfinished(data []byte, request MachineRequest, digest string) error {
	evidence, err := decodeMachineRemains(data, digest)
	if err != nil {
		return err
	}
	if err := holds(evidence); err != nil {
		return err
	}
	if ValidateMachineUnremoved(data, request, digest) == nil {
		return kubevirtRemovalUnproved.Fail("the VirtualMachine still holds everything its removal takes back", "")
	}
	return nil
}

// ValidateMachinePartial accepts evidence only when it proves this block's own
// VirtualMachine part way realized: owned, without everything the presence
// form needs.
func ValidateMachinePartial(data []byte, digest string) error {
	evidence, err := freshMachineEvidence(data, digest)
	if err != nil {
		return err
	}
	if evidence.Postcondition || evidence.Absent {
		return kubevirtMachineUnproved.Fail("the KubeVirt machine evidence proves a settled state, not a partial one", "")
	}
	return holds(evidence)
}

func holds(evidence MachineEvidence) error {
	if !evidence.Answered {
		return kubevirtHostSilent.Fail("the host cluster did not answer for the VirtualMachine", "")
	}
	if evidence.Foreign {
		return kubevirtMachineForeign.Fail("a VirtualMachine of the same name exists that is not this context's", "")
	}
	if !evidence.Owned && !slices.ContainsFunc(evidence.Volumes, func(volume VolumeEvidence) bool { return volume.Present }) {
		return kubevirtMachineUnproved.Fail("the KubeVirt machine evidence reports nothing this context owns", "")
	}
	return nil
}

func decodeMachineRemains(data []byte, digest string) (MachineEvidence, error) {
	evidence, err := decodeMachineEvidence(data, digest)
	if err != nil {
		return MachineEvidence{}, err
	}
	if evidence.Absent {
		return MachineEvidence{}, kubevirtMachineUnproved.Fail("the KubeVirt machine evidence reports a removal, not what remains", "")
	}
	return evidence, nil
}

func receipt(evidence MachineEvidence, kind ObjectKind, name string) *Receipt {
	for index, held := range evidence.Receipts {
		if held.Kind == kind && string(held.Name) == name && held.UID != "" {
			return &evidence.Receipts[index]
		}
	}
	return nil
}

func volumePresent(evidence MachineEvidence, kind ObjectKind, name string) bool {
	return slices.ContainsFunc(evidence.Volumes, func(volume VolumeEvidence) bool {
		return volume.Kind == kind && string(volume.Name) == name && volume.Present
	})
}

// origin reports whether a recorded API server is one https origin: a scheme,
// a host and an optional port, with no path, query or user information.
func origin(value string) bool { return adapterprotocol.ValidOrigin(value) }

func decodeHostEvidence(data []byte, digest string) (HostEvidence, error) {
	evidence, err := reconciliation.DecodeEvidence[HostEvidence](data, maxEvidenceBytes, "KubeVirt provider")
	if err != nil {
		return HostEvidence{}, err
	}
	if slices.ContainsFunc(evidence.Failures, func(failure HostFailure) bool { return failure.Cause == "" }) {
		return HostEvidence{}, reconciliation.MalformedEvidence("KubeVirt provider")
	}
	if string(evidence.Request) != digest {
		return HostEvidence{}, kubevirtEvidenceMismatch.Fail("the KubeVirt provider evidence names another request", "")
	}
	return evidence, nil
}

func freshMachineEvidence(data []byte, digest string) (MachineEvidence, error) {
	if claimed, err := reconciliation.DecodeEvidence[MachineEvidence](data, maxEvidenceBytes, "machine"); err == nil && claimed.Postcondition && !claimed.Answered {
		return MachineEvidence{}, kubevirtHostSilent.Fail("the KubeVirt machine evidence claims its postcondition from reads the host cluster did not answer", "")
	}
	return decodeMachineEvidence(data, digest)
}

func decodeMachineEvidence(data []byte, digest string) (MachineEvidence, error) {
	evidence, err := reconciliation.DecodeEvidence[MachineEvidence](data, maxEvidenceBytes, "KubeVirt machine")
	if err != nil {
		return MachineEvidence{}, err
	}
	if string(evidence.Request) != digest {
		return MachineEvidence{}, kubevirtEvidenceMismatch.Fail("the KubeVirt machine evidence names another request", "")
	}
	if !evidence.Answered {
		evidence.Postcondition = false
	}
	return evidence, nil
}
