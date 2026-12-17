package v1alpha1

import (
	"errors"
	"fmt"
)

// KeyRole is one place where a Blueprint names an sshKeyPair Secret.
type KeyRole string

const (
	EnvironmentAccessRole KeyRole = "environment-access"
	MachineAccessRole     KeyRole = "machine-access"
	NodeLoginRole         KeyRole = "node-login"
	ClusterSSHRole        KeyRole = "cluster-ssh"
)

// KeyUse is one reference to an sshKeyPair Secret and the role it plays.
type KeyUse struct {
	Role   KeyRole
	Object string
	Field  string
	Ref    string
}

func (u KeyUse) lifecycle() bool {
	return u.Role == EnvironmentAccessRole || u.Role == MachineAccessRole
}

// Describe names the role and the owner without any key material.
func (u KeyUse) Describe() string {
	return fmt.Sprintf("%s (%s key, Secret %s)", u.Object, u.Role, u.Ref)
}

// Separated reports whether SECRETS-9 requires the two uses to hold different
// keys: the Environment key against every Machine key, each lifecycle key
// against every cluster key, and each cluster key against every other
// cluster's. Several Machines may share one key.
func (u KeyUse) Separated(v KeyUse) bool {
	switch {
	case u.Object == v.Object:
		return false
	case u.lifecycle() && v.lifecycle():
		return u.Role != v.Role
	}
	return true
}

// SSHKeyUses lists every sshKeyPair reference in the Blueprint, in object order.
func SSHKeyUses(objects []Object) []KeyUse {
	var uses []KeyUse
	add := func(o Object, role KeyRole, field, ref string) {
		if ref != "" {
			uses = append(uses, KeyUse{Role: role, Object: o.Identity(), Field: field, Ref: ref})
		}
	}
	for _, o := range objects {
		switch s := o.Spec.(type) {
		case *EnvironmentSpec:
			if s.RemoteMachinesAccessKey != nil {
				add(o, EnvironmentAccessRole, "spec.remoteMachinesAccessKey.keyPairRef", s.RemoteMachinesAccessKey.KeyPairRef)
			}
		case *MachineSpec:
			if s.Access != nil && s.Access.SSH != nil {
				add(o, MachineAccessRole, "spec.access.ssh.keyPairRef", s.Access.SSH.KeyPairRef)
			}
		case *OpenShiftClusterSpec:
			add(o, NodeLoginRole, "spec.install.nodeSSH.keyPairRef", s.Install.NodeSSH.KeyPairRef)
		case *CephClusterSpec:
			add(o, ClusterSSHRole, "spec.access.ssh.keyPairRef", s.Access.SSH.KeyPairRef)
		}
	}
	return uses
}

// SeparatedKeyPairs lists each pair of uses that SECRETS-9 separates.
func SeparatedKeyPairs(objects []Object) [][2]KeyUse {
	uses := SSHKeyUses(objects)
	var pairs [][2]KeyUse
	for i, first := range uses {
		for _, second := range uses[i+1:] {
			if first.Separated(second) {
				pairs = append(pairs, [2]KeyUse{first, second})
			}
		}
	}
	return pairs
}

// SECRETS-9 applies even to a Blueprint with no Ceph clusters.
func validateKeyRoles(objects []Object) error {
	var problems []error
	for _, pair := range SeparatedKeyPairs(objects) {
		if pair[0].Ref != pair[1].Ref {
			continue
		}
		problems = append(problems, &ObjectProblem{
			Code:     "secrets.invalid",
			Field:    pair[1].Field,
			Identity: pair[1].Object,
			Cause:    errors.New(pair[1].Field + " names the Secret of " + pair[0].Describe() + ", and keys in these roles must differ"),
		})
	}
	return errors.Join(problems...)
}
