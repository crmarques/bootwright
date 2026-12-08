package installation

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

type BootNetwork struct {
	Address     string   `json:"address"`
	BondOptions []string `json:"bondOptions,omitempty"`
	BondPorts   []string `json:"bondPorts,omitempty"`
	Gateway     string   `json:"gateway,omitempty"`
	Interface   string   `json:"interface"`
	Prefix      int      `json:"prefix"`
	Type        string   `json:"type"`
	VLANBase    string   `json:"vlanBase,omitempty"`
	VLANID      int      `json:"vlanID,omitempty"`
}

func BootNetworkOf(input Installation) BootNetwork {
	return BootNetwork{Address: input.Address, Prefix: input.Prefix, Gateway: input.Gateway, Interface: input.Interface, Type: input.InterfaceType,
		VLANBase: input.VLANBase, VLANID: input.VLANID, BondPorts: slices.Clone(input.BondPorts), BondOptions: slices.Clone(input.BondOptions)}
}

var (
	bootBondName  = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	bootBondValue = regexp.MustCompile(`^[^\s;="'\\#]+$`)
)

func ValidateBootNetwork(network BootNetwork) string {
	address, err := netip.ParseAddr(network.Address)
	if err != nil || !address.Is4() || address.String() != network.Address || network.Prefix < 1 || network.Prefix > 32 {
		return "has no static IPv4 install address with a prefix of 1 to 32"
	}
	if gateway, err := netip.ParseAddr(network.Gateway); network.Gateway != "" && (err != nil || !gateway.Is4() || gateway.String() != network.Gateway) {
		return "has an install gateway that is not an IPv4 literal"
	}
	if !api.ValidLexical(api.LexicalIfname, network.Interface) {
		return "has no install interface name the erase image can raise"
	}
	device, vlan := network.Interface, network.Type == "vlan"
	switch {
	case network.Type != "ethernet" && network.Type != "bond" && !vlan:
		return "has an install interface of type " + network.Type + ", which is not ethernet, bond or vlan"
	case vlan && (!api.ValidLexical(api.LexicalIfname, network.VLANBase) || network.VLANBase == network.Interface || network.VLANID < 1 || network.VLANID > 4094):
		return "has an install VLAN without a distinct base interface and an id of 1 to 4094"
	case !vlan && (network.VLANBase != "" || network.VLANID != 0):
		return "names a VLAN on an install interface that is not a VLAN"
	case vlan:
		device = network.VLANBase
	}
	bonded := network.Type == "bond" || vlan && len(network.BondPorts) != 0
	if !bonded {
		if len(network.BondPorts) != 0 || len(network.BondOptions) != 0 {
			return "names bond ports or options on an install interface that is no bond"
		}
		return ""
	}
	return bootBondRefusal(device, network.BondPorts, network.BondOptions)
}

func bootBondRefusal(device string, ports, options []string) string {
	if len(ports) == 0 || slices.Contains(ports, device) || len(slices.Compact(slices.Sorted(slices.Values(ports)))) != len(ports) ||
		slices.ContainsFunc(ports, func(port string) bool { return !api.ValidLexical(api.LexicalIfname, port) }) {
		return "has an install bond without distinct port interfaces other than the bond"
	}
	if len(options) == 0 || !strings.HasPrefix(options[0], "mode=") {
		return "has an install bond whose options do not start with its mode"
	}
	names := map[string]bool{}
	for _, option := range options {
		name, value, found := strings.Cut(option, "=")
		if !found || names[name] || !bootBondName.MatchString(name) || len(value) > 1024 || !bootBondValue.MatchString(value) {
			return "has an install bond option the erase image cannot carry"
		}
		names[name] = true
	}
	return ""
}
