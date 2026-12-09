package libvirt

import (
	"encoding/json"
	"net/netip"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

// Identity names the block, context incarnation and object one request belongs to.
type Identity struct {
	Block       string `json:"block"`
	Context     string `json:"context"`
	Object      string `json:"object"`
	OwnershipID string `json:"ownershipId"`
}

// Network is one libvirt network a provider host owns or requires. A managed
// entry is defined from these fields; an external one is proved present as a
// link and never defined, changed or removed.
type Network struct {
	Address string `json:"address,omitempty"`
	Bridge  string `json:"bridge"`
	Forward string `json:"forward,omitempty"`
	Managed bool   `json:"managed"`
	MTU     int    `json:"mtu,omitempty"`
	Name    string `json:"name"`
	UUID    string `json:"uuid,omitempty"`
}

// HostRequest is the complete frozen intent for one libvirt provider host: the
// closure it runs, the networks its segments declare and the pool its
// emulated controllers stage media in. It carries no secret value.
type Trunk struct {
	Bridge string `json:"bridge"`
	MAC    string `json:"mac"`
	Name   string `json:"name"`
	UUID   string `json:"uuid"`
}

type Leg struct {
	Address string `json:"address,omitempty"`
	CIDR    string `json:"cidr"`
	Device  string `json:"device"`
	Forward string `json:"forward"`
	Name    string `json:"name"`
	Network string `json:"network"`
	Trunk   string `json:"trunk"`
	UUID    string `json:"uuid"`
	VLAN    int    `json:"vlan"`
}

type HostRequest struct {
	FirewallReadyUnit string               `json:"firewallReadyUnit"`
	Identity          Identity             `json:"identity"`
	Legs              []Leg                `json:"legs,omitempty"`
	Networks          []Network            `json:"networks"`
	Packages          []string             `json:"packages"`
	Placement         machineref.Placement `json:"placement"`
	PoolName          string               `json:"poolName"`
	PoolPath          string               `json:"poolPath"`
	PoolUUID          string               `json:"poolUUID"`
	// Provisioned is true when this block installs the closure itself through
	// the host's own package manager, which it does only on a host reached over
	// SSH. On the controller the controller stage installs the closure, so this
	// block proves it present there and installs nothing.
	Provisioned     bool     `json:"provisioned"`
	RefusedPrefixes []string `json:"refusedPrefixes,omitempty"`
	Routing         *Routing `json:"routing,omitempty"`
	RoutingUnit     string   `json:"routingUnit"`
	// Services are the libvirt driver daemons this provider depends on, in
	// canonical order. Each is enabled as well as started, because a network
	// and a pool set to autostart only come back after a restart when the
	// driver that owns them does.
	Services        []string `json:"services"`
	Trunks          []Trunk  `json:"trunks,omitempty"`
	URI             string   `json:"uri"`
	Version         string   `json:"version"`
	VLANRefusalUnit string   `json:"vlanRefusalUnit"`
}

// Disk is one qcow2 image a domain owns, at the exact size the profile froze.
type Disk struct {
	Bus          string `json:"bus,omitempty"`
	Media        string `json:"media,omitempty"`
	Name         string `json:"name"`
	Path         string `json:"path"`
	RotationRate int    `json:"rotationRate,omitempty"`
	Serial       string `json:"serial,omitempty"`
	SizeGiB      int    `json:"sizeGiB"`
	Target       string `json:"target"`
}

// Interface is one segment the domain is wired to, with the address this
// declaration always derives. A managed Network's segment names the libvirt
// network that owns the bridge, so the hypervisor holds the dependency and
// refuses to start a domain whose network is not up; an existing bridge is
// named alone, because nothing on this host defines it.
type Interface struct {
	Bridge     string `json:"bridge"`
	MACAddress string `json:"macAddress"`
	MTU        int    `json:"mtu,omitempty"`
	Name       string `json:"name"`
	Network    string `json:"network"`
}

// Controller is the emulated BMC this Machine is managed through: its own
// container, unit and listener, exposing exactly this domain.
type Controller struct {
	Address        string                      `json:"address"`
	CertificateRef string                      `json:"certificateRef"`
	CredentialsRef string                      `json:"credentialsRef"`
	Endpoint       string                      `json:"endpoint"`
	Image          string                      `json:"image"`
	ImageSource    *managedservice.ImageSource `json:"imageSource,omitempty"`
	Port           int                         `json:"port"`
	Unit           string                      `json:"unit"`
}

// MachineRequest is the complete frozen intent for one virtual machine and its
// management controller. It names the credential declaration its controller
// answers with, never any material. Egress is the provider host Machine's
// normalized proxy choice the controller image is acquired through.
type MachineRequest struct {
	Controller Controller            `json:"controller"`
	Directory  string                `json:"directory"`
	Disks      []Disk                `json:"disks"`
	Domain     string                `json:"domain"`
	Egress     managedservice.Egress `json:"egress"`
	Identity   Identity              `json:"identity"`
	Interfaces []Interface           `json:"interfaces"`
	MemoryMiB  int                   `json:"memoryMiB"`
	Placement  machineref.Placement  `json:"placement"`
	PoolName   string                `json:"poolName"`
	PoolPath   string                `json:"poolPath"`
	TPM        bool                  `json:"tpm"`
	URI        string                `json:"uri"`
	UUID       string                `json:"uuid"`
	VCPU       int                   `json:"vcpu"`
	Version    string                `json:"version"`
}

func (r HostRequest) Canonical() ([]byte, error) {
	return reconciliation.Freeze(r, "provider host")
}

func (r MachineRequest) Canonical() ([]byte, error) {
	if err := validateDefinitionEvidenceBudget(r.Interfaces); err != nil {
		return nil, err
	}
	return reconciliation.Freeze(r, "machine")
}

func DecodeHostRequest(data []byte) (HostRequest, error) {
	return reconciliation.ThawVersion[HostRequest](data, "provider host", HostRequestVersion)
}

func DecodeMachineRequest(data []byte) (MachineRequest, error) {
	r, err := reconciliation.ThawVersion[MachineRequest](data, "machine", MachineRequestVersion)
	if err != nil {
		return r, err
	}
	if err := validateDefinitionEvidenceBudget(r.Interfaces); err != nil {
		return r, err
	}
	return r, validateDiskMedia(r.Disks)
}

func validateDefinitionEvidenceBudget(interfaces []Interface) error {
	definition := make([]DefinitionInterface, len(interfaces))
	for index, nic := range interfaces {
		definition[index] = definitionInterface(nic)
	}
	encoded, err := json.Marshal(definition)
	// Reserve the other half of the evidence budget for the remaining fields.
	if err != nil || len(encoded) > maxEvidenceBytes/2 {
		return libvirtFrozenInvalid.Fail("the declared interface sources do not fit the machine evidence budget", "use a smaller interface definition")
	}
	return nil
}

func validateDiskMedia(disks []Disk) error {
	media := slices.ContainsFunc(disks, func(disk Disk) bool { return disk.Media != "" || disk.Bus != "" || disk.RotationRate != 0 })
	if !media {
		return nil
	}
	if len(disks) == 0 || len(disks) > substrate.MaxDataDisks+1 || disks[0].Name != "root" || disks[0].Target != "vda" {
		return libvirtFrozenInvalid.Fail("the frozen media presentation changes the root or data-disk bound", "")
	}
	if disks[0].Media != "" || disks[0].Bus != "" || disks[0].RotationRate != 0 {
		return libvirtFrozenInvalid.Fail("the frozen media presentation changes the root disk", "")
	}
	declared := make([]api.Value, 0, len(disks)-1)
	for _, disk := range disks[1:] {
		value := api.MapValue(api.FieldValue{Name: "name", Value: api.StringValue(disk.Name)})
		if disk.Media != "" {
			value = value.With("media", api.StringValue(disk.Media))
		}
		declared = append(declared, value)
	}
	presentations, valid := substrate.DataDiskPresentations(declared)
	if !valid {
		return libvirtFrozenInvalid.Fail("the frozen disk media presentation is unsupported", "")
	}
	for index, disk := range disks[1:] {
		presentation := presentations[index]
		if disk.Bus != presentation.Bus || disk.Media != presentation.Media || disk.RotationRate != presentation.RotationRate || disk.Target != presentation.Target {
			return libvirtFrozenInvalid.Fail("the frozen disk changes its fixed media presentation", "")
		}
	}
	return nil
}

// ReservationKeys are the exclusive host resources each request claims before
// its first effect, so a second context refuses rather than taking them.
func (r HostRequest) ReservationKeys() []string {
	keys := []string{infrastructureservices.PathReservationKey(r.PoolPath).String(), infrastructureservices.LibvirtPoolReservationKey(r.PoolName).String()}
	if r.firewallReadyWanted() {
		keys = append(keys, infrastructureservices.UnitReservationKey(strings.TrimSuffix(r.FirewallReadyUnit, ".service")).String(),
			infrastructureservices.UnitReservationKey(strings.TrimSuffix(r.VLANRefusalUnit, ".service")).String())
	}
	if r.Routing != nil {
		keys = append(keys, infrastructureservices.UnitReservationKey(RoutingTable(r.RoutingUnit)).String())
	}
	for _, network := range r.Networks {
		if !network.Managed {
			continue
		}
		keys = append(keys, infrastructureservices.BridgeReservationKey(network.Bridge).String(), infrastructureservices.LibvirtNetworkReservationKey(network.Name).String())
		if prefix, err := netip.ParsePrefix(network.Address); err == nil {
			keys = append(keys, infrastructureservices.PrefixReservationKey(prefix).String())
		}
	}
	for _, trunk := range r.Trunks {
		keys = append(keys, infrastructureservices.BridgeReservationKey(trunk.Bridge).String(), infrastructureservices.ConnectionReservationKey(trunk.Name).String())
	}
	for _, leg := range r.Legs {
		keys = append(keys, infrastructureservices.BridgeReservationKey(leg.Device).String(), infrastructureservices.ConnectionReservationKey(leg.Name).String())
		if prefix, err := netip.ParsePrefix(leg.CIDR); err == nil {
			keys = append(keys, infrastructureservices.PrefixReservationKey(prefix).String())
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func (r HostRequest) BridgeUseKeys() []string {
	var keys []string
	for _, network := range r.Networks {
		if !network.Managed && network.Bridge != "" {
			keys = append(keys, infrastructureservices.BridgeUseReservationKey(network.Bridge).String())
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func (r MachineRequest) BridgeUseKeys() []string {
	var keys []string
	for _, attached := range r.Interfaces {
		if attached.Network == "" && attached.Bridge != "" {
			keys = append(keys, infrastructureservices.BridgeUseReservationKey(attached.Bridge).String())
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func (r MachineRequest) SharedReservationKeys() []string {
	return []string{infrastructureservices.ControllerReservationKey(r.Controller.Endpoint).String()}
}

func (r MachineRequest) ReservationKeys() []string {
	keys := []string{
		infrastructureservices.LibvirtDomainReservationKey(r.Domain).String(),
		infrastructureservices.UnitReservationKey(r.Controller.Unit).String(),
		infrastructureservices.SocketReservationKey(r.Controller.Address, substrate.FormatPort(r.Controller.Port)).String(),
		infrastructureservices.PathReservationKey(r.Directory).String(),
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// SecretReferences names every declaration each request's execution needs
// bound, so the operation freezes them before it registers.
func (r HostRequest) SecretReferences() []string {
	return sortedUnique(r.Placement.SecretReferences())
}

func (r MachineRequest) SecretReferences() []string {
	return sortedUnique(append(append(r.Placement.SecretReferences(), r.Controller.CredentialsRef, r.Controller.CertificateRef), r.Controller.ImageSource.SecretReferences()...))
}

func sortedUnique(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value != "" {
			out = append(out, value)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
