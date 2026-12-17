package providers

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/workspace"
)

func syntheticKeyPair(t *testing.T) (public, private []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPublic, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	return ssh.MarshalAuthorizedKey(sshPublic), pem.EncodeToMemory(block)
}

func keyRoleObject(role api.KeyRole, name, ref string) api.Object {
	o := api.Object{APIVersion: api.APIVersion, Metadata: api.Metadata{Name: name}}
	switch role {
	case api.EnvironmentAccessRole:
		o.Kind, o.Spec = api.Environment, &api.EnvironmentSpec{RemoteMachinesAccessKey: &api.AccessKey{KeyPairRef: ref}}
	case api.MachineAccessRole:
		o.Kind, o.Spec = api.Machine, &api.MachineSpec{Access: &api.MachineAccess{SSH: &api.MachineSSH{KeyPairRef: ref}}}
	case api.NodeLoginRole:
		o.Kind, o.Spec = api.OpenShiftCluster, &api.OpenShiftClusterSpec{Install: api.OpenShiftInstall{NodeSSH: api.OpenShiftNodeSSH{KeyPairRef: ref}}}
	default:
		o.Kind, o.Spec = api.CephCluster, &api.CephClusterSpec{Access: api.CephAccess{SSH: api.CephSSH{KeyPairRef: ref}}}
	}
	return o
}

// Proves: SECRETS-70
func TestSeparateKeysComparesPublicKeyBytes(t *testing.T) {
	public, private := syntheticKeyPair(t)
	otherPublic, otherPrivate := syntheticKeyPair(t)
	roles := []api.KeyRole{api.EnvironmentAccessRole, api.MachineAccessRole, api.NodeLoginRole, api.ClusterSSHRole}
	for _, first := range roles {
		for _, second := range roles {
			for _, tc := range []struct {
				name    string
				a, b    workspace.Version
				refused bool
			}{
				{"same public bytes", sshVersion(public, nil), sshVersion(public, nil), true},
				{"public against private half", sshVersion(public, nil), sshVersion(nil, private), true},
				{"distinct keys", sshVersion(public, nil), sshVersion(otherPublic, nil), false},
				{"distinct private halves", sshVersion(nil, private), sshVersion(nil, otherPrivate), false},
				{"no stored value", sshVersion(public, nil), workspace.Version{}, false},
				{"unreadable key", sshVersion(public, nil), sshVersion([]byte("not a key"), nil), false},
			} {
				objects := []api.Object{keyRoleObject(first, "one", "key-a"), keyRoleObject(second, "two", "key-b")}
				pair := api.SeparatedKeyPairs(objects)
				ring := workspace.Keyring{"key-a": {tc.a}, "key-b": {tc.b}}
				err := SeparateKeys(objects, ring)
				want := tc.refused && len(pair) == 1
				if (err != nil) != want {
					t.Errorf("%s and %s, %s: error = %v, want refusal %v", first, second, tc.name, err, want)
					continue
				}
				if err == nil {
					continue
				}
				text := err.Error()
				if !strings.HasPrefix(text, "secrets.invalid: ") || !strings.Contains(text, string(first)) || !strings.Contains(text, string(second)) || strings.Contains(text, string(public)) {
					t.Errorf("%s and %s: message = %q", first, second, text)
				}
			}
		}
	}
}

func sshVersion(public, private []byte) workspace.Version {
	parts := map[string][]byte{}
	if public != nil {
		parts["ssh-publickey"] = public
	}
	if private != nil {
		parts["ssh-privatekey"] = private
	}
	return workspace.Version{ID: "v1", Type: "sshKeyPair", Parts: parts}
}
