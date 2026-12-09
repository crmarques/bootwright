package libvirt

import (
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

// HostImplementation and MachineImplementation are the frozen identities of the
// two capabilities this package offers. A plan records one per block, and a
// continuation refuses when the executable no longer offers it.
const (
	HostImplementation    = "substrate-host-libvirt-v1"
	MachineImplementation = "machine-libvirt-v1"
)

// HostKind and MachineKind are the API kinds the two capabilities realize. Two
// implementations claim MachineKind, so a block resolves by both.
const (
	HostKind    = "InfraProvider"
	MachineKind = "Machine"
)

// emulatorImage is the management controller image, pinned by content digest.
// It was resolved from the publisher's latest tag and its runtime is recorded
// in .agents/knowledge/sushy-tools-emulated-bmc.md.
const emulatorImage = "quay.io/metal3-io/sushy-tools@sha256:f760343718e1175343f230ec43496a4f0d850f1d0a3139b92db1e475ac91d11e"

// hypervisorPackages is the closure a libvirt provider host runs: the container
// runtime its emulated BMC runs under and the hypervisor. It is the same set the
// controller stage installs when the host is the controller.
var hypervisorPackages = []string{
	"podman", "libvirt-client", "libvirt-daemon", "libvirt-daemon-driver-network", "libvirt-daemon-driver-qemu",
	"libvirt-daemon-driver-storage-core", "qemu-img", "qemu-kvm-core", "swtpm", "swtpm-tools",
}

// HypervisorPackages is the closure a provider host needs, in canonical order.
func HypervisorPackages() []string { return append([]string(nil), hypervisorPackages...) }

// serviceUnits are the modular libvirt drivers this provider's own resources
// live in: the hypervisor the URI answers on, the network driver that owns a
// managed Network's bridge, and the storage driver that owns the media
// pool. Each is socket-activated by default, which starts autostart networks
// and pools only once something asks the driver for them, so a host that
// restarts carries neither until this block enables them.
var serviceUnits = []string{"virtqemud.service", "virtnetworkd.service", "virtstoraged.service"}

// ServiceUnits are the driver daemons a provider host runs, in canonical order.
func ServiceUnits() []string { return append([]string(nil), serviceUnits...) }

// domainOff is the one state libvirt reports for a domain that holds nothing.
// Every other state, including paused and suspended, still holds the memory
// and disks a removal would delete.
const domainOff = "shut off"

const (
	HostRequestVersion    = "substrate-host-libvirt-v1"
	MachineRequestVersion = "machine-libvirt-v1"
)

// HostBlockID and MachineBlockID name the blocks each capability contributes.
// A consumer states requirements by API object, never by these identities.
func HostBlockID(provider string) string {
	return reconciliation.BlockIdentity("substrate-host-", provider)
}

func MachineBlockID(machine string) string { return reconciliation.BlockIdentity("machine-", machine) }

// The digests bind frozen plans to exact native behavior.
func HostContentDigest() string {
	return reconciliation.ContentDigestOf("bootwright.substrate.libvirt.host-v1", HostImplementation, HostRequestVersion,
		strings.Join(hypervisorPackages, ","), substrate.ImagePrefix, substrate.Prefix, strings.Join(serviceUnits, ","), "provider-and-machine-bridge-use-v1", "vlan-refusal-v1", "nm-trunk-legs-v1", "routing-table-v1", "nm-unfrozen-connections-v1", "routing-ruleset-file-v1", "nm-carrier-policy-v1", "/etc/NetworkManager/conf.d", "context-pool-and-connection-ownership-v1", "nm-connection-shape-drift-v1", "nm-pending-redefinition-v1")
}

const exactDiskSizePolicy = "exact-whole-gib-disk-size-v1"

func MachineContentDigest() string {
	return reconciliation.ContentDigestOf("bootwright.substrate.libvirt.machine-v1", MachineImplementation, MachineRequestVersion,
		emulatorImage, substrate.ImagePrefix, substrate.Prefix, "data-media-ssd-scsi-v1", "shared-bmc-claim", "attached-disk-evidence-v1",
		substrate.RedfishMediaPolicy, "typed-domain-definition-evidence-v1", exactDiskSizePolicy, "context-disk-custody-v1", "emulator-socket-order-and-restart")
}

func EmulatorImage() string { return emulatorImage }
