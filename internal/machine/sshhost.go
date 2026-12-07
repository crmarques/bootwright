package machine

import (
	"net/netip"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/trust"
)

// SSHHost canonicalizes the address and port without DNS resolution. A forwarded port names its own SSH host.
func SSHHost(address string, port int) string {
	host := sshAddress(address)
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + strconv.Itoa(port)
}

func SSHHostKeyQualifier(knownHosts, address string, port int) (infrastructureservices.Qualifier, error) {
	key, err := trust.ParseKnownHostsLine(knownHosts, address, port)
	if err != nil {
		return infrastructureservices.Qualifier{}, err
	}
	qualifier, ok := infrastructureservices.HostKeyQualifier(key.Fingerprint())
	if !ok {
		return infrastructureservices.Qualifier{}, placementFailure("trust.identity", "the known-hosts entry carries no SSH host key whose fingerprint can be read", "")
	}
	return qualifier, nil
}

func DeclaredAddresses(controller api.Object) []string {
	var addresses []string
	for _, declared := range controller.Spec().Get("network", "addresses").Items() {
		if value := declared.Get("address").Text(); value != "" {
			addresses = append(addresses, value)
		}
	}
	return addresses
}

// ReachesController requires port 22 at loopback, localhost or a declared controller address.
func ReachesController(controller api.Object, address string, port int) bool {
	if port != 22 {
		return false
	}
	host := sshAddress(address)
	if parsed, err := netip.ParseAddr(host); host == "localhost" || err == nil && parsed.IsLoopback() {
		return true
	}
	for _, value := range DeclaredAddresses(controller) {
		if sshAddress(value) == host {
			return true
		}
	}
	return false
}

func sshAddress(address string) string {
	if parsed, err := netip.ParseAddr(address); err == nil {
		return parsed.Unmap().String()
	}
	return strings.TrimSuffix(strings.ToLower(address), ".")
}
