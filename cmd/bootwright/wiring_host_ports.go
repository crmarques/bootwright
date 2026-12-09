package main

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/containercluster/vipprobe"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
	"github.com/crmarques/bootwright/internal/storage/preflight"
)

const (
	hostPortCheck    = "host-port"
	hostPortRealized = "realized"
	hostPortManual   = "manual"
)

func hostPortRequirements(catalog api.Catalog) ([]hostfirewall.HostPortRequirement, error) {
	published, err := ceph.HostPortRequirements(catalog)
	if err != nil {
		return nil, err
	}
	requirements := make([]hostfirewall.HostPortRequirement, 0, len(published))
	for _, requirement := range published {
		ports := make([]hostfirewall.HostPort, 0, len(requirement.Ports))
		for _, port := range requirement.Ports {
			ports = append(ports, hostfirewall.HostPort{Number: port.Number, Transport: port.Transport})
		}
		requirements = append(requirements, hostfirewall.HostPortRequirement{Machine: requirement.Machine, Publisher: requirement.Publisher, Networks: slices.Clone(requirement.Networks), Protocols: slices.Clone(requirement.Protocols), Ports: ports,
			Exposure: requirement.Exposure, Sources: slices.Clone(requirement.Sources), Open: requirement.Open})
	}
	services, err := serviceHostPorts(catalog)
	if err != nil {
		return nil, err
	}
	return append(requirements, services...), nil
}

func preflightHostPorts(catalog api.Catalog) ([]preflight.HostPortRequirement, error) {
	published, err := ceph.HostPortRequirements(catalog)
	if err != nil {
		return nil, err
	}
	requirements := make([]preflight.HostPortRequirement, 0, len(published))
	for _, requirement := range published {
		if requirement.Exposure == machineref.ExposureAuthBypass {
			continue
		}
		ports := make([]preflight.HostPort, 0, len(requirement.Ports))
		for _, port := range requirement.Ports {
			ports = append(ports, preflight.HostPort{Number: port.Number, Transport: port.Transport})
		}
		requirements = append(requirements, preflight.HostPortRequirement{Machine: requirement.Machine, Publisher: requirement.Publisher, Networks: slices.Clone(requirement.Networks), Protocols: slices.Clone(requirement.Protocols), Ports: ports})
	}
	return requirements, nil
}

func hostPortChecks(catalog api.Catalog, requirements hostfirewall.HostPortRequirements) ([]lifecycle.PlanCheck, error) {
	if requirements == nil {
		return nil, nil
	}
	found, err := requirements(catalog)
	if err != nil {
		return nil, err
	}
	rows := make([]lifecycle.PlanCheck, 0, len(found))
	for _, requirement := range found {
		machine := "Machine/" + requirement.Machine
		admits := hostPortAdmission(requirement)
		if err := hostfirewall.AdmitListenerRestriction(catalog, requirement); err != nil {
			return nil, err
		}
		if requirement.Exposure == machineref.ExposureAuthBypass || requirement.Exposure == machineref.ExposureHostControl {
			rows = append(rows, lifecycle.PlanCheck{ID: hostPortCheck, Status: hostPortRealized,
				Summary: machine + " restricts " + admits + " for " + requirement.Publisher + " to " + strings.Join(requirement.Sources, ", ")})
			continue
		}
		networks := hostPortInterface(requirement.Networks)
		if len(requirement.Addresses) != 0 {
			networks = "the interface holding " + strings.Join(requirement.Addresses, ", ")
		}
		summary := machine + " admits " + admits + " on " + networks + " for " + requirement.Publisher
		if hostfirewall.RealizesHostPorts(catalog, requirement.Machine) {
			realization := ": realized by the managed OS before the clusters stage"
			if len(requirement.Addresses) != 0 {
				realization = ": realized by the host firewall before its consumers"
			}
			rows = append(rows, lifecycle.PlanCheck{ID: hostPortCheck, Status: hostPortRealized, Summary: summary + realization})
			continue
		}
		remedy := "permit " + admits + " in the firewalld zone of " + networks + " of " + machine
		if profile, installed := installedProfile(catalog, requirement.Machine); installed {
			remedy += ", or set spec.customizations.security.firewall.enabled: true on MachineInstallProfile/" + profile + " so the managed OS realizes it"
		}
		rows = append(rows, lifecycle.PlanCheck{ID: hostPortCheck, Status: hostPortManual, Summary: summary + ": the host's own firewall policy must admit it", Remedy: remedy})
	}
	return rows, nil
}

func hostPortAdmission(requirement hostfirewall.HostPortRequirement) string {
	var admitted []string
	for _, port := range requirement.Ports {
		admitted = append(admitted, strconv.Itoa(port.Number)+"/"+port.Transport)
	}
	if len(requirement.Protocols) != 0 {
		admitted = append(admitted, "IP protocol "+strings.Join(requirement.Protocols, ", "))
	}
	return strings.Join(admitted, ", ")
}

func installedProfile(catalog api.Catalog, machine string) (string, bool) {
	for _, object := range installation.InstalledMachines(catalog) {
		if object.Name() == machine {
			return api.MachineInstallProfileRef(object), true
		}
	}
	return "", false
}

func hostPortInterface(networks []string) string {
	if len(networks) == 0 {
		return "no interface"
	}
	named := "the interface whose network holds " + strings.TrimSuffix(strings.TrimSuffix(networks[0], "/32"), "/128")
	if len(networks) > 1 {
		named += ", else the interface on " + strings.Join(networks[1:], ", ")
	}
	return named
}

type cephSignOnFirewallProofs struct {
	hostfirewall.ListenerProofs
	probe vipprobe.Probe
}

func (p cephSignOnFirewallProofs) DeclinesDashboard(ctx context.Context, target string) bool {
	address, err := netip.ParseAddr(target)
	if err != nil || p.probe == nil {
		return false
	}
	answer, _, err := p.probe.Reach(ctx, address, []int{cephcluster.DashboardListenerPort})
	return err == nil && answer == vipprobe.Silent
}
