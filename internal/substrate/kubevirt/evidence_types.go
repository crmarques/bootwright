package kubevirt

import (
	"errors"
	"regexp"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
)

type (
	MACPoolState  string
	AccessMode    string
	VolumeMode    string
	CNIType       string
	Topology      string
	ReceiptBasis  string
	ObjectKind    string
	RootMark      string
	InstancePhase string
)

const (
	PhaseSucceeded InstancePhase = "Succeeded"
	PhaseFailed    InstancePhase = "Failed"
	CNIBridge      CNIType       = "bridge"
	CNICNVBridge   CNIType       = "cnv-bridge"
	CNIOVNLocalnet CNIType       = "ovn-k8s-cni-overlay"
	CNIOther       CNIType       = "other"
	TopologyLocal  Topology      = "localnet"
	TopologyOther  Topology      = "other"
	AccessRWX      AccessMode    = "ReadWriteMany"
	KindVM         ObjectKind    = "VirtualMachine"
	KindDataVolume ObjectKind    = "DataVolume"
	KindClaim      ObjectKind    = "PersistentVolumeClaim"
)

var errRootMark = errors.New("root reset mark is outside its grammar")

var rootMarkGrammar = regexp.MustCompile(`^op-[0-9a-f]{32}/[a-z0-9]([a-z0-9-]{0,251}[a-z0-9])?$`)

func (MACPoolState) Values() []string { return []string{"unknown", "inside", "outside"} }
func (AccessMode) Values() []string {
	return []string{"ReadWriteOnce", "ReadWriteMany", "ReadOnlyMany", "ReadWriteOncePod"}
}
func (VolumeMode) Values() []string { return []string{"Filesystem", "Block"} }
func (CNIType) Values() []string {
	return []string{string(CNIBridge), string(CNICNVBridge), string(CNIOVNLocalnet), string(CNIOther)}
}
func (Topology) Values() []string {
	return []string{string(TopologyLocal), "layer2", "layer3", string(TopologyOther)}
}
func (ReceiptBasis) Values() []string {
	return []string{"created", "uid-matched", "mark-recovered", "owner-referenced", "observed"}
}
func (InstancePhase) Values() []string {
	return []string{"Pending", "Scheduling", "Scheduled", "Running", string(PhaseSucceeded), string(PhaseFailed), "Unknown"}
}
func (i *InstancePhase) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(i, text, i.Values())
}
func (ObjectKind) Values() []string {
	return []string{string(KindVM), string(KindDataVolume), string(KindClaim)}
}

func (m *MACPoolState) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(m, text, m.Values())
}
func (a *AccessMode) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(a, text, a.Values())
}
func (v *VolumeMode) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(v, text, v.Values())
}
func (c *CNIType) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(c, text, c.Values())
}
func (t *Topology) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(t, text, t.Values())
}
func (r *ReceiptBasis) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(r, text, r.Values())
}
func (k *ObjectKind) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(k, text, k.Values())
}

func (m *RootMark) UnmarshalText(text []byte) error {
	if len(text) != 0 && !rootMarkGrammar.Match(text) {
		return errRootMark
	}
	*m = RootMark(text)
	return nil
}
