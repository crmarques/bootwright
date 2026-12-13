package providers

import (
	"errors"
	"net"
	"os"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

type controllerIdentity struct {
	uuid      string
	addresses []string
}

var controllerTarget = diagnostics.ErrControllerTarget

func localIdentity() (controllerIdentity, error) {
	var host controllerIdentity
	data, err := os.ReadFile("/sys/class/dmi/id/product_uuid")
	if err == nil {
		host.uuid = strings.ToLower(strings.TrimSpace(string(data)))
	}
	links, err := net.Interfaces()
	if err != nil {
		return host, errors.New("safety.unknown-state")
	}
	for _, link := range links {
		if len(link.HardwareAddr) == 6 {
			host.addresses = append(host.addresses, link.HardwareAddr.String())
		}
	}
	if len(host.addresses) == 0 {
		return host, errors.New("safety.unknown-state")
	}
	return host, nil
}

func (h controllerIdentity) exclude(uuid string, addresses []string) error {
	if uuid != "" && strings.EqualFold(h.uuid, uuid) {
		return controllerTarget
	}
	for _, addr := range addresses {
		for _, local := range h.addresses {
			if strings.EqualFold(addr, local) {
				return controllerTarget
			}
		}
	}
	if len(h.addresses) == 0 || uuid != "" && !systemUUID.MatchString(h.uuid) {
		return errors.New("safety.unknown-state")
	}
	return nil
}

func excludeGuest(nics []api.MachineNIC, address func(api.MachineNIC) string) error {
	if len(nics) == 0 {
		return nil
	}
	self, err := localIdentity()
	if err != nil {
		return err
	}
	addresses := make([]string, len(nics))
	for i, nic := range nics {
		addresses[i] = address(nic)
	}
	return self.exclude("", addresses)
}
