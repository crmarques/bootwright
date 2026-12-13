package runner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"golang.org/x/crypto/ssh"
)

var EnrollFailed = errors.New("access.enroll-failed")

// Only the public half of the lifecycle key is included in the request.
// An existing account's password never goes into inventory or extra-vars.
func (a *Ansible) Enroll(ctx context.Context, existing, login SSH, password []byte) error {
	if existing.HostKey != login.HostKey || existing.Address != login.Address || existing.Port != login.Port || login.HostKey.Validate() != nil {
		return Untrusted
	}
	key, err := login.PrivateKey()
	if err != nil {
		return InvalidAccess
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return InvalidAccess
	}
	request := map[string]any{"bootwright_enrollment": map[string]any{"user": login.User, "publicKey": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), "sudo": login.Sudo}}
	var inventory map[string]any
	if len(password) > 0 {
		paths, release, err := Lend(map[string][]byte{"password": password, "hosts": []byte(login.HostKey.Line(login.Address, login.Port))})
		if err != nil {
			return err
		}
		defer release()
		args := append(existing.isolation(paths["hosts"]), "-oPreferredAuthentications=password", "-oPubkeyAuthentication=no", "-oNumberOfPasswordPrompts=1")
		inventory = existing.inventory(args)
		inventory["ansible_ssh_password_mechanism"] = "ssh_askpass"
		inventory["ansible_password"] = "{{ lookup('ansible.builtin.file', '" + paths["password"] + "', rstrip=false) }}"
	} else {
		args, release, err := existing.files()
		if err != nil {
			return err
		}
		defer release()
		inventory = existing.inventory(args)
	}
	raw, err := a.run(ctx, "machine/enroll.yml", request, inventory, nil)
	var result struct{ Evidence struct{ UID *int } }
	if err != nil || json.Unmarshal(raw, &result) != nil || result.Evidence.UID == nil || *result.Evidence.UID != 0 {
		return EnrollFailed
	}
	return nil
}
