package providers

import (
	"bytes"
	"errors"

	"golang.org/x/crypto/ssh"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/workspace"
)

// SeparateKeys compares the public key bytes of every pair of sshKeyPair
// Secrets that SECRETS-9 separates. A Secret with no stored value or no
// readable key is skipped: the install step that uses it refuses it.
func SeparateKeys(objects []api.Object, ring workspace.Keyring) error {
	var problems []error
	public := map[string][]byte{}
	read := func(ref string) []byte {
		if key, ok := public[ref]; ok {
			return key
		}
		key := publicKeyBytes(ring.Current(ref))
		public[ref] = key
		return key
	}
	for _, pair := range api.SeparatedKeyPairs(objects) {
		first, second := read(pair[0].Ref), read(pair[1].Ref)
		if first == nil || second == nil || !bytes.Equal(first, second) {
			continue
		}
		problems = append(problems, errors.New("secrets.invalid: "+pair[1].Field+" of "+pair[1].Describe()+" holds the same SSH key as "+pair[0].Describe()+", and keys in these roles must differ"))
	}
	return errors.Join(problems...)
}

func publicKeyBytes(v workspace.Version) []byte {
	if raw := v.Parts["ssh-publickey"]; len(raw) != 0 {
		if key, _, _, _, err := ssh.ParseAuthorizedKey(raw); err == nil {
			return key.Marshal()
		}
		return nil
	}
	if raw := v.Parts["ssh-privatekey"]; len(raw) != 0 {
		if signer, err := ssh.ParsePrivateKey(raw); err == nil {
			return signer.PublicKey().Marshal()
		}
	}
	return nil
}
