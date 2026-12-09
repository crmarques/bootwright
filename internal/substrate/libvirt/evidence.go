package libvirt

import (
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const maxEvidenceBytes = 64 << 10

// HostEvidence reports only frozen provider resources. Go validates it strictly
// so an adapter cannot widen a postcondition or report another resource.
type HostEvidence struct {
	Absent              bool                  `json:"absent"`
	CarrierPolicy       CarrierPolicyEvidence `json:"carrierPolicy"`
	Connections         []ConnectionEvidence  `json:"connections"`
	ConnectionsAnswered bool                  `json:"connectionsAnswered"`
	// Directory is whether anything exists at the pool directory's path, read
	// whether or not the URI answered. Evidence without it proves the
	// directory neither present nor absent.
	Directory      *bool                 `json:"directory"`
	FirewallReady  FirewallReadyEvidence `json:"firewallReady"`
	Hypervisor     bool                  `json:"hypervisor"`
	NetworkManager bool                  `json:"networkManager"`
	Networks       []NetworkEvidence     `json:"networks"`
	Pool           string                `json:"pool"`
	// PoolAnswered is whether the storage driver answered for the pool: it
	// returned the pool, or completed a listing that does not name it. The
	// URI answering proves only that the hypervisor did, and a storage driver
	// that is silent reports no pool either, so an empty Pool means absent
	// only while PoolAnswered is true. Evidence without it decodes as silent.
	PoolAnswered bool `json:"poolAnswered"`
	// PoolAutostart is whether the pool starts with the host. Evidence
	// without it decodes as a pool not set to autostart.
	PoolAutostart bool `json:"poolAutostart"`
	// PoolOwned is whether the pool's definition targets the frozen
	// directory. A pool carries no ownership metadata, so a same-named pool
	// targeting another directory is foreign. Evidence without it decodes as
	// a pool that is not this provider's.
	PoolOwned           bool                `json:"poolOwned"`
	Postcondition       bool                `json:"postcondition"`
	PriorForwarding     string              `json:"priorForwarding,omitempty"`
	Request             string              `json:"request"`
	Routing             RoutingEvidence     `json:"routing"`
	Services            []ServiceEvidence   `json:"services"`
	UnfrozenConnections []string            `json:"unfrozenConnections"`
	URI                 bool                `json:"uri"`
	VLANRefusal         VLANRefusalEvidence `json:"vlanRefusal"`
}

type VLANRefusalEvidence struct {
	Answered bool     `json:"answered"`
	Enabled  bool     `json:"enabled"`
	Name     string   `json:"name"`
	Owned    bool     `json:"owned"`
	Present  bool     `json:"present"`
	Routes   []string `json:"routes"`
	State    string   `json:"state"`
}

// FirewallReadyEvidence covers the provider's owned startup barrier, including
// a residual enablement link. An unread path is never positive absence.
type FirewallReadyEvidence struct {
	Answered bool   `json:"answered"`
	Enabled  bool   `json:"enabled"`
	Name     string `json:"name"`
	Owned    bool   `json:"owned"`
	Present  bool   `json:"present"`
	Ready    bool   `json:"ready"`
	State    string `json:"state"`
}

// ServiceEvidence is one driver daemon's observed state. Enablement is proved
// through the state the host reports, never through the request that asked for
// it.
type ServiceEvidence struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
	State   string `json:"state"`
}

type NetworkEvidence struct {
	// Answered is whether the network driver answered for a managed network:
	// it returned the definition, or completed a listing that does not name
	// it. A network driver that is silent reports no state and no ownership
	// either, so a managed network without state is absent only while
	// Answered is true. An external network is never read, so it is never
	// answered for. Evidence without the field decodes as silent.
	Answered bool `json:"answered"`
	// Autostart is whether a managed network starts with the host. Evidence
	// without it decodes as a network not set to autostart.
	Autostart bool `json:"autostart"`
	Bridge    bool `json:"bridge"`
	// Definition is whether a managed network runs, and keeps for its next
	// start, everything its frozen entry sets. Defining an active network
	// changes only the definition it next starts from, so a redefinition is
	// proved only once both carry it. Evidence without the field decodes as a
	// definition not proved.
	Definition bool   `json:"definition"`
	Managed    bool   `json:"managed"`
	MTU        int    `json:"mtu,omitempty"`
	Name       string `json:"name"`
	Owned      bool   `json:"owned"`
	State      string `json:"state"`
}

// MachineEvidence is the only result shape the machine adapter may return. It
// proves the domain, its disks, the controller unit and the controller's own
// answer; a power state it did not read is empty, never assumed.
type MachineEvidence struct {
	Absent bool `json:"absent"`
	// Answered is whether the hypervisor answered for the domain: it returned
	// the definition, or said it defines no such domain, and systemd and
	// podman answered for its controller. A silent hypervisor
	// reports an empty Domain and State too, and neither then proves anything,
	// so an empty Domain means absent only while Answered is true. Evidence
	// without the field decodes as silent.
	Answered            bool               `json:"answered"`
	Attached            []DiskEvidence     `json:"attached,omitempty"`
	Controller          string             `json:"controller"`
	ControllerClaimHeld bool               `json:"controllerClaimHeld,omitempty"`
	DiskDirectoryHeld   bool               `json:"diskDirectoryHeld,omitempty"`
	CustodyDrift        bool               `json:"custodyDrift,omitempty"`
	Definition          *MachineDefinition `json:"definition,omitempty"`
	Disks               []DiskEvidence     `json:"disks"`
	Domain              string             `json:"domain"`
	// HostIdle is a power admission's proof that no hypervisor daemon or guest
	// process runs on the provider host, so no domain there can be running.
	HostIdle bool `json:"hostIdle,omitempty"`
	// Listener is whether anything listens on the controller's socket. Alone
	// it is not proved to be this Machine's, so only absence reads it: a
	// removal releases the socket only once nothing listens on it. Evidence
	// without it proves the socket neither held nor free.
	Listener      *bool  `json:"listener"`
	Owned         bool   `json:"owned"`
	Postcondition bool   `json:"postcondition"`
	Power         string `json:"power"`
	Request       string `json:"request"`
	// State is what the hypervisor says the domain is doing, in libvirt's own
	// words. Only `shut off` means removing it interrupts nothing.
	State  string `json:"state"`
	System string `json:"system"`
	Unit   string `json:"unit"`
}

// MachineDefinition describes the persistent domain fields compared to a frozen MachineRequest.
type MachineDefinition struct {
	BootOrder          []BootDevice          `json:"bootOrder"`
	CurrentMemoryBytes uint64                `json:"currentMemoryBytes"`
	CurrentVCPU        uint32                `json:"currentVCPU"`
	DeviceBootOrder    []DeviceBoot          `json:"deviceBootOrder"`
	Interfaces         []DefinitionInterface `json:"interfaces"`
	MemoryBytes        uint64                `json:"memoryBytes"`
	TPM                *DefinitionName       `json:"tpm"`
	VCPU               uint32                `json:"vcpu"`
}

type DefinitionName string
type DefinitionMAC string
type BootDevice string

type DefinitionInterface struct {
	Bridge  DefinitionName `json:"bridge"`
	MAC     DefinitionMAC  `json:"mac"`
	Network DefinitionName `json:"network"`
	Type    DefinitionName `json:"type"`
}

type DeviceBoot struct {
	Order  uint32         `json:"order"`
	Target DefinitionName `json:"target"`
	Type   DefinitionName `json:"type"`
}

const maxDefinitionEntries = 32

var definitionName = regexp.MustCompile(`\A[A-Za-z0-9_.-]{1,255}\z`)
var definitionMAC = regexp.MustCompile(`\A[0-9a-f]{2}(?::[0-9a-f]{2}){5}\z`)

func validDefinition(definition MachineDefinition) bool {
	if definition.CurrentVCPU == 0 || definition.CurrentVCPU > definition.VCPU ||
		definition.CurrentMemoryBytes == 0 || definition.CurrentMemoryBytes > definition.MemoryBytes || definition.TPM == nil ||
		definition.BootOrder == nil || definition.DeviceBootOrder == nil || definition.Interfaces == nil ||
		len(definition.BootOrder) > 4 || len(definition.DeviceBootOrder) > maxDefinitionEntries {
		return false
	}
	if *definition.TPM != "" && !definitionName.MatchString(string(*definition.TPM)) {
		return false
	}
	for _, boot := range definition.BootOrder {
		switch boot {
		case "fd", "hd", "cdrom", "network":
		default:
			return false
		}
	}
	var previousOrder uint32
	for _, device := range definition.DeviceBootOrder {
		if device.Order <= previousOrder || !definitionName.MatchString(string(device.Type)) ||
			(!definitionName.MatchString(string(device.Target)) && !definitionMAC.MatchString(string(device.Target))) {
			return false
		}
		previousOrder = device.Order
	}
	seen := make(map[DefinitionMAC]bool, len(definition.Interfaces))
	for _, nic := range definition.Interfaces {
		if seen[nic.MAC] || !definitionMAC.MatchString(string(nic.MAC)) || !definitionName.MatchString(string(nic.Type)) ||
			(nic.Bridge != "" && !definitionName.MatchString(string(nic.Bridge))) ||
			(nic.Network != "" && !definitionName.MatchString(string(nic.Network))) {
			return false
		}
		seen[nic.MAC] = true
	}
	return true
}

func matchesMachineDefinition(observed *MachineDefinition, frozen MachineRequest) bool {
	if observed == nil || uint64(observed.VCPU) != uint64(frozen.VCPU) || observed.CurrentVCPU != observed.VCPU ||
		observed.MemoryBytes != uint64(frozen.MemoryMiB)<<20 || observed.CurrentMemoryBytes != observed.MemoryBytes ||
		!slices.Equal(observed.BootOrder, []BootDevice{"hd", "cdrom"}) || len(observed.DeviceBootOrder) != 0 ||
		len(observed.Interfaces) != len(frozen.Interfaces) {
		return false
	}
	tpm := DefinitionName("")
	if frozen.TPM {
		tpm = "tpm-crb"
	}
	if observed.TPM == nil || *observed.TPM != tpm {
		return false
	}
	for index, nic := range frozen.Interfaces {
		if observed.Interfaces[index] != definitionInterface(nic) {
			return false
		}
	}
	return true
}

func definitionInterface(nic Interface) DefinitionInterface {
	expected := DefinitionInterface{MAC: DefinitionMAC(nic.MACAddress), Type: "network", Network: DefinitionName(nic.Network)}
	if nic.Network == "" {
		expected.Type = "bridge"
		expected.Bridge = DefinitionName(nic.Bridge)
	}
	return expected
}

type DiskEvidence struct {
	Bus          string `json:"bus,omitempty"`
	Name         string `json:"name"`
	Present      bool   `json:"present"`
	RotationRate int    `json:"rotationRate,omitempty"`
	SizeGiB      int    `json:"sizeGiB"`
	Target       string `json:"target,omitempty"`
}

// ValidateHostPresence accepts evidence only when it proves the exact frozen
// request is realized: the closure present, the daemon active, the declared URI
// answering, every managed network owned, active and carrying its frozen
// definition and set to autostart, every external bridge present, and the pool
// active, set to autostart and targeting its frozen directory.
func ValidateHostPresence(data []byte, request HostRequest, digest string) error {
	evidence, err := decodeHostEvidence(data, digest)
	if err != nil {
		return err
	}
	if evidence.Absent {
		return libvirtPostconditionUnproved.Fail("the provider host adapter did not prove its postcondition", "")
	}
	if !evidence.Hypervisor {
		return libvirtHostDrifted.Fail("the provider host does not carry the hypervisor closure", "")
	}
	if err := matchServices(evidence.Services, request.Services); err != nil {
		return err
	}
	if err := matchFirewallReady(evidence.FirewallReady, request); err != nil {
		return err
	}
	if request.firewallReadyWanted() && !evidence.FirewallReady.Ready {
		return libvirtHostDrifted.Fail("the provider host firewall is not proved enabled and ready",
			"start firewalld.service, confirm firewall-cmd --state reports running, then repeat the apply")
	}
	if err := matchVLANRefusal(evidence.VLANRefusal, request, true); err != nil {
		return err
	}
	if !evidence.URI {
		return libvirtHostSilent.Fail("the declared libvirt connection does not answer", "")
	}
	if !evidence.PoolAnswered || evidence.Pool != "active" {
		return libvirtHostDrifted.Fail("the provider's virtual-media pool is not active", "")
	}
	if !evidence.PoolOwned {
		return libvirtHostDrifted.Fail("the provider's virtual-media pool does not target its frozen directory", "")
	}
	if !evidence.PoolAutostart {
		return libvirtHostDrifted.Fail("the provider's virtual-media pool does not start with the host", "")
	}
	if err := matchRouting(evidence.Routing, request, true); err != nil {
		return err
	}
	if err := matchCarrierPolicy(evidence.CarrierPolicy, request); err != nil {
		return err
	}
	if err := matchConnections(evidence, request); err != nil {
		return err
	}
	if err := matchNetworks(evidence.Networks, request.Networks); err != nil {
		return err
	}
	if !evidence.Postcondition {
		return libvirtPostconditionUnproved.Fail("the provider host adapter did not prove its postcondition", "")
	}
	return nil
}

const firewallUnitRemedy = "repeat the apply to restore the owned readiness unit; start firewalld first if it is not answering"

func (r HostRequest) firewallReadyWanted() bool {
	return len(r.Legs) != 0 || slices.ContainsFunc(r.Networks, func(network Network) bool { return network.Managed })
}

func matchFirewallReady(observed FirewallReadyEvidence, request HostRequest) error {
	if !observed.Answered || observed.Name != request.FirewallReadyUnit {
		remedy := firewallUnitRemedy
		if !request.firewallReadyWanted() {
			remedy = ""
		}
		return libvirtEvidenceMismatch.Fail("the provider host evidence does not prove its frozen firewalld readiness unit", remedy)
	}
	if !request.firewallReadyWanted() {
		if observed.Present || observed.Owned || observed.Enabled || observed.Ready || observed.State != "" {
			return libvirtHostDrifted.Fail("the provider host still holds a firewalld readiness unit its request no longer wants", firewallUnitRemedy)
		}
		return nil
	}
	if !observed.Present || !observed.Owned || !observed.Enabled || observed.State != "active" {
		return libvirtHostDrifted.Fail("the provider's firewalld readiness unit is not owned, active and enabled", firewallUnitRemedy)
	}
	return nil
}

// matchServices requires every frozen driver daemon to be running and enabled.
// A daemon that runs only because something woke it leaves the networks and
// pool it owns absent after the host restarts, so enablement is as much a
// postcondition as the running state is.
func matchServices(observed []ServiceEvidence, frozen []string) error {
	if len(observed) != len(frozen) {
		return libvirtEvidenceMismatch.Fail("the provider host evidence does not cover every libvirt driver daemon", "")
	}
	sorted := slices.Clone(observed)
	slices.SortFunc(sorted, func(x, y ServiceEvidence) int { return strings.Compare(x.Name, y.Name) })
	ordered := slices.Sorted(slices.Values(frozen))
	for index, name := range ordered {
		entry := sorted[index]
		if entry.Name != name {
			return libvirtEvidenceMismatch.Fail("the provider host evidence does not match its frozen driver daemons", "")
		}
		if entry.State != "active" {
			return libvirtHostDrifted.Fail("a libvirt driver daemon the provider depends on is not active", "")
		}
		if !entry.Enabled {
			return libvirtHostDrifted.Fail("a libvirt driver daemon the provider depends on does not start with the host", "")
		}
	}
	return nil
}

// pairNetworks orders the observed networks as the frozen request orders its
// own, and requires exactly one entry of the same name and management for each.
func pairNetworks(observed []NetworkEvidence, frozen []Network) ([]NetworkEvidence, error) {
	if len(observed) != len(frozen) {
		return nil, libvirtEvidenceMismatch.Fail("the provider host evidence does not cover every declared network", "")
	}
	sorted := slices.Clone(observed)
	slices.SortFunc(sorted, func(x, y NetworkEvidence) int { return strings.Compare(x.Name, y.Name) })
	for index, network := range frozen {
		if sorted[index].Name != network.Name || sorted[index].Managed != network.Managed {
			return nil, libvirtEvidenceMismatch.Fail("the provider host evidence does not match its frozen networks", "")
		}
	}
	return sorted, nil
}

func matchNetworks(observed []NetworkEvidence, frozen []Network) error {
	sorted, err := pairNetworks(observed, frozen)
	if err != nil {
		return err
	}
	for index, network := range frozen {
		entry := sorted[index]
		if network.Managed {
			if !entry.Answered {
				return libvirtHostDrifted.Fail("the provider host did not answer for managed libvirt network "+network.Name, "")
			}
			if entry.State != "active" {
				return libvirtHostDrifted.Fail("managed libvirt network "+network.Name+" is not active", "")
			}
		}
		if !entry.Bridge {
			return libvirtHostDrifted.Fail("a declared network bridge is not present on the provider host", "")
		}
		if network.MTU != 0 && entry.MTU == 0 {
			return libvirtHostSilent.Fail("the provider host did not answer for a declared network bridge's MTU", "")
		}
		if network.MTU != 0 && entry.MTU != network.MTU {
			return libvirtHostDrifted.Fail("a declared network bridge does not carry its frozen MTU", "")
		}
		if !network.Managed {
			continue
		}
		if !entry.Owned {
			return libvirtHostDrifted.Fail("a managed libvirt network does not carry this context's ownership", "")
		}
		if !entry.Definition {
			return libvirtHostDrifted.Fail("a managed libvirt network does not carry its frozen definition", "")
		}
		if !entry.Autostart {
			return libvirtHostDrifted.Fail("a managed libvirt network does not start with the host", "")
		}
	}
	return nil
}

// ValidateHostAbsence accepts evidence only when it positively proves that
// every owned network, the pool and its directory are gone: the networks and
// pool through a URI that answered and each through the driver that owns it,
// because a connection or a driver that does not answer reports none of them
// either, and the directory by its path. Packages, foreign networks and
// external bridges are never this block's to remove, so nothing about them
// refuses it.
func ValidateHostAbsence(data []byte, digest string) error {
	evidence, err := decodeHostEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Postcondition || !evidence.Absent {
		return libvirtPostconditionUnproved.Fail("the provider host adapter did not prove removal", "")
	}
	if !slices.Contains([]string{"", "0", "1"}, evidence.PriorForwarding) {
		return libvirtEvidenceMismatch.Fail("the provider host removal evidence reports a forwarding value that is not one", "")
	}
	if !evidence.URI {
		return libvirtHostSilent.Fail("the provider host's hypervisor did not answer, so its removal is not proved", "")
	}
	carrier := evidence.CarrierPolicy
	if !carrier.Answered || carrier.Present || carrier.Owned {
		return libvirtRemovalIncomplete.Fail("the provider host removal evidence does not prove its VLAN carrier policy gone", "")
	}
	ready := evidence.FirewallReady
	if !ready.Answered || ready.Present || ready.Owned || ready.Enabled || ready.Ready || ready.State != "" {
		return libvirtRemovalIncomplete.Fail("the provider host removal evidence does not prove its firewalld readiness unit gone", "")
	}
	if vlan := evidence.VLANRefusal; vlan.Present || vlan.Owned || vlan.Enabled || len(vlan.Routes) > 0 || vlan.State != "" || (vlan.Name != "" && !vlan.Answered) {
		return libvirtRemovalIncomplete.Fail("the provider host removal evidence does not prove its VLAN refusal unit and routes gone", "")
	}
	if evidence.Directory == nil || *evidence.Directory {
		return libvirtRemovalIncomplete.Fail("the provider host removal evidence does not prove its pool directory gone", "")
	}
	if err := connectionsAbsent(evidence); err != nil {
		return err
	}
	if err := routingAbsent(evidence.Routing); err != nil {
		return err
	}
	if !evidence.PoolAnswered {
		return libvirtHostSilent.Fail("the provider host's storage driver did not answer for its pool, so its removal is not proved", "")
	}
	if evidence.Pool != "" {
		return libvirtRemovalIncomplete.Fail("the provider host removal evidence still reports its pool", "")
	}
	for _, network := range evidence.Networks {
		if !network.Managed {
			continue
		}
		if !network.Answered {
			return libvirtHostSilent.Fail("the provider host's network driver did not answer for a managed network, so its removal is not proved", "")
		}
		if network.State != "" || network.Owned {
			return libvirtRemovalIncomplete.Fail("the provider host removal evidence still reports a managed network", "")
		}
	}
	return nil
}

// ValidateHostUnremoved accepts observed evidence only when it proves a
// removal of the frozen request took nothing back: the presence form, through
// a URI that answered, reporting every managed network its driver answered for
// with this context's ownership and active, the pool its driver answered for
// active, and the pool directory present. The removal stops each network and
// the pool before it undefines it, so a stopped one may be its first effect
// and is never read as none. The hypervisor closure, the driver daemons,
// whether a declared bridge exists and whether a network carries its frozen
// definition are what the apply proves, not anything a removal takes back, so
// none plays any part.
func ValidateHostUnremoved(data []byte, request HostRequest, digest string) error {
	evidence, err := decodeHostRemains(data, digest)
	if err != nil {
		return err
	}
	return unremoved(evidence, request)
}

// ValidateHostRemovalUnfinished accepts observed evidence only when it proves
// a removal of the frozen request took back part of what it owns and not the
// rest: the presence form reporting the pool, its directory or one of this
// context's managed networks, without the whole that ValidateHostUnremoved
// reads. The adapter's postcondition is the apply's, which leaves the pool
// directory out, so a host holding everything else carries it proved while
// its directory is gone; like the rest of what the apply proves it plays no
// part here. A managed network defined without this context's ownership is
// foreign and leaves the effect unknown.
func ValidateHostRemovalUnfinished(data []byte, request HostRequest, digest string) error {
	evidence, err := decodeHostRemains(data, digest)
	if err != nil {
		return err
	}
	if err := holdsOwned(evidence); err != nil {
		return err
	}
	if unremoved(evidence, request) == nil {
		return libvirtEvidenceMismatch.Fail("the provider host still holds everything its removal takes back", "")
	}
	return nil
}

// decodeHostRemains decodes observed evidence for this request in its
// presence form, the only form that reports what a removal has still to take
// back.
func decodeHostRemains(data []byte, digest string) (HostEvidence, error) {
	evidence, err := decodeHostEvidence(data, digest)
	if err != nil {
		return HostEvidence{}, err
	}
	if evidence.Absent {
		return HostEvidence{}, libvirtEvidenceMismatch.Fail("the provider host evidence reports a removal, not what remains", "")
	}
	return evidence, nil
}

const vlanRefusalRemedy = "repeat the apply, which restores or adopts the refusing routes under the unit's own key; remove any other route that overlaps a VLAN subnet it names"

func matchVLANRefusal(observed VLANRefusalEvidence, request HostRequest, running bool) error {
	if !observed.Answered || observed.Name != request.VLANRefusalUnit {
		return libvirtEvidenceMismatch.Fail("the provider host evidence does not prove its frozen VLAN refusal unit", vlanRefusalRemedy)
	}
	if len(request.RefusedPrefixes) == 0 {
		if observed.Present || observed.Owned || observed.Enabled || len(observed.Routes) > 0 || observed.State != "" {
			return libvirtHostDrifted.Fail("the provider host still holds a VLAN refusal unit or route its request no longer declares", vlanRefusalRemedy)
		}
		return nil
	}
	if !observed.Present || !observed.Owned || !observed.Enabled || (running && observed.State != "active") {
		return libvirtHostDrifted.Fail("the provider's VLAN refusal unit is not owned, active and enabled", vlanRefusalRemedy)
	}
	if !slices.Equal(observed.Routes, request.RefusedPrefixes) {
		return libvirtHostDrifted.Fail("the provider host does not hold exactly the unreachable routes for the VLAN subnets it refuses", vlanRefusalRemedy)
	}
	return nil
}

func matchFirewallHeld(observed FirewallReadyEvidence, request HostRequest) error {
	if !request.firewallReadyWanted() {
		return matchFirewallReady(observed, request)
	}
	if !observed.Answered || observed.Name != request.FirewallReadyUnit {
		return libvirtEvidenceMismatch.Fail("the provider host evidence does not prove its frozen firewalld readiness unit", "")
	}
	if !observed.Present || !observed.Owned || !observed.Enabled {
		return libvirtHostDrifted.Fail("the provider's firewalld readiness unit is not owned and enabled", "")
	}
	return nil
}

func unremoved(evidence HostEvidence, request HostRequest) error {
	if err := matchFirewallHeld(evidence.FirewallReady, request); err != nil {
		return err
	}
	if err := matchVLANRefusal(evidence.VLANRefusal, request, false); err != nil {
		return err
	}
	if err := matchRouting(evidence.Routing, request, false); err != nil {
		return err
	}
	if !evidence.URI {
		return libvirtHostSilent.Fail("the declared libvirt connection does not answer", "")
	}
	if !evidence.PoolAnswered || evidence.Pool != "active" || !evidence.PoolOwned || evidence.Directory == nil || !*evidence.Directory {
		return libvirtHostDrifted.Fail("the provider host no longer holds its active pool and its directory", "")
	}
	sorted, err := pairNetworks(evidence.Networks, request.Networks)
	if err != nil {
		return err
	}
	for _, entry := range sorted {
		if entry.Managed && (!entry.Answered || !entry.Owned || entry.State != "active") {
			return libvirtHostDrifted.Fail("the provider host no longer holds every managed network it owns active", "")
		}
	}
	if err := carrierHeld(evidence.CarrierPolicy, request); err != nil {
		return err
	}
	return connectionsHeld(evidence, request)
}

// ValidateHostPartial accepts evidence only when it positively proves this
// context's own provider host is part way realized: its pool, its pool
// directory or one of its owned managed networks is present while the whole
// is not. The directory is read by its path, so it counts whether or not the
// URI answered, and its path is this context's own reservation. A managed
// network the hypervisor defines without this context's ownership is foreign,
// so it proves nothing here and leaves the effect unknown. The hypervisor
// closure is shared host software this block never removes, so its presence
// alone is not a partial realization.
func ValidateHostPartial(data []byte, digest string) error {
	evidence, err := decodeHostEvidence(data, digest)
	if err != nil {
		return err
	}
	if evidence.Postcondition || evidence.Absent {
		return libvirtEvidenceMismatch.Fail("the provider host evidence proves a settled state, not a partial one", "")
	}
	return holdsOwned(evidence)
}

// holdsOwned requires the evidence to report something this context owns,
// held refusing routes included, and no managed network defined without
// this context's ownership nor a same-named pool targeting another directory.
func holdsOwned(evidence HostEvidence) error {
	if evidence.Pool != "" && !evidence.PoolOwned {
		return libvirtOwnershipConflict.Fail("a virtual-media pool of the same name targets another directory than this provider's", "")
	}
	ready := evidence.FirewallReady
	if ready.Present && (!ready.Answered || !ready.Owned) {
		return libvirtOwnershipConflict.Fail("a firewalld readiness unit exists without this provider's ownership", "")
	}
	if vlan := evidence.VLANRefusal; vlan.Present && (!vlan.Answered || !vlan.Owned) {
		return libvirtOwnershipConflict.Fail("a VLAN refusal unit exists without this provider's ownership", "")
	}
	held, err := connectionsOwned(evidence)
	if err != nil {
		return err
	}
	routed, err := routingOwned(evidence.Routing)
	if err != nil {
		return err
	}
	carrier := evidence.CarrierPolicy
	if carrier.Present && (!carrier.Answered || !carrier.Owned) {
		return libvirtOwnershipConflict.Fail("a VLAN carrier policy exists without this provider's ownership", "")
	}
	held = held || routed || (carrier.Answered && carrier.Present && carrier.Owned)
	vlan := evidence.VLANRefusal
	present := held || evidence.Pool != "" || (evidence.Directory != nil && *evidence.Directory) || (ready.Answered && ready.Present && ready.Owned) || (vlan.Answered && vlan.Present && vlan.Owned) || (vlan.Answered && len(vlan.Routes) > 0)
	for _, network := range evidence.Networks {
		if !network.Managed || (network.State == "" && !network.Owned) {
			continue
		}
		if !network.Owned {
			return libvirtOwnershipConflict.Fail("a managed libvirt network exists without this context's ownership", "")
		}
		present = true
	}
	if !present {
		return libvirtEvidenceMismatch.Fail("the provider host evidence reports nothing this context owns", "")
	}
	return nil
}

// ValidateMachinePresence accepts evidence only when it proves the frozen
// domain is defined and owned, every disk is present at its frozen size, the
// controller unit runs the pinned image and its ComputerSystem answers.
func ValidateMachinePresence(data []byte, request MachineRequest, digest string) error {
	evidence, err := freshMachineEvidence(data, digest)
	if err != nil {
		return err
	}
	if err := machinePresence(evidence, request); err != nil {
		return err
	}
	if evidence.CustodyDrift || len(evidence.Attached) != 0 {
		return libvirtHostDrifted.Fail("the owned domain does not carry its frozen disk bindings", "")
	}
	if evidence.Definition == nil {
		return libvirtHostSilent.Fail("the hypervisor did not prove the persistent domain definition", "")
	}
	if !matchesMachineDefinition(evidence.Definition, request) {
		return libvirtHostDrifted.Fail("the persistent domain does not carry its frozen definition", "")
	}
	return nil
}

func machinePresence(evidence MachineEvidence, request MachineRequest) error {
	if !evidence.Postcondition || evidence.Absent {
		return libvirtPostconditionUnproved.Fail("the machine adapter did not prove its postcondition", "")
	}
	if evidence.Domain != request.Domain {
		return libvirtEvidenceMismatch.Fail("the machine evidence names another domain", "")
	}
	if !evidence.Owned {
		return libvirtHostDrifted.Fail("the realized domain does not carry this context's ownership", "")
	}
	if evidence.Unit != "active" {
		return libvirtHostDrifted.Fail("the machine's management controller unit is not active", "")
	}
	if evidence.Controller != request.Controller.Image {
		return libvirtHostDrifted.Fail("the running management controller is not the frozen image", "")
	}
	if evidence.System != request.UUID {
		return libvirtHostDrifted.Fail("the management controller does not expose this machine's system", "")
	}
	if evidence.Power == "" {
		return libvirtHostDrifted.Fail("the management controller reported no power state", "")
	}
	return matchDisks(evidence.Disks, request.Disks)
}

func matchDisks(observed []DiskEvidence, frozen []Disk) error {
	sorted, expected, err := pairDisks(observed, frozen)
	if err != nil {
		return err
	}
	for index, disk := range expected {
		if sorted[index].SizeGiB != disk.SizeGiB {
			return libvirtHostDrifted.Fail("a machine disk is not the size the profile froze", "")
		}
		if disk.Media != "" && (sorted[index].Bus != disk.Bus || sorted[index].Target != disk.Target || sorted[index].RotationRate != disk.RotationRate) {
			return libvirtHostDrifted.Fail("a machine data disk does not carry its frozen SCSI target and media presentation", "")
		}
	}
	return nil
}

// pairDisks orders the observed disks and the frozen ones by name, and
// requires exactly one present entry of the same name for each frozen disk.
func pairDisks(observed []DiskEvidence, frozen []Disk) ([]DiskEvidence, []Disk, error) {
	if len(observed) != len(frozen) {
		return nil, nil, libvirtEvidenceMismatch.Fail("the machine evidence does not cover every frozen disk", "")
	}
	sorted := slices.Clone(observed)
	slices.SortFunc(sorted, func(x, y DiskEvidence) int { return strings.Compare(x.Name, y.Name) })
	expected := slices.Clone(frozen)
	slices.SortFunc(expected, func(x, y Disk) int { return strings.Compare(x.Name, y.Name) })
	for index, disk := range expected {
		if sorted[index].Name != disk.Name || !sorted[index].Present {
			return nil, nil, libvirtHostDrifted.Fail("a frozen machine disk is missing", "")
		}
	}
	return sorted, expected, nil
}

// ValidateMachineAbsence accepts evidence only when it positively proves the
// domain, its disks and the controller are gone and nothing listens on the
// controller's socket, so the removal can release that reservation. An empty
// domain proves the domain gone only when the hypervisor answered for it.
func ValidateMachineAbsence(data []byte, digest string) error {
	evidence, err := freshMachineEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Postcondition || !evidence.Absent {
		return libvirtPostconditionUnproved.Fail("the machine adapter did not prove removal", "")
	}
	if !evidence.Answered {
		return libvirtHostSilent.Fail("the hypervisor, or systemd and podman for its controller, did not answer for the machine, so its removal is not proved", "")
	}
	if evidence.Domain != "" || evidence.Unit != "" || evidence.Controller != "" || evidence.System != "" || evidence.Power != "" || evidence.State != "" {
		return libvirtRemovalIncomplete.Fail("the machine removal evidence still reports an owned resource", "")
	}
	for _, disk := range evidence.Disks {
		if disk.Present {
			return libvirtRemovalIncomplete.Fail("the machine removal evidence still reports a disk", "")
		}
	}
	if evidence.ControllerClaimHeld || evidence.DiskDirectoryHeld {
		return libvirtRemovalIncomplete.Fail("the machine removal evidence still reports a native footprint claim", "")
	}
	if evidence.Listener == nil || *evidence.Listener {
		return libvirtRemovalIncomplete.Fail("the machine removal evidence does not prove its controller socket free", "")
	}
	return nil
}

// ValidateMachineUnremoved accepts observed evidence only when it proves a
// removal of the frozen machine took nothing back: the presence form, from a
// hypervisor that answered, reporting the frozen domain with this context's
// ownership, its controller unit active with its container, and every frozen
// disk present. The removal stops the unit before anything else, so a unit
// that is not active may be its first effect and is never read as none. The
// image the controller runs, the power state its ComputerSystem reports, the
// domain's UUID and run state and each disk's size are what the apply proves,
// and a listener on the socket is alone not proved to be this Machine's; none
// of them is anything a removal takes back, so none plays any part.
func ValidateMachineUnremoved(data []byte, request MachineRequest, digest string) error {
	evidence, err := decodeMachineRemains(data, digest)
	if err != nil {
		return err
	}
	return machineUnremoved(evidence, request)
}

// ValidateMachineRemovalUnfinished accepts observed evidence only when it
// proves a removal of the frozen machine took back part of what it owns and
// not the rest: the presence form reporting the domain, its controller unit or
// container, or one of its disks, without the whole that
// ValidateMachineUnremoved reads. The adapter's postcondition is the apply's,
// so it plays no part here. A same-name domain without this context's
// ownership is foreign and leaves the effect unknown.
func ValidateMachineRemovalUnfinished(data []byte, request MachineRequest, digest string) error {
	evidence, err := decodeMachineRemains(data, digest)
	if err != nil {
		return err
	}
	if err := holdsMachine(evidence); err != nil {
		return err
	}
	if machineUnremoved(evidence, request) == nil {
		return libvirtEvidenceMismatch.Fail("the machine still holds everything its removal takes back", "")
	}
	return nil
}

// decodeMachineRemains decodes observed evidence for this request in its
// presence form, the only form that reports what a removal has still to take
// back.
func decodeMachineRemains(data []byte, digest string) (MachineEvidence, error) {
	evidence, err := decodeMachineEvidence(data, digest)
	if err != nil {
		return MachineEvidence{}, err
	}
	if evidence.Absent {
		return MachineEvidence{}, libvirtEvidenceMismatch.Fail("the machine evidence reports a removal, not what remains", "")
	}
	return evidence, nil
}

func machineUnremoved(evidence MachineEvidence, request MachineRequest) error {
	if !evidence.Answered {
		return libvirtHostSilent.Fail("the hypervisor, or systemd and podman for its controller, did not answer for the machine", "")
	}
	if evidence.Domain != request.Domain || !evidence.Owned {
		return libvirtHostDrifted.Fail("the machine no longer holds its owned domain", "")
	}
	if evidence.Unit != "active" || evidence.Controller == "" {
		return libvirtHostDrifted.Fail("the machine no longer holds its controller unit active", "")
	}
	_, _, err := pairDisks(evidence.Disks, request.Disks)
	return err
}

// ValidateMachinePartial accepts evidence only when it positively proves this
// context's own machine is part way realized: its domain, controller unit or
// one of its disks is present while the whole is not. A same-name domain
// without this context's ownership is foreign and is never converged, so it
// leaves the effect unknown rather than failed.
func ValidateMachinePartial(data []byte, request MachineRequest, digest string) error {
	evidence, err := freshMachineEvidence(data, digest)
	if err != nil {
		return err
	}
	if evidence.Absent || evidence.Domain != "" && evidence.Domain != request.Domain {
		return libvirtEvidenceMismatch.Fail("the machine evidence does not name a partial realization of this request", "")
	}
	for _, disk := range evidence.Disks {
		if !disk.Present {
			continue
		}
		for _, frozen := range request.Disks {
			if disk.Name == frozen.Name && disk.SizeGiB != frozen.SizeGiB {
				return libvirtHostDrifted.Fail("a machine disk is not the size the profile froze", "")
			}
		}
	}
	if evidence.Postcondition {
		definitionDrift := evidence.Definition != nil && !matchesMachineDefinition(evidence.Definition, request)
		if !definitionDrift && !evidence.CustodyDrift && len(evidence.Attached) == 0 {
			return libvirtEvidenceMismatch.Fail("the machine evidence proves no partial realization", "")
		}
		if err := machinePresence(evidence, request); err != nil {
			return err
		}
	}
	return holdsMachine(evidence)
}

// holdsMachine requires the evidence to report the domain, the controller unit
// or container, or one of the disks, and no same-name domain defined without
// this context's ownership.
func holdsMachine(evidence MachineEvidence) error {
	if evidence.Domain != "" && !evidence.Owned {
		return libvirtOwnershipConflict.Fail("a domain of the same name exists without this context's ownership", "")
	}
	if !machineRemains(evidence) {
		return libvirtEvidenceMismatch.Fail("the machine evidence reports nothing this context owns", "")
	}
	return nil
}

func decodeHostEvidence(data []byte, digest string) (HostEvidence, error) {
	evidence, err := reconciliation.DecodeEvidence[HostEvidence](data, maxEvidenceBytes, "provider host")
	if err != nil {
		return HostEvidence{}, err
	}
	if evidence.Request != digest {
		return HostEvidence{}, libvirtEvidenceMismatch.Fail("the provider host evidence names another request", "")
	}
	if err := validConnectionShapes(evidence.Connections); err != nil {
		return HostEvidence{}, err
	}
	return evidence, nil
}

func freshMachineEvidence(data []byte, digest string) (MachineEvidence, error) {
	if claimed, err := reconciliation.DecodeEvidence[MachineEvidence](data, maxEvidenceBytes, "machine"); err == nil && claimed.Postcondition && !claimed.Answered {
		return MachineEvidence{}, libvirtHostSilent.Fail("the machine evidence claims its postcondition from reads the host did not answer", "")
	}
	return decodeMachineEvidence(data, digest)
}

func decodeMachineEvidence(data []byte, digest string) (MachineEvidence, error) {
	evidence, err := reconciliation.DecodeEvidence[MachineEvidence](data, maxEvidenceBytes, "machine")
	if err != nil {
		return MachineEvidence{}, err
	}
	if evidence.Request != digest {
		return MachineEvidence{}, libvirtEvidenceMismatch.Fail("the machine evidence names another request", "")
	}
	if !evidence.Answered {
		evidence.Postcondition = false
	}
	if evidence.Definition != nil && !validDefinition(*evidence.Definition) {
		return MachineEvidence{}, libvirtEvidenceMismatch.Fail("the machine evidence has an unreadable persistent definition", "")
	}
	if slices.ContainsFunc(evidence.Attached, func(disk DiskEvidence) bool { return !attachedTarget.MatchString(disk.Target) }) {
		return MachineEvidence{}, libvirtEvidenceMismatch.Fail("the machine evidence lists an attached disk under a target no host observation reports", "")
	}
	return evidence, nil
}

var attachedTarget = regexp.MustCompile(`\A[a-z]{1,8}[0-9a-z]{0,8}\z`)
