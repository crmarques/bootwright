package hostfirewall

import (
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	machineref "github.com/crmarques/bootwright/internal/machine"
)

type HostPort struct {
	Number    int
	Transport string
}

type HostPortRequirement struct {
	Addresses []string
	Machine   string
	Publisher string
	Networks  []string
	Protocols []string
	Ports     []HostPort
	Exposure  machineref.Exposure
	Sources   []string
	Open      machineref.OpenReason
}

type HostPortRequirements func(api.Catalog) ([]HostPortRequirement, error)

func RealizesHostPorts(catalog api.Catalog, machine string) bool {
	return machineref.ManagesFirewall(catalog, machine)
}

func AdmitListenerRestriction(catalog api.Catalog, requirement HostPortRequirement) error {
	if requirement.Exposure != machineref.ExposureAuthBypass && requirement.Exposure != machineref.ExposureHostControl ||
		RealizesHostPorts(catalog, requirement.Machine) {
		return nil
	}
	machine, _ := catalog.Find(api.Machine, requirement.Machine)
	remedy := "set spec.firewall.management: managed on Machine/" + requirement.Machine
	if machineref.Installed(machine) {
		remedy = "enable spec.customizations.security.firewall.enabled: true on MachineInstallProfile/" + api.MachineInstallProfileRef(machine)
		if machine.Spec().Get("firewall", "management").Text() == "external" {
			remedy += " and remove the external firewall selection on Machine/" + requirement.Machine
		}
	}
	ports := make([]string, 0, len(requirement.Ports))
	for _, port := range requirement.Ports {
		ports = append(ports, strconv.Itoa(port.Number)+"/"+port.Transport)
	}
	if requirement.Exposure == machineref.ExposureHostControl {
		remedy += ", or place the emulated BMC on the controller and bind loopback"
	} else {
		remedy += ", or remove spec.images.oauth2_proxy or the mgmt-gateway service from the publishing CephCluster"
	}
	return firewallListenerUnenforceable.Fail("Machine/"+requirement.Machine+" serves "+strings.Join(ports, ", ")+" for "+requirement.Publisher+
		" but its firewall cannot enforce the declared sources",
		remedy)
}
