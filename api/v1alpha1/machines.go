package v1alpha1

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// MachineSpec describes physical and virtual machines as well as systems
// provided by an operator. Membership is declared by each cluster.
type MachineSpec struct {
	SiteRef          string           `json:"siteRef,omitempty"`
	Hardware         *MachineHardware `json:"hardware,omitempty"`
	OS               MachineOS        `json:"os" explicit:"*"`
	Network          *MachineNetwork  `json:"network,omitempty"`
	Access           *MachineAccess   `json:"access,omitempty" explicit:"*"`
	EgressProfileRef string           `json:"egressProfileRef,omitempty"`
}

type MachineHardware struct {
	HostRef     string `json:"hostRef,omitempty" explicit:"*"`
	ProviderRef string `json:"providerRef,omitempty" explicit:"*"`
	ProfileRef  string `json:"profileRef,omitempty" explicit:"*"`

	Firmware            *MachineFirmware `json:"firmware,omitempty"`
	NICs                []MachineNIC     `json:"nics,omitzero"`
	RootDisk            *RootDisk        `json:"rootDisk,omitempty" explicit:"*"`
	DataDisks           []DataDisk       `json:"dataDisks,omitzero" explicit:"*"`
	MaintenanceImageRef string           `json:"maintenanceImageRef,omitempty" explicit:"*"`
}

type BareMetalHostSpec struct {
	ProviderRef  string        `json:"providerRef" explicit:"*"`
	UUID         string        `json:"uuid,omitempty" explicit:"*"`
	SerialNumber string        `json:"serialNumber,omitempty" explicit:"*"`
	BMC          MachineBMC    `json:"bmc" explicit:"*"`
	NICs         []PhysicalNIC `json:"nics" explicit:"*"`
}

type PhysicalNIC struct {
	Name          string `json:"name"`
	MACAddress    string `json:"macAddress"`
	AttachmentRef string `json:"attachmentRef,omitempty" explicit:"*"`
}

// MachineNICs returns a separate view for layout and machine identity checks.
func (h BareMetalHostSpec) MachineNICs() []MachineNIC {
	nics := make([]MachineNIC, len(h.NICs))
	for i, nic := range h.NICs {
		nics[i] = MachineNIC(nic)
	}
	return nics
}

func (h BareMetalHostSpec) validate() error {
	if len(h.NICs) == 0 {
		return errors.New("spec.nics is required")
	}
	if h.UUID != "" && !systemUUID.MatchString(h.UUID) {
		return errors.New("spec.uuid is invalid")
	}
	return validateNICs(h.MachineNICs(), true)
}

var systemUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type MachineBMC struct {
	Address        string           `json:"address" explicit:"*"`
	CredentialsRef string           `json:"credentialsRef,omitempty"`
	TLS            *BMCTLS          `json:"tls,omitempty"`
	VirtualMedia   *BMCVirtualMedia `json:"virtualMedia,omitempty"`
}

type BMCTLS struct {
	Verification   string `json:"verification,omitempty" enum:"verified,certificate,unverified" explicit:"certificate,unverified"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type BMCVirtualMedia struct {
	Verification        string `json:"verification,omitempty" enum:"verified,unverified" explicit:"unverified"`
	RestoreVerification *bool  `json:"restoreVerification,omitempty" explicit:"*"`
}

type MachineFirmware struct {
	Mode           string         `json:"mode,omitempty" enum:"enforce,prove"`
	SecureBoot     *bool          `json:"secureBoot,omitempty"`
	BIOSAttributes map[string]any `json:"biosAttributes,omitzero"`
}

type MachineNIC struct {
	Name          string `json:"name"`
	MACAddress    string `json:"macAddress,omitempty"`
	AttachmentRef string `json:"attachmentRef,omitempty" explicit:"*"`
}

// RootDisk identifies one disk by WWN, serial with size, or first-contact discovery.
type RootDisk struct {
	WWN          string         `json:"wwn,omitempty"`
	SerialNumber string         `json:"serialNumber,omitempty"`
	SizeBytes    *int64         `json:"sizeBytes,omitempty"`
	Discover     *DiskDiscovery `json:"discover,omitempty"`
	OnInstall    string         `json:"onInstall,omitempty" enum:"requireBlank,overwrite" explicit:"overwrite"`
	OnRemoval    string         `json:"onRemoval,omitempty" enum:"retain,metadataClear,logicalOverwrite" explicit:"metadataClear,logicalOverwrite"`
}

type DiskDiscovery struct {
	Match *DiskMatch `json:"match,omitempty"`
}

type DiskMatch struct {
	Model        string `json:"model,omitempty"`
	MinSizeBytes *int64 `json:"minSizeBytes,omitempty"`
	MaxSizeBytes *int64 `json:"maxSizeBytes,omitempty"`
}

type DataDisk struct {
	SerialNumber string `json:"serialNumber"`
	WWN          string `json:"wwn,omitempty"`
	SizeBytes    int64  `json:"sizeBytes"`
	OnInstall    string `json:"onInstall,omitempty" enum:"retain,metadataClear" explicit:"metadataClear"`
	OnRemoval    string `json:"onRemoval,omitempty" enum:"retain,metadataClear,logicalOverwrite" explicit:"metadataClear,logicalOverwrite"`
}

type MachineOS struct {
	Install          *MachineInstall `json:"install,omitempty" arm:"true"`
	ClusterInstalled *struct{}       `json:"clusterInstalled,omitempty" arm:"true"`
	Uninstalled      *struct{}       `json:"uninstalled,omitempty" arm:"true"`
	Provided         *struct{}       `json:"provided,omitempty" arm:"true"`
}

type MachineInstall struct {
	ProfileRef string `json:"profileRef" explicit:"*"`
}

type MachineNetwork struct {
	ConfigRef         string           `json:"configRef,omitempty"`
	InstallAddressRef string           `json:"installAddressRef,omitempty"`
	Addresses         []MachineAddress `json:"addresses,omitzero" explicit:"*"`
	Contacts          []MachineContact `json:"contacts,omitzero" explicit:"*"`
	InterfaceMatches  []InterfaceMatch `json:"interfaceMatches,omitzero"`
}

type MachineAddress struct {
	Name      string `json:"name"`
	Address   string `json:"address"`
	Interface string `json:"interface"`
}

// MachineContact is a dial target, never an assignment to an interface.
type MachineContact struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

type InterfaceMatch struct {
	Interface string `json:"interface"`
	NICRef    string `json:"nicRef"`
}

type MachineAccess struct {
	Local *struct{}   `json:"local,omitempty" arm:"true"`
	SSH   *MachineSSH `json:"ssh,omitempty" arm:"true"`
}

type MachineSSH struct {
	AddressRef string `json:"addressRef,omitempty"`
	Port       *int   `json:"port,omitempty"`
	User       string `json:"user"`
	KeyPairRef string `json:"keyPairRef"`
	Privilege  string `json:"privilege,omitempty" enum:"root,sudo"`
}

func (s MachineSpec) validate() error {
	if !exactlyOne(s.OS.Install != nil, s.OS.ClusterInstalled != nil, s.OS.Provided != nil, s.OS.Uninstalled != nil) {
		return errors.New("spec.os requires exactly one of install, clusterInstalled, provided or uninstalled")
	}
	if s.OS.Provided != nil {
		if s.Hardware != nil || (s.Network != nil && (s.Network.ConfigRef != "" || s.Network.Addresses != nil || s.Network.InterfaceMatches != nil || s.Network.InstallAddressRef != "")) {
			return errors.New("a provided machine cannot declare hardware or network settings other than contacts")
		}
		if s.Access == nil || !exactlyOne(s.Access.Local != nil, s.Access.SSH != nil) {
			return errors.New("a provided machine requires exactly one of spec.access.local or spec.access.ssh")
		}
		if ssh := s.Access.SSH; ssh != nil && ssh.AddressRef != "" && ssh.AddressRef != "fqdn" {
			if s.Network == nil || !slices.ContainsFunc(s.Network.Contacts, func(c MachineContact) bool { return c.Name == ssh.AddressRef }) {
				return errors.New("spec.access.ssh.addressRef must name a contact")
			}
		}
		return nil
	}
	if s.Access != nil || s.EgressProfileRef != "" {
		return errors.New("spec.access and spec.egressProfileRef require spec.os.provided")
	}
	h := s.Hardware
	if h == nil || !exactlyOne(h.HostRef != "", h.ProviderRef != "") {
		return errors.New("spec.hardware requires exactly one of hostRef or providerRef")
	}
	if s.OS.Uninstalled != nil && (h.HostRef != "" || s.Network != nil) {
		return errors.New("spec.os.uninstalled requires a virtual machine without guest network settings")
	}
	if h.HostRef == "" {
		if h.ProfileRef == "" || h.Firmware != nil || h.RootDisk != nil || h.DataDisks != nil || h.MaintenanceImageRef != "" {
			return errors.New("virtual hardware requires profileRef and cannot specify bare-metal fields")
		}
		return nil
	}
	if h.ProfileRef != "" || h.RootDisk == nil || h.NICs != nil {
		return errors.New("bare-metal hardware requires a root disk and forbids profileRef and nics")
	}
	return h.validateDisks(s.OS.ClusterInstalled != nil)
}

var sshUsername = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]*[$]?$`)

func (s MachineSSH) validate() error {
	if s.Port != nil && (*s.Port < 1 || *s.Port > 65535) {
		return errors.New("port must be in 1..65535")
	}
	if !sshUsername.MatchString(s.User) || s.Privilege == "root" && s.User != "root" {
		return errors.New("invalid SSH user or root privilege")
	}
	return nil
}

func (n MachineNetwork) validate() error {
	names := make(map[string]bool)
	ips := make(map[netip.Addr]bool)
	for i, a := range n.Addresses {
		ip, err := netip.ParseAddr(a.Address)
		if err != nil || !usableIP(ip) || ips[ip] || names[a.Name] {
			return fmt.Errorf("addresses[%d] needs a unique static IP and name", i)
		}
		names[a.Name], ips[ip] = true, true
	}
	if n.InstallAddressRef != "" && !names[n.InstallAddressRef] {
		return errors.New("installAddressRef must name a static address")
	}
	for i, c := range n.Contacts {
		if !validHost(c.Address) || names[c.Name] {
			return fmt.Errorf("contacts[%d] requires an IP or DNS name and a unique contact name", i)
		}
		names[c.Name] = true
	}
	return nil
}

func (b MachineBMC) validate() error {
	u, err := url.Parse(b.Address)
	const base = "/redfish/v1/Systems/"
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(b.Address, "?#") || !strings.HasPrefix(u.Path, base) || !validSystemID(u.Path[len(base):]) {
		return errors.New("address must be the Redfish URL of one system")
	}
	if b.TLS != nil && b.TLS.Verification == "certificate" && b.TLS.TrustBundleRef == "" {
		return errors.New("certificate pinning requires a host-specific tls.trustBundleRef")
	}
	if b.TLS != nil && b.TLS.Verification == "unverified" {
		if b.TLS.TrustBundleRef != "" {
			return errors.New("tls.trustBundleRef requires verified TLS")
		}
	} else if u.Scheme == "http" {
		return errors.New("an HTTP BMC address requires explicitly unverified TLS")
	}
	if m := b.VirtualMedia; m != nil && m.RestoreVerification != nil && m.Verification != "unverified" {
		return errors.New("virtualMedia.restoreVerification requires virtualMedia.verification: unverified")
	}
	return nil
}

func validSystemID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.Contains(id, "/")
}

var macAddress = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)

func (h MachineHardware) validate() error { return validateNICs(h.NICs, false) }
func validateNICs(nics []MachineNIC, physical bool) error {
	names, addresses := make(map[string]bool), make(map[string]bool)
	for i, nic := range nics {
		if names[nic.Name] || (nic.MACAddress != "" && addresses[nic.MACAddress]) {
			return fmt.Errorf("nics[%d] repeats a name or MAC address", i)
		}
		if (physical || nic.MACAddress != "") && !macAddress.MatchString(nic.MACAddress) {
			return fmt.Errorf("nics[%d] requires a lower-case, colon-separated MAC address", i)
		}
		names[nic.Name], addresses[nic.MACAddress] = true, true
	}
	return nil
}

func (f MachineFirmware) validate() error {
	for name, value := range f.BIOSAttributes {
		if strings.Contains(strings.ToLower(name), "password") {
			return errors.New("biosAttributes cannot contain password settings")
		}
		switch value.(type) {
		case bool, string, int, int64, uint64:
		default:
			return errors.New("biosAttributes accepts only strings, integers or booleans")
		}
	}
	return nil
}

var diskWWN = regexp.MustCompile(`^0x([0-9a-f]{16}){1,2}$`)

func (m DiskMatch) validate() error {
	if m.MinSizeBytes != nil && *m.MinSizeBytes <= 0 || m.MaxSizeBytes != nil && *m.MaxSizeBytes <= 0 ||
		m.MinSizeBytes != nil && m.MaxSizeBytes != nil && *m.MinSizeBytes > *m.MaxSizeBytes {
		return errors.New("disk size bounds must be positive and ordered")
	}
	return nil
}

func (d RootDisk) validate() error {
	if d.Discover != nil {
		if d.WWN != "" || d.SerialNumber != "" || d.SizeBytes != nil || d.OnInstall == "overwrite" {
			return errors.New("discover cannot be combined with wwn, serialNumber, sizeBytes or onInstall overwrite")
		}
		return nil
	}
	if d.WWN == "" && d.SerialNumber == "" || d.SizeBytes == nil && (d.SerialNumber != "" || d.OnInstall == "overwrite") {
		return errors.New("requires a WWN or serialNumber, with exact sizeBytes for serialNumber or overwrite")
	}
	if d.WWN != "" && (!diskWWN.MatchString(d.WWN) || strings.Trim(d.WWN[2:], "0") == "") {
		return errors.New("wwn requires 0x and 16 or 32 lower-case hex digits with a nonzero value")
	}
	if d.SizeBytes != nil && *d.SizeBytes <= 0 {
		return errors.New("sizeBytes must be positive")
	}
	return nil
}

func (h *MachineHardware) OverwritesRoot() bool {
	return h != nil && h.RootDisk != nil && h.RootDisk.OnInstall == "overwrite"
}

func (h MachineHardware) ErasesOnRemoval() bool {
	erases := func(v string) bool { return v != "" && v != "retain" }
	return h.RootDisk != nil && erases(h.RootDisk.OnRemoval) || slices.ContainsFunc(h.DataDisks, func(d DataDisk) bool { return erases(d.OnRemoval) })
}
func (h MachineHardware) validateDisks(clusterInstalled bool) error {
	root := h.RootDisk
	erase := root.OnRemoval != "" && root.OnRemoval != "retain"
	serials, wwns := map[string]bool{root.SerialNumber: true}, map[string]bool{root.WWN: true}
	for i, d := range h.DataDisks {
		if d.SerialNumber == "" || d.SizeBytes <= 0 || (d.WWN != "" && !diskWWN.MatchString(d.WWN)) {
			return fmt.Errorf("spec.hardware.dataDisks[%d] has an invalid disk identity or size", i)
		}
		if serials[d.SerialNumber] || (d.WWN != "" && wwns[d.WWN]) {
			return fmt.Errorf("spec.hardware.dataDisks[%d] repeats a disk identity", i)
		}
		serials[d.SerialNumber], wwns[d.WWN] = true, true
		if clusterInstalled && d.OnInstall == "metadataClear" {
			return fmt.Errorf("spec.hardware.dataDisks[%d].onInstall cannot clear metadata with clusterInstalled", i)
		}
		erase = erase || (d.OnRemoval != "" && d.OnRemoval != "retain")
	}
	if clusterInstalled && (erase || root.Discover != nil) && h.MaintenanceImageRef == "" {
		return errors.New("spec.hardware.maintenanceImageRef is required for clusterInstalled disk discovery or erasure")
	}
	return nil
}
