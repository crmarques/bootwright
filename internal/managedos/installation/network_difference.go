package installation

import (
	"errors"
	"regexp"
	"strings"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
)

const maxNetworkDifferences = 16

type (
	NetworkAttribute string
	NetworkObject    string
)

var networkAttributes = []string{
	"present", "type", "state", "mtu", "ipv4.enabled", "ipv4.dhcp", "ipv4.addresses", "ipv6.enabled", "ipv6.dhcp",
	"ipv6.autoconf", "ipv6.addresses", "link-aggregation.mode", "link-aggregation.ports", "link-aggregation.option",
	"vlan.base-iface", "vlan.id", "vlan.protocol", "route", "dns.server", "dns.search",
}

var networkObject = regexp.MustCompile(`^(routes|dns|interface/([A-Za-z0-9_.:@+-]{1,64})(/option/[a-z0-9_-]{1,64})?)$`)

var errNetworkObject = errors.New("network object is outside its closed grammar")

func (NetworkAttribute) Values() []string { return networkAttributes }

func (a *NetworkAttribute) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(a, text, a.Values())
}

func (o *NetworkObject) UnmarshalText(text []byte) error {
	if len(text) != 0 && !networkObject.Match(text) {
		return errNetworkObject
	}
	*o = NetworkObject(text)
	return nil
}

type NetworkDifference struct {
	Attribute NetworkAttribute `json:"attribute"`
	Declared  NetworkValueText `json:"declared"`
	Object    NetworkObject    `json:"object"`
	Observed  NetworkValueText `json:"observed"`
}

func (o NetworkObject) interfaceName() (name, option string, ok bool) {
	matched := networkObject.FindStringSubmatch(string(o))
	if matched == nil || matched[2] == "" {
		return "", "", false
	}
	return matched[2], strings.TrimPrefix(matched[3], "/option/"), true
}

func wellFormedDifferences(differences []NetworkDifference) bool {
	if len(differences) > maxNetworkDifferences {
		return false
	}
	for _, difference := range differences {
		if difference.Attribute == "" || difference.Object == "" || !consistentObject(difference) {
			return false
		}
	}
	return true
}

func consistentObject(difference NetworkDifference) bool {
	_, option, named := difference.Object.interfaceName()
	switch attribute := string(difference.Attribute); {
	case attribute == "route":
		return difference.Object == "routes"
	case strings.HasPrefix(attribute, "dns."):
		return difference.Object == "dns"
	case option != "":
		return attribute == "link-aggregation.option"
	default:
		return named
	}
}

func (r Request) declaresInterface(name string) bool {
	interfaces, _ := r.Network.Document["interfaces"].([]any)
	for _, entry := range interfaces {
		if declared, _ := entry.(map[string]any); declared != nil && declared["name"] == name {
			return true
		}
	}
	return false
}

func (r Request) declaredDifferences(differences []NetworkDifference) bool {
	for _, difference := range differences {
		if name, _, named := difference.Object.interfaceName(); named && !r.declaresInterface(name) {
			return false
		}
	}
	return true
}

func (d NetworkDifference) statement() string {
	if d.Attribute == "route" {
		return routeStatement(d)
	}
	subject, words := "", strings.ReplaceAll(string(d.Attribute), ".", " ")
	if name, option, named := d.Object.interfaceName(); named {
		subject = "interface " + name + " "
		if option != "" {
			words += " " + option
		}
	}
	if d.Attribute == "present" {
		words = "presence"
	}
	return subject + words + " is " + d.Observed.Render() + ", declared " + d.Declared.Render()
}

func routeStatement(d NetworkDifference) string {
	switch {
	case d.Observed.Empty():
		return "route " + d.Declared.Render() + " is not configured"
	case d.Declared.Empty():
		return "route " + d.Observed.Render() + " is configured but not declared"
	}
	return "route is " + d.Observed.Render() + ", declared " + d.Declared.Render()
}
