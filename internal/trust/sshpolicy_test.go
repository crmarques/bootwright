package trust

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

const (
	fipsPolicy = `Ciphers aes256-gcm@openssh.com,aes256-ctr,aes128-gcm@openssh.com,aes128-ctr
MACs hmac-sha2-256-etm@openssh.com,hmac-sha2-512-etm@openssh.com,hmac-sha2-256,hmac-sha2-512
GSSAPIKeyExchange no
KexAlgorithms ecdh-sha2-nistp256,ecdh-sha2-nistp384,ecdh-sha2-nistp521,diffie-hellman-group-exchange-sha256
PubkeyAcceptedAlgorithms ecdsa-sha2-nistp256,ecdsa-sha2-nistp384,ecdsa-sha2-nistp521,rsa-sha2-256,rsa-sha2-512
CASignatureAlgorithms ecdsa-sha2-nistp256,ecdsa-sha2-nistp384,ecdsa-sha2-nistp521,rsa-sha2-256,rsa-sha2-512
RequiredRSASize 2048
`
	defaultPolicy = `Ciphers aes256-gcm@openssh.com,chacha20-poly1305@openssh.com,aes256-ctr
MACs hmac-sha2-256-etm@openssh.com,hmac-sha2-256
GSSAPIKexAlgorithms gss-curve25519-sha256-,gss-nistp256-sha256-
KexAlgorithms curve25519-sha256,ecdh-sha2-nistp256
PubkeyAcceptedAlgorithms ecdsa-sha2-nistp256,ssh-ed25519,rsa-sha2-256,rsa-sha2-512
RequiredRSASize 2048
`
)

func parsed(t *testing.T, text string) ClientPolicy {
	t.Helper()
	policy, err := ParseClientPolicy(text)
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

// Proves: ACCESS-50.
func TestThePolicyDirectivesReachTheClientInFileOrder(t *testing.T) {
	got := parsed(t, fipsPolicy).Options()
	want := []string{
		"-oCiphers=aes256-gcm@openssh.com,aes256-ctr,aes128-gcm@openssh.com,aes128-ctr",
		"-oMACs=hmac-sha2-256-etm@openssh.com,hmac-sha2-512-etm@openssh.com,hmac-sha2-256,hmac-sha2-512",
		"-oKexAlgorithms=ecdh-sha2-nistp256,ecdh-sha2-nistp384,ecdh-sha2-nistp521,diffie-hellman-group-exchange-sha256",
		"-oPubkeyAcceptedAlgorithms=ecdsa-sha2-nistp256,ecdsa-sha2-nistp384,ecdsa-sha2-nistp521,rsa-sha2-256,rsa-sha2-512",
		"-oCASignatureAlgorithms=ecdsa-sha2-nistp256,ecdsa-sha2-nistp384,ecdsa-sha2-nistp521,rsa-sha2-256,rsa-sha2-512",
		"-oRequiredRSASize=2048",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("options = %q", got)
	}
	// ssh_config(5): the first obtained value wins, an alias included.
	got = parsed(t, "PubkeyAcceptedKeyTypes ssh-ed25519\nPubkeyAcceptedAlgorithms rsa-sha2-512\nHostKeyAlgorithms ssh-ed25519\nRekeyLimit 1G 1h\n").Options()
	if !slices.Equal(got, []string{"-oPubkeyAcceptedAlgorithms=ssh-ed25519", "-oRekeyLimit=1G 1h"}) {
		t.Fatalf("options = %q", got)
	}
	if got := parsed(t, "").Options(); len(got) != 0 {
		t.Fatalf("an absent policy passed %q", got)
	}
}

// Proves: ACCESS-50.
func TestAPolicyLineOtherThanACryptoDirectiveRefuses(t *testing.T) {
	for _, line := range []string{
		"Include /etc/ssh/other.conf", "Match host *", "ProxyCommand /usr/bin/nc %h %p", "IdentityFile /root/.ssh/id",
		"Ciphers aes256-ctr aes128-ctr", "Ciphers", "GSSAPIKeyExchange yes", "Ciphers 'aes256-ctr'",
		strings.Repeat("#", maxPolicyBytes+1),
	} {
		if _, err := ParseClientPolicy("Ciphers aes256-ctr\n" + line + "\n"); err == nil || code(t, err) != "access.crypto-policy-invalid" {
			t.Fatalf("%.40q was accepted: %v", line, err)
		}
	}
}

// Proves: ACCESS-50, ACCESS-S10.
func TestThePinnedKeyKeepsOnlyTheSignaturesThePolicyAdmits(t *testing.T) {
	ecdsa := HostKey{Type: "ecdsa-sha2-nistp256"}
	for _, test := range []struct {
		name, policy string
		key          HostKey
		want         string
	}{
		{"FIPS-like RSA", fipsPolicy, rsaKey(), "rsa-sha2-512,rsa-sha2-256"},
		{"FIPS-like ECDSA", fipsPolicy, ecdsa, "ecdsa-sha2-nistp256"},
		{"DEFAULT-like RSA", defaultPolicy, rsaKey(), "rsa-sha2-512,rsa-sha2-256"},
		{"DEFAULT-like Ed25519", defaultPolicy, key(t, 3), "ssh-ed25519"},
		{"absent RSA", "", rsaKey(), "rsa-sha2-512,rsa-sha2-256"},
		{"absent Ed25519", "", key(t, 3), "ssh-ed25519"},
		{"LEGACY-like RSA", "PubkeyAcceptedAlgorithms rsa-sha2-256,ssh-rsa\n", rsaKey(), "rsa-sha2-256,ssh-rsa"},
		{"explicit host list wins", "HostKeyAlgorithms rsa-sha2-512\nPubkeyAcceptedAlgorithms rsa-sha2-256\n", rsaKey(), "rsa-sha2-512"},
		{"append", "HostKeyAlgorithms +ssh-rsa\n", rsaKey(), "rsa-sha2-512,rsa-sha2-256,ssh-rsa"},
		{"prepend", "HostKeyAlgorithms ^ssh-ed25519\n", rsaKey(), "rsa-sha2-512,rsa-sha2-256"},
		{"remove", "HostKeyAlgorithms -rsa-sha2-512\n", rsaKey(), "rsa-sha2-256"},
		{"pattern", "HostKeyAlgorithms rsa-sha2-*,!rsa-sha2-256\n", rsaKey(), "rsa-sha2-512"},
	} {
		got, err := parsed(t, test.policy).HostKeyAlgorithms(test.key)
		if err != nil || strings.Join(got, ",") != test.want {
			t.Fatalf("%s: %q, %v", test.name, got, err)
		}
	}
}

// Proves: ACCESS-50, ACCESS-S10.
func TestAPolicyThatExcludesThePinnedKeyTypeRefusesNamingIt(t *testing.T) {
	for _, test := range []struct {
		policy string
		key    HostKey
	}{
		{fipsPolicy, key(t, 3)},
		{"HostKeyAlgorithms ssh-ed25519\n", rsaKey()},
		{"HostKeyAlgorithms -rsa-sha2-*\n", rsaKey()},
		{"HostKeyAlgorithms -ssh-ed25519\n", key(t, 3)},
	} {
		_, err := parsed(t, test.policy).HostKeyAlgorithms(test.key)
		if err == nil || code(t, err) != "access.host-key-excluded" || !strings.HasSuffix(diagnostics.Of(err)[0].Message, " "+test.key.Type) {
			t.Fatalf("%s under %q: %v", test.key.Type, test.policy, err)
		}
	}
}

// Proves: ACCESS-50.
func TestThePolicyFileIsReadOnlyWhenOwnedAndProtected(t *testing.T) {
	dir := t.TempDir()
	owner := os.Getuid()
	target := filepath.Join(dir, "openssh.txt")
	if err := os.WriteFile(target, []byte(fipsPolicy), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "openssh.config")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	policy, err := PolicySource{Path: link, Owner: owner}.Read()
	if err != nil || len(policy.Options()) != 6 {
		t.Fatalf("policy through its link: %q, %v", policy.Options(), err)
	}
	if policy, err = (PolicySource{Path: filepath.Join(dir, "absent"), Owner: owner}).Read(); err != nil || len(policy.Options()) != 0 {
		t.Fatalf("absent policy: %v", err)
	}
	dangling := filepath.Join(dir, "dangling")
	if err = os.Symlink(filepath.Join(dir, "gone"), dangling); err != nil {
		t.Fatal(err)
	}
	if _, err = (PolicySource{Path: dangling, Owner: owner}).Read(); err == nil || code(t, err) != "access.crypto-policy-invalid" {
		t.Fatalf("a dangling link read as no policy: %v", err)
	}
	if _, err = (PolicySource{Path: link, Owner: owner + 1}).Read(); err == nil || code(t, err) != "access.crypto-policy-invalid" {
		t.Fatalf("a policy of another owner was read: %v", err)
	}
	if err = os.Chmod(target, 0o664); err != nil {
		t.Fatal(err)
	}
	if _, err = (PolicySource{Path: link, Owner: owner}).Read(); err == nil || code(t, err) != "access.crypto-policy-invalid" {
		t.Fatalf("a group-writable policy was read: %v", err)
	}
	if _, err = (PolicySource{Path: dir, Owner: owner}).Read(); err == nil || code(t, err) != "access.crypto-policy-invalid" {
		t.Fatalf("a directory was read as a policy: %v", err)
	}
}
