package substrate

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// LibvirtIdentity salts native identities with the context incarnation.
type LibvirtIdentity struct {
	Context     string
	OwnershipID string
}

func (identity LibvirtIdentity) DomainUUID(machine string) string {
	return derivedUUID("bootwright.substrate.libvirt.domain-v1", identity.Context, identity.OwnershipID, machine)
}

func (identity LibvirtIdentity) PoolUUID(provider string) string {
	return derivedUUID("bootwright.substrate.libvirt.pool-v1", identity.Context, identity.OwnershipID, provider)
}

func (identity LibvirtIdentity) NetworkUUID(provider, attachment string) string {
	return derivedUUID("bootwright.substrate.libvirt.network-v1", identity.Context, identity.OwnershipID, provider, attachment)
}

func (identity LibvirtIdentity) InterfaceMAC(machine, nic string) string {
	return libvirtMAC("bootwright.substrate.libvirt.interface-v1", identity.Context, identity.OwnershipID, machine, nic)
}

func (identity LibvirtIdentity) DataDiskSerial(machine, disk string) string {
	digest := sha256.Sum256([]byte(strings.Join([]string{"bootwright.libvirt.data-disk-v1", identity.Context, identity.OwnershipID, machine, disk}, "\x00")))
	return "bw" + hex.EncodeToString(digest[:9])
}

func (identity LibvirtIdentity) ConnectionUUID(connection string) string {
	return derivedUUID("bootwright.substrate.libvirt.connection-v1", identity.Context, identity.OwnershipID, connection)
}

func (identity LibvirtIdentity) TrunkMAC(provider, bridge string) string {
	return libvirtMAC("bootwright.substrate.libvirt.trunk-v1", identity.Context, identity.OwnershipID, provider, bridge)
}

func libvirtMAC(parts ...string) string {
	digest := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	value := hex.EncodeToString(digest[:3])
	return "52:54:00:" + value[0:2] + ":" + value[2:4] + ":" + value[4:6]
}
