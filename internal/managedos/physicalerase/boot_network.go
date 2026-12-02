package physicalerase

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	bootInterface  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}$`)
	bootHostname   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	bootBondOption = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}=[A-Za-z0-9_.-]{1,64}$`)
	bootVLANID     = regexp.MustCompile(`^[1-9][0-9]{0,3}$`)
	bootFields     = []string{"bootproto", "device", "bondslaves", "bondopts", "vlanid", "interfacename", "ip", "netmask", "hostname", "onboot", "gateway", "nameserver"}
)

type BootNetwork struct {
	Device, Hostname, Interface string
	Address, Netmask, Gateway   string
	BondPorts, BondOptions      []string
	VLANID                      string
}

func ParseBootNetwork(network string) (BootNetwork, bool) {
	lines := strings.Split(strings.TrimSuffix(network, "\n"), "\n")
	if network == "" || len(lines) != 1 || strings.ContainsAny(lines[0], "\r\v\f\x1c\x1d\x1e\x1f\u0085\u2028\u2029") {
		return BootNetwork{}, false
	}
	words := strings.Fields(lines[0])
	if len(words) == 0 || words[0] != "network" {
		return BootNetwork{}, false
	}
	fields := map[string]string{}
	for _, word := range words[1:] {
		key, value, separated := strings.Cut(word, "=")
		name, flagged := strings.CutPrefix(key, "--")
		known := name == "activate"
		if separated {
			known = slices.Contains(bootFields, name)
		}
		if _, repeated := fields[name]; !flagged || !known || repeated || separated && value == "" {
			return BootNetwork{}, false
		}
		fields[name] = value
	}
	for _, required := range []string{"device", "ip", "netmask", "hostname"} {
		if _, found := fields[required]; !found {
			return BootNetwork{}, false
		}
	}
	if fields["bootproto"] != "static" {
		return BootNetwork{}, false
	}
	network4 := BootNetwork{Device: fields["device"], Hostname: fields["hostname"], Interface: fields["device"]}
	address, err := netip.ParseAddr(fields["ip"])
	if err != nil || !address.Is4() {
		return BootNetwork{}, false
	}
	network4.Address = address.String()
	mask, ok := dottedMask(fields["netmask"])
	if !ok {
		return BootNetwork{}, false
	}
	network4.Netmask = mask
	if gateway, found := fields["gateway"]; found {
		parsed, err := netip.ParseAddr(gateway)
		if err != nil || !parsed.Is4() {
			return BootNetwork{}, false
		}
		network4.Gateway = parsed.String()
	}
	if !bootInterface.MatchString(network4.Device) || !bootHostname.MatchString(network4.Hostname) {
		return BootNetwork{}, false
	}
	_, ports := fields["bondslaves"]
	_, options := fields["bondopts"]
	if ports || options {
		network4.BondPorts, network4.BondOptions = strings.Split(fields["bondslaves"], ","), strings.Split(fields["bondopts"], ",")
		seen := map[string]bool{}
		for _, port := range network4.BondPorts {
			if seen[port] || !bootInterface.MatchString(port) {
				return BootNetwork{}, false
			}
			seen[port] = true
		}
		for _, option := range network4.BondOptions {
			if !bootBondOption.MatchString(option) {
				return BootNetwork{}, false
			}
		}
		if !strings.HasPrefix(network4.BondOptions[0], "mode=") {
			return BootNetwork{}, false
		}
	}
	_, vlan := fields["vlanid"]
	_, named := fields["interfacename"]
	if vlan || named {
		id := fields["vlanid"]
		number, err := strconv.Atoi(id)
		if !bootInterface.MatchString(fields["interfacename"]) || !bootVLANID.MatchString(id) || err != nil || number > 4094 {
			return BootNetwork{}, false
		}
		network4.VLANID, network4.Interface = id, network4.Device+"."+id
		if len(network4.Interface) > 15 {
			network4.Interface = "vlan" + id
		}
	}
	return network4, true
}

func (n BootNetwork) Arguments() []string {
	var arguments []string
	if len(n.BondPorts) != 0 {
		arguments = append(arguments, "bond="+n.Device+":"+strings.Join(n.BondPorts, ",")+":"+strings.Join(n.BondOptions, ","))
	}
	if n.VLANID != "" {
		arguments = append(arguments, "vlan="+n.Interface+":"+n.Device)
	}
	return append(arguments, "ip="+strings.Join([]string{n.Address, "", n.Gateway, n.Netmask, n.Hostname, n.Interface, "none"}, ":"), "rd.neednet=1")
}

func dottedMask(text string) (string, bool) {
	parsed, err := netip.ParseAddr(text)
	if err != nil || !parsed.Is4() {
		return "", false
	}
	octets := parsed.As4()
	hosts := ^(uint32(octets[0])<<24 | uint32(octets[1])<<16 | uint32(octets[2])<<8 | uint32(octets[3]))
	return parsed.String(), hosts&(hosts+1) == 0
}
