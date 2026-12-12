package v1alpha1

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// MachineSpec describes physical and virtual machines as well as systems
// provided by an operator. Membership is declared by each cluster.
type MachineSpec struct {
	Site     string           `json:"site,omitempty"`
	Hardware *MachineHardware `json:"hardware,omitempty"`
	OS       MachineOS        `json:"os"`
	Network  *MachineNetwork  `json:"network,omitempty"`
	Access   *MachineAccess   `json:"access,omitempty"`
	Proxy    *ProxyReference  `json:"proxy,omitempty"`
}

type MachineHardware struct {
	ProviderRef    string           `json:"providerRef"`
	ProfileRef     string           `json:"profileRef,omitempty"`
	BMC            *MachineBMC      `json:"bmc,omitempty"`
	Firmware       *MachineFirmware `json:"firmware,omitempty"`
	NICs           []MachineNIC     `json:"nics,omitzero"`
	RootDisk       *RootDisk        `json:"rootDisk,omitempty"`
	DataDisks      []DataDisk       `json:"dataDisks,omitzero"`
	WorkerImageRef string           `json:"workerImageRef,omitempty"`
}

type MachineBMC struct {
	Address        string           `json:"address"`
	CredentialsRef string           `json:"credentialsRef,omitempty"`
	TLS            *BMCTLS          `json:"tls,omitempty"`
	VirtualMedia   *BMCVirtualMedia `json:"virtualMedia,omitempty"`
}

type BMCTLS struct {
	Verification   string `json:"verification,omitempty" enum:"verified,unverified" explicit:"unverified"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type BMCVirtualMedia struct {
	Verification string `json:"verification,omitempty" enum:"verified,unverified" explicit:"unverified"`
}

type MachineFirmware struct {
	Mode           string         `json:"mode,omitempty" enum:"enforce,prove"`
	SecureBoot     *bool          `json:"secureBoot,omitempty"`
	BIOSAttributes map[string]any `json:"biosAttributes,omitzero"`
}

type MachineNIC struct {
	Name       string `json:"name"`
	MACAddress string `json:"macAddress,omitempty"`
	SegmentRef string `json:"segmentRef,omitempty"`
}

// RootDisk identifies one disk by WWN, serial with size, or first-contact discovery.
type RootDisk struct {
	WWN          string         `json:"wwn,omitempty"`
	SerialNumber string         `json:"serialNumber,omitempty"`
	SizeBytes    *int64         `json:"sizeBytes,omitempty"`
	Discover     *DiskDiscovery `json:"discover,omitempty"`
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
	Install          *MachineInstall `json:"install,omitempty"`
	ClusterInstalled *struct{}       `json:"clusterInstalled,omitempty"`
	Provided         *struct{}       `json:"provided,omitempty"`
}

type MachineInstall struct {
	ProfileRef string `json:"profileRef"`
}

type MachineNetwork struct {
	ConfigRef         string           `json:"configRef,omitempty"`
	InstallAddressRef string           `json:"installAddressRef,omitempty"`
	Addresses         []MachineAddress `json:"addresses,omitzero"`
	InterfaceMatches  []InterfaceMatch `json:"interfaceMatches,omitzero"`
}

type MachineAddress struct {
	Name      string `json:"name"`
	Address   string `json:"address"`
	Interface string `json:"interface,omitempty"`
}

type InterfaceMatch struct {
	Interface string `json:"interface"`
	NICRef    string `json:"nicRef"`
}

type MachineAccess struct {
	Local *struct{}   `json:"local,omitempty"`
	SSH   *MachineSSH `json:"ssh,omitempty"`
}

type MachineSSH struct {
	AddressRef string `json:"addressRef,omitempty"`
	Port       *int   `json:"port,omitempty"`
	User       string `json:"user"`
	KeyPairRef string `json:"keyPairRef"`
	Privilege  string `json:"privilege,omitempty" enum:"root,sudo"`
}

func (s MachineSpec) validate() error {
	if !exactlyOne(s.OS.Install != nil, s.OS.ClusterInstalled != nil, s.OS.Provided != nil) {
		return errors.New("spec.os requires exactly one of install, clusterInstalled or provided")
	}
	if s.OS.Provided != nil {
		if s.Hardware != nil || (s.Network != nil && s.Network.ConfigRef != "") {
			return errors.New("a provided machine cannot declare spec.hardware or spec.network.configRef")
		}
		if s.Access == nil || !exactlyOne(s.Access.Local != nil, s.Access.SSH != nil) {
			return errors.New("a provided machine requires exactly one of spec.access.local or spec.access.ssh")
		}
		return nil
	}
	if s.Access != nil || s.Proxy != nil {
		return errors.New("spec.access and spec.proxy require spec.os.provided")
	}
	h := s.Hardware
	if h == nil || h.ProviderRef == "" {
		return errors.New("spec.hardware.providerRef is required for installation")
	}
	if h.BMC == nil {
		if h.ProfileRef == "" || h.Firmware != nil || h.RootDisk != nil || h.DataDisks != nil || h.WorkerImageRef != "" {
			return errors.New("virtual hardware requires profileRef and cannot specify bare-metal fields")
		}
		return nil
	}
	if h.ProfileRef != "" || h.RootDisk == nil || len(h.NICs) == 0 {
		return errors.New("bare-metal hardware requires a root disk and NICs and forbids profileRef")
	}
	return h.validateDisks(s.OS.ClusterInstalled != nil)
}

func (b MachineBMC) validate() error {
	u, err := url.Parse(b.Address)
	const base = "/redfish/v1/Systems/"
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(b.Address, "?#") || !strings.HasPrefix(u.Path, base) || !validSystemID(u.Path[len(base):]) {
		return errors.New("address must be the Redfish URL of one system")
	}
	if b.TLS != nil && b.TLS.Verification == "unverified" {
		if b.TLS.TrustBundleRef != "" {
			return errors.New("tls.trustBundleRef requires verified TLS")
		}
	} else if u.Scheme == "http" {
		return errors.New("an HTTP BMC address requires explicitly unverified TLS")
	}
	return nil
}

func validSystemID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.Contains(id, "/")
}

var macAddress = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)

func (h MachineHardware) validate() error {
	names, addresses := make(map[string]bool), make(map[string]bool)
	for i, nic := range h.NICs {
		if names[nic.Name] || (nic.MACAddress != "" && addresses[nic.MACAddress]) {
			return fmt.Errorf("nics[%d] repeats a name or MAC address", i)
		}
		if (h.BMC != nil || nic.MACAddress != "") && !macAddress.MatchString(nic.MACAddress) {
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

func (d RootDisk) validate() error {
	if !exactlyOne(d.WWN != "", d.SerialNumber != "", d.Discover != nil) || (d.SerialNumber != "") != (d.SizeBytes != nil) {
		return errors.New("requires a WWN, serialNumber with sizeBytes or discover")
	}
	if d.WWN != "" && !diskWWN.MatchString(d.WWN) {
		return errors.New("wwn requires 0x and 16 or 32 lower-case hex digits")
	}
	if d.SizeBytes != nil && *d.SizeBytes <= 0 {
		return errors.New("sizeBytes must be positive")
	}
	return nil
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
	if erase && h.BMC.TLS != nil && h.BMC.TLS.Verification == "unverified" {
		return errors.New("erasing disks on removal requires verified BMC TLS")
	}
	if clusterInstalled && (erase || root.Discover != nil) && h.WorkerImageRef == "" {
		return errors.New("spec.hardware.workerImageRef is required for clusterInstalled disk discovery or erasure")
	}
	return nil
}
