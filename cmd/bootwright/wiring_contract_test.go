//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/hardware"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
	"github.com/crmarques/bootwright/internal/substrate/registeredpower"
)

type plantedMissingRegisteredPower struct {
	libvirt.MachineCapability
	RegisteredMachine struct{}
}

type plantedClaimRegisteredPower struct{ hardware.Capability }

func (plantedClaimRegisteredPower) RegisteredMachine(lifecycle.BlockEvidence) (registeredpower.RegisteredMachine, machine.HardwareIdentity, bool, error) {
	return registeredpower.RegisteredMachine{}, machine.HardwareIdentity{}, false, nil
}

type plantedRootReset struct{ baremetal.MachineCapability }

func (plantedRootReset) RootResetSecrets(reconciliation.Block) ([]string, error) { return nil, nil }
func (plantedRootReset) RootResetRefusal(reconciliation.Block) string            { return "" }
func (plantedRootReset) ResetRootDisk(context.Context, lifecycle.RootReset) (reconciliation.Outcome, reconciliation.EffectState, error) {
	return "", "", nil
}

func (plantedRootReset) ObserveRootDisk(context.Context, lifecycle.RootReset) (reconciliation.EffectState, error) {
	return "", nil
}

type plantedClaimPower struct{ hardware.Capability }

func (plantedClaimPower) StartPowerSecrets(reconciliation.Block) ([]string, error) { return nil, nil }
func (plantedClaimPower) StartPower(context.Context, lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{}, nil
}

func (p plantedClaimPower) Contract() capability.Contract {
	contract := p.Capability.Contract()
	contract.Faces = append(slices.Clone(contract.Faces), capability.StartPower)
	return contract
}

// plantedFirewallReset gives the host firewall, which realizes no Machine, a full root reset.
type plantedFirewallReset struct{ hostfirewall.Capability }

func (plantedFirewallReset) RootResetSecrets(reconciliation.Block) ([]string, error) { return nil, nil }
func (plantedFirewallReset) RootResetRefusal(reconciliation.Block) string            { return "" }
func (plantedFirewallReset) ResetRootDisk(context.Context, lifecycle.RootReset) (reconciliation.Outcome, reconciliation.EffectState, error) {
	return "", "", nil
}

func (plantedFirewallReset) ObserveRootDisk(context.Context, lifecycle.RootReset) (reconciliation.EffectState, error) {
	return "", nil
}

func (p plantedFirewallReset) Contract() capability.Contract {
	contract := p.Capability.Contract()
	contract.Faces = append(slices.Clone(contract.Faces), capability.RootReset)
	contract.RootReset = capability.Identity{Implementation: "planted-reset", ContentDigest: "d"}
	return contract
}

// plantedFirewallConstant changes one constant of the host firewall's record.
type plantedFirewallConstant struct {
	hostfirewall.Capability
	edit func(*capability.Contract)
}

func (p plantedFirewallConstant) Contract() capability.Contract {
	contract := p.Capability.Contract()
	p.edit(&contract)
	return contract
}

type plantedCarriedKind struct{ libvirt.HostCapability }

func (p plantedCarriedKind) Contract() capability.Contract {
	contract := p.HostCapability.Contract()
	contract.Carried = append(slices.Clone(contract.Carried), "NotAKind")
	return contract
}

func firewallConstant(edit func(*capability.Contract)) func(lifecycle.Capability) lifecycle.Capability {
	return func(bound lifecycle.Capability) lifecycle.Capability {
		return plantedFirewallConstant{bound.(hostfirewall.Capability), edit}
	}
}

// plantedInto replaces the capability of one binding of the production composition.
func plantedInto(t *testing.T, implementation string, plant func(lifecycle.Capability) lifecycle.Capability) capabilityResolver {
	t.Helper()
	resolver := slices.Clone(buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}))
	index := slices.IndexFunc(resolver, func(bound boundCapability) bool { return bound.implementation == implementation })
	if index < 0 {
		t.Fatalf("no binding %s", implementation)
	}
	resolver[index].capability = plant(resolver[index].capability)
	return resolver
}

// TestEveryBindingAgreesWithItsContract holds the production composition to
// the guard, and fails each planted disagreement of role, faces and methods.
func TestEveryBindingAgreesWithItsContract(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	if err := resolver.Agree(); err != nil {
		t.Fatalf("the composition disagrees with its contracts: %v", err)
	}
	for _, bound := range resolver {
		if !capability.KnownRole(bound.capability.Contract().Role) {
			t.Errorf("%s/%s declares no known role", bound.kind, bound.implementation)
		}
	}
	for name, test := range map[string]struct {
		implementation string
		plant          func(lifecycle.Capability) lifecycle.Capability
		want           string
	}{
		"a realizing arm with no registered power": {libvirt.MachineImplementation, func(bound lifecycle.Capability) lifecycle.Capability {
			return plantedMissingRegisteredPower{MachineCapability: bound.(libvirt.MachineCapability)}
		}, "offers registered Machine power exactly when its role realizes a Machine"},
		"a claim with registered power": {hardware.Implementation, func(bound lifecycle.Capability) lifecycle.Capability {
			return plantedClaimRegisteredPower{bound.(hardware.Capability)}
		}, "offers registered Machine power exactly when its role realizes a Machine"},
		"an unnamed root reset": {baremetal.Implementation, func(bound lifecycle.Capability) lifecycle.Capability {
			return plantedRootReset{bound.(baremetal.MachineCapability)}
		}, "has the RootDiskReset methods exactly when its contract names the root-reset face"},
		"a claims-machine binding with a power face": {hardware.Implementation, func(bound lifecycle.Capability) lifecycle.Capability {
			return plantedClaimPower{bound.(hardware.Capability)}
		}, "reads machine power exactly when its role realizes a Machine"},
		"a root reset outside a realizing role": {hostfirewall.FirewallImplementation, func(bound lifecycle.Capability) lifecycle.Capability {
			return plantedFirewallReset{bound.(hostfirewall.Capability)}
		}, "deletes, releases or resets no Machine it does not realize"},
		"an empty entry power": {hostfirewall.FirewallImplementation, firewallConstant(func(c *capability.Contract) { c.EntryPower = "" }), "declares no known entry power"},
		"a carried kind the API lacks": {libvirt.HostImplementation, func(bound lifecycle.Capability) lifecycle.Capability {
			return plantedCarriedKind{bound.(libvirt.HostCapability)}
		}, "carries a kind the API does not define"},
		"a removal decided at run without its records": {hostfirewall.FirewallImplementation, firewallConstant(func(c *capability.Contract) { c.DecidedAtRun = true }), "decides its removal at run only through the RecordedRemoval methods"},
		"quiescence probed outside a realizing role":   {hostfirewall.FirewallImplementation, firewallConstant(func(c *capability.Contract) { c.ProbesQuiescence = true }), "probes quiescence only for a Machine it realizes"},
	} {
		err := plantedInto(t, test.implementation, test.plant).Agree()
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Code != "engine.wiring-missing" || !strings.Contains(reported[0].Message, test.implementation) || !strings.Contains(reported[0].Message, test.want) {
			t.Errorf("%s: the guard reported %v (%v)", name, reported, err)
		}
	}
}

// bindingRoles pins each implementation's lifecycle role; the criteria are
// stated in specs/state-reconciliation.md, Capability contract.
var bindingRoles = map[string]capability.Role{
	"machine-libvirt-v1": capability.RealizesMachine, "machine-vsphere-v1": capability.RealizesMachine,
	"machine-baremetal-v1": capability.RealizesMachine, "machine-kubevirt-v1": capability.RealizesMachine,
	"machine-hardware-v1": capability.ClaimsMachine,
	"physical-erase-v1":   capability.PreparesHost, "os-install-anaconda-v1": capability.PreparesHost, "os-provided-update-v1": capability.PreparesHost,
	"os-provided-hostname-v1": capability.PreparesHost, "os-provided-registration-v1": capability.PreparesHost, "os-provided-time-v1": capability.PreparesHost, "os-host-selinux-v1": capability.PreparesHost,
	"os-host-firewall-v1": capability.PreparesHost, "machine-enrollment-v1": capability.PreparesHost, "os-disk-discovery-v1": capability.PreparesHost,
	"storage-ceph-host-v1": capability.RunsOnHost, "storage-ceph-physical-retirement-v1": capability.RunsOnHost, "proxy-squid-v1": capability.RunsOnHost,
	"dns-server-dnsmasq-v1": capability.RunsOnHost, "ntp-server-chrony-v1": capability.RunsOnHost, "registry-distribution-v1": capability.RunsOnHost,
	"artifact-server-nginx-v1": capability.RunsOnHost, "mirror-files-v1": capability.RunsOnHost, "mirror-images-v1": capability.RunsOnHost,
	"mirror-release-v1": capability.RunsOnHost, "os-package-tree-v1": capability.RunsOnHost,
	"cluster-network-v1": capability.Cluster, "addon-instance-v1": capability.Cluster, "cluster-media-agent-v1": capability.Cluster,
	"cluster-install-agent-v1": capability.Cluster, "storage-ceph-core-v1": capability.Cluster, "ceph-export-v1": capability.Cluster,
	"storage-ceph-smb-v1": capability.Cluster, "storage-ceph-signon-v1": capability.Cluster, "storage-ceph-replication-v1": capability.Cluster,
	"controller-prerequisites": capability.Service, "substrate-host-kubevirt-v1": capability.Service,
	"storage-ceph-image-v1":     capability.Service,
	"substrate-host-libvirt-v1": capability.InputCarrier,
}

func misroled(resolver capabilityResolver) []string {
	var wrong []string
	for _, bound := range resolver {
		if role, pinned := bindingRoles[bound.implementation]; !pinned || bound.capability.Contract().Role != role {
			wrong = append(wrong, bound.kind+"/"+bound.implementation)
		}
	}
	return wrong
}

// TestEveryBindingHoldsItsPinnedRole fails a binding whose role moves from the
// pinned table, or a new binding the table does not name.
func TestEveryBindingHoldsItsPinnedRole(t *testing.T) {
	t.Parallel()
	if wrong := misroled(buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})); len(wrong) != 0 {
		t.Fatalf("bindings off their pinned role: %v", wrong)
	}
	planted := plantedInto(t, hardware.Implementation, func(bound lifecycle.Capability) lifecycle.Capability {
		return plantedHardwareRole{bound.(hardware.Capability)}
	})
	if wrong := misroled(planted); !slices.Equal(wrong, []string{"Machine/" + hardware.Implementation}) {
		t.Fatalf("hardware declared a service is reported as %v", wrong)
	}
}

type plantedHardwareRole struct{ hardware.Capability }

func (p plantedHardwareRole) Contract() capability.Contract {
	contract := p.Capability.Contract()
	contract.Role = capability.Service
	return contract
}
