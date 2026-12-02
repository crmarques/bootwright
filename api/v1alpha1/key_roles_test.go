package v1alpha1

import "testing"

// The role table is symmetric, names only its own roles, keeps every host key
// distinct and lets Machine access keys share one key.
func TestKeyRoleTableIsSymmetric(t *testing.T) {
	for first, others := range distinctKeyRoles {
		for _, second := range others {
			if !KeyRolesDiffer(second, first) {
				t.Errorf("%s must differ from %s, but not the reverse", first, second)
			}
		}
	}
	for _, role := range KeyRoles() {
		if _, listed := distinctKeyRoles[role]; !listed {
			t.Errorf("role %s has no row", role)
		}
		if !KeyRolesDiffer(HostKeyRole, role) {
			t.Errorf("a host key may equal a %s key", role)
		}
	}
	if len(distinctKeyRoles) != len(KeyRoles()) || KeyRolesDiffer(MachineAccessKeyRole, MachineAccessKeyRole) || KeyRolesDiffer(NodeLoginKeyRole, FleetKeyRole) {
		t.Fatal("the role table admits or refuses the wrong pairs")
	}
}
