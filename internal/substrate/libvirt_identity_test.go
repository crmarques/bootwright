package substrate

import "testing"

func TestLibvirtNativeIdentitiesFollowTheContextIncarnation(t *testing.T) {
	t.Parallel()
	first := LibvirtIdentity{Context: "lab", OwnershipID: "ctx-11111111111111111111111111111111"}
	second := LibvirtIdentity{Context: "lab", OwnershipID: "ctx-22222222222222222222222222222222"}
	tests := []struct {
		name string
		read func(LibvirtIdentity) string
	}{
		{"domain", func(identity LibvirtIdentity) string { return identity.DomainUUID("guest") }},
		{"pool", func(identity LibvirtIdentity) string { return identity.PoolUUID("provider") }},
		{"network", func(identity LibvirtIdentity) string {
			return identity.NetworkUUID("provider", "bootwright-lab-guests")
		}},
		{"NIC", func(identity LibvirtIdentity) string { return identity.InterfaceMAC("guest", "eth0") }},
		{"disk", func(identity LibvirtIdentity) string { return identity.DataDiskSerial("guest", "data") }},
		{"connection", func(identity LibvirtIdentity) string { return identity.ConnectionUUID("bootwright-lab-guests") }},
		{"trunk", func(identity LibvirtIdentity) string { return identity.TrunkMAC("provider", "br0") }},
	}
	for _, test := range tests {
		if left, right := test.read(first), test.read(second); left == right || left != test.read(first) {
			t.Errorf("%s identity = %q and %q across distinct owners", test.name, left, right)
		}
	}
}
