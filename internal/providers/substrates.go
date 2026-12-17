package providers

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// A substrate row holds the pure facts of one MachineProvider backend,
// keyed by Backend().Name. A new backend adds one row.
type substrate struct {
	// mac is the effective address of a guest NIC (PROVIDERS-25).
	mac func(owner, machine string, nic api.MachineNIC) string
	// tools are the client artifacts pinned once per provider.
	tools []string
}

var substrates = func() map[string]substrate {
	rows := map[string]substrate{
		"baremetal": {mac: func(_, _ string, nic api.MachineNIC) string { return nic.MACAddress }},
		"libvirt":   {mac: derivedGuestMAC},
		"vsphere":   {mac: sphereMAC},
		"kubevirt":  {mac: derivedGuestMAC},
	}
	for name, row := range rows {
		row.tools = workspace.SubstrateClients(name)
		rows[name] = row
	}
	return rows
}()

func substrateOf(provider *api.MachineProviderSpec) (string, substrate, error) {
	if provider == nil {
		return "", substrate{}, errors.New("machine provider is unresolved")
	}
	b, err := provider.Backend()
	row, ok := substrates[b.Name]
	if err != nil || !ok {
		return "", substrate{}, errors.New("machine provider selects no known arm")
	}
	return b.Name, row, nil
}

// PROVIDERS-25: derived from the context id, the Machine name and the NIC name.
func derivedMAC(owner, machine, nic string) string {
	sum := sha256.Sum256([]byte(owner + "\x00" + machine + "\x00" + nic))
	return "02:" + strings.ReplaceAll(fmt.Sprintf("% x", sum[:5]), " ", ":")
}

func derivedGuestMAC(owner, machine string, nic api.MachineNIC) string {
	return derivedMAC(owner, machine, nic.Name)
}

// Guests of a provider take the address that the provider derives.
func guestMAC(owner string, provider *api.MachineProviderSpec, machine string, nic api.MachineNIC) (string, error) {
	_, row, err := substrateOf(provider)
	if err != nil {
		return "", err
	}
	return row.mac(owner, machine, nic), nil
}

// substrateToolKeys pins each substrate client once per provider that hosts
// a node of the cluster.
func (p *runtime) substrateToolKeys(keys map[string]bool, spec *api.OpenShiftClusterSpec) {
	for _, node := range spec.Nodes {
		m, ok := p.index["Machine/"+node.MachineRef].Spec.(*api.MachineSpec)
		if !ok || m.Hardware == nil {
			continue
		}
		provider := m.Hardware.ProviderRef
		host, ok := p.index["MachineProvider/"+provider].Spec.(*api.MachineProviderSpec)
		if !ok {
			continue
		}
		if _, row, err := substrateOf(host); err == nil {
			for _, tool := range row.tools {
				keys[tool+"/"+provider] = true
			}
		}
	}
}

// A machineHost is the driver of a MachineProvider whose Machines are guests.
// guest returns nil when the substrate has no driver for that step.
type machineHost interface {
	engine.Driver
	guest(s plan.Step, name string, m *api.MachineSpec, profile *api.MachineInstallProfileSpec) (engine.Driver, error)
	hostNetwork(name string) engine.Driver
}

// machineHost builds the host driver of one provider, or nil when the
// substrate has no host driver or the controller cannot run it.
func (p *runtime) machineHost(local runner.LocalRunner, name string, spec *api.MachineProviderSpec) (machineHost, error) {
	backend, _, err := substrateOf(spec)
	if local == nil || err != nil {
		return nil, nil
	}
	switch backend {
	case "libvirt":
		h, err := p.libvirt(local, name, spec.Libvirt)
		if err != nil {
			return nil, err
		}
		return h, nil
	case "vsphere":
		run, ok := local.(preparingRunner)
		if !ok {
			return nil, nil
		}
		return &sphereHost{runtime: p, run: run, spec: spec.VSphere, name: name, allocated: map[string]*sphereVM{}}, nil
	case "kubevirt":
		h := newVirtHost(local, credentials(p.active, p.op.SecretVersions), p.active.Name, p.active.ID, name, spec, p.b.Objects)
		h.runtime = p
		return h, nil
	}
	return nil, nil
}
