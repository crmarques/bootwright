package v1alpha1

type KeyRole string

const (
	FleetKeyRole         KeyRole = "fleet"
	MachineAccessKeyRole KeyRole = "machine-access"
	HostKeyRole          KeyRole = "host-key"
	ClusterSSHKeyRole    KeyRole = "cluster-ssh"
	NodeLoginKeyRole     KeyRole = "node-login"
)

var distinctKeyRoles = map[KeyRole][]KeyRole{
	HostKeyRole:          {FleetKeyRole, MachineAccessKeyRole, HostKeyRole, ClusterSSHKeyRole, NodeLoginKeyRole},
	FleetKeyRole:         {HostKeyRole, MachineAccessKeyRole, ClusterSSHKeyRole},
	MachineAccessKeyRole: {HostKeyRole, FleetKeyRole, ClusterSSHKeyRole},
	ClusterSSHKeyRole:    {HostKeyRole, FleetKeyRole, MachineAccessKeyRole, ClusterSSHKeyRole},
	NodeLoginKeyRole:     {HostKeyRole},
}

func KeyRoles() []KeyRole {
	return []KeyRole{FleetKeyRole, MachineAccessKeyRole, HostKeyRole, ClusterSSHKeyRole, NodeLoginKeyRole}
}

func KeyRolesDiffer(first, second KeyRole) bool {
	for _, role := range distinctKeyRoles[first] {
		if role == second {
			return true
		}
	}
	return false
}
