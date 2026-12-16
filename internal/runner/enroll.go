package runner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"golang.org/x/crypto/ssh"

	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
)

var EnrollFailed = errors.New("access.enroll-failed")

type EnrollmentCredentials struct {
	SSHPassword, SudoPassword []byte
}

// Only map known task names to fixed messages. Raw adapter output and
// credentials must never enter a diagnostic, even on authentication failure.
func enrollmentStop(stop *protocol.Stop) error {
	if stop == nil {
		return EnrollFailed
	}
	switch stop.Task {
	case "Check administrator privileges":
		if stop.Kind == "unreachable" {
			return ErrEnrollmentSSH
		}
		return ErrEnrollmentAdmin
	case "Verify the administrator effective UID":
		return ErrEnrollmentUID
	case "Check whether the account already exists":
		return ErrEnrollmentLookup
	case "Verify that the enrollment ran with account administration rights":
		return ErrEnrollmentProof
	case "Create a missing account with its own home", "Resolve the account by its canonical name":
		return ErrEnrollmentAccount
	case "Install the lifecycle key with the verified account identity", "Verify the lifecycle account identity":
		return ErrEnrollmentIdentity
	case "Verify the lifecycle home":
		return ErrEnrollmentHome
	case "Verify the lifecycle SSH directory":
		return ErrEnrollmentDirectory
	case "Preserve lifecycle key restrictions":
		return ErrEnrollmentRestrictions
	case "Verify the lifecycle authorized keys file":
		return ErrEnrollmentKey
	case "Install a checked sudo rule without replacing an existing file":
		return ErrEnrollmentRule
	}
	return EnrollFailed
}

var (
	ErrEnrollmentSSH          = errors.New("enrollment SSH connection failed")
	ErrEnrollmentUID          = errors.New("enrollment administrator UID unverified")
	ErrEnrollmentAdmin        = errors.New("enrollment administrator check failed")
	ErrEnrollmentLookup       = errors.New("enrollment account lookup failed")
	ErrEnrollmentProof        = errors.New("enrollment final privilege check failed")
	ErrEnrollmentAccount      = errors.New("enrollment account setup failed")
	ErrEnrollmentIdentity     = errors.New("enrollment identity check failed")
	ErrEnrollmentHome         = errors.New("enrollment lifecycle home unsafe")
	ErrEnrollmentDirectory    = errors.New("enrollment SSH directory unavailable")
	ErrEnrollmentRestrictions = errors.New("enrollment key already restricted")
	ErrEnrollmentKey          = errors.New("enrollment public key setup failed")
	ErrEnrollmentRule         = errors.New("enrollment sudo rule failed")
)

// Only the public half of the lifecycle key is included in the request.
// An existing account's password never goes into inventory or extra-vars.
func (a *Ansible) Enroll(ctx context.Context, existing, login SSH, credentials EnrollmentCredentials) error {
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
	if len(credentials.SSHPassword) > 0 {
		paths, release, err := Lend(map[string][]byte{"password": credentials.SSHPassword, "hosts": []byte(login.HostKey.Line(login.Address, login.Port))})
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
	// Never depend on a writable administrator home, regardless of the
	// authentication method. Transfers can require staging even with pipelining.
	inventory["ansible_remote_tmp"] = protocol.RemoteTempFor(existing.User)
	if len(credentials.SudoPassword) > 0 {
		if !existing.Sudo {
			return InvalidAccess
		}
		paths, release, err := Lend(map[string][]byte{"sudo": credentials.SudoPassword})
		if err != nil {
			return err
		}
		defer release()
		// A pipelined Python module consumes stdin, so Ansible cannot
		// request a terminal for sudo. Scope staging to this enrollment.
		inventory["ansible_ssh_pipelining"] = false
		inventory["ansible_ssh_use_tty"] = true
		inventory["ansible_become_flags"] = "-H -S"
		inventory["ansible_become_password"] = "{{ lookup('ansible.builtin.file', '" + paths["sudo"] + "', rstrip=false) }}"
	}
	raw, err := a.run(ctx, "machine/enroll.yml", request, inventory, nil)
	if err != nil {
		return err
	}
	var result struct{ Evidence struct{ UID *int } }
	if json.Unmarshal(raw, &result) != nil || result.Evidence.UID == nil || *result.Evidence.UID != 0 {
		return EnrollFailed
	}
	return nil
}
