package runner

import (
	"bytes"
	"crypto/ed25519"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/trust"
)

func fixtureHost(t *testing.T) SSH {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	host, err := trust.ParseAuthorizedKey(string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(key))))
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	return SSH{Address: "192.0.2.10", Port: 22, User: "lifecycle", HostKey: host,
		PrivateKey: func() ([]byte, error) { return pem.EncodeToMemory(block), nil }}
}

func withPolicy(t *testing.T, text string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "openssh.config")
	if text != "" {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	saved := clientPolicy
	clientPolicy = trust.PolicySource{Path: path, Owner: os.Getuid()}
	t.Cleanup(func() { clientPolicy = saved })
}

// sshLent drops the per-call paths of the lent key and known-hosts entry.
func sshLent(args []string) []string {
	out := slices.Clone(args)
	for i, arg := range out {
		if strings.HasPrefix(arg, "-oUserKnownHostsFile=/dev/shm/bootwright-") {
			out[i] = "-oUserKnownHostsFile=HOSTS"
		}
		if i > 0 && out[i-1] == "-i" && strings.HasPrefix(arg, "/dev/shm/bootwright-") {
			out[i] = "ID"
		}
	}
	return out
}

const policyFIPS = `Ciphers aes256-gcm@openssh.com,aes256-ctr
MACs hmac-sha2-256-etm@openssh.com,hmac-sha2-256
GSSAPIKeyExchange no
KexAlgorithms ecdh-sha2-nistp256,ecdh-sha2-nistp384
PubkeyAcceptedAlgorithms ecdsa-sha2-nistp256,rsa-sha2-256,rsa-sha2-512
RequiredRSASize 2048
`

const policyDefault = `Ciphers aes256-gcm@openssh.com,chacha20-poly1305@openssh.com
KexAlgorithms curve25519-sha256,ecdh-sha2-nistp256
PubkeyAcceptedAlgorithms ssh-ed25519,rsa-sha2-256,rsa-sha2-512
RequiredRSASize 2048
`

func isolated(policy ...string) []string {
	return append(append([]string{"-F", "/dev/null"}, policy...),
		"-oControlMaster=no", "-oControlPath=none", "-oIdentityAgent=none", "-oIdentitiesOnly=yes",
		"-oClearAllForwardings=yes", "-oForwardAgent=no", "-oForwardX11=no", "-oConnectTimeout=10",
		"-oConnectionAttempts=3", "-oServerAliveInterval=15", "-oServerAliveCountMax=3",
		"-oStrictHostKeyChecking=yes", "-oUpdateHostKeys=no",
		"-oGlobalKnownHostsFile=/dev/null", "-oUserKnownHostsFile=HOSTS",
		"-oHostKeyAlgorithms=ssh-ed25519",
		"-i", "ID", "-oBatchMode=yes", "-oPreferredAuthentications=publickey")
}

// Proves: ACCESS-50, ACCESS-51.
func TestEveryClientConnectionCarriesTheControllerCryptoPolicy(t *testing.T) {
	host := fixtureHost(t)
	for _, test := range []struct {
		name, policy string
		want         []string
	}{
		{"DEFAULT-like", policyDefault, isolated(
			"-oCiphers=aes256-gcm@openssh.com,chacha20-poly1305@openssh.com",
			"-oKexAlgorithms=curve25519-sha256,ecdh-sha2-nistp256",
			"-oPubkeyAcceptedAlgorithms=ssh-ed25519,rsa-sha2-256,rsa-sha2-512",
			"-oRequiredRSASize=2048")},
		{"absent", "", isolated()},
	} {
		withPolicy(t, test.policy)
		args, release, err := host.files()
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		release()
		if got := sshLent(args); !slices.Equal(got, test.want) {
			t.Fatalf("%s argv:\n%q\nwant\n%q", test.name, got, test.want)
		}
		inventory := host.inventory(args)
		if inventory["ansible_ssh_args"] != strings.Join(args, " ") {
			t.Fatalf("%s: Ansible receives other arguments: %v", test.name, inventory["ansible_ssh_args"])
		}
		for name := range inventory {
			if strings.Contains(name, "retries") {
				t.Fatalf("%s: Ansible SSH retries resend a module: %s", test.name, name)
			}
		}
	}
}

// Proves: ACCESS-51.
func TestAnsibleSSHRetriesStayOff(t *testing.T) {
	config, err := os.ReadFile("../../ansible/ansible.cfg")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(config), "\n") {
		if name, _, _ := strings.Cut(strings.TrimSpace(line), "="); strings.TrimSpace(name) == "retries" || strings.TrimSpace(name) == "reconnection_retries" {
			t.Fatalf("ansible.cfg sets %q; an SSH retry resends a non-idempotent module", line)
		}
	}
}

// Proves: ACCESS-50, ACCESS-S10.
func TestAPolicyThatExcludesThePinnedKeyRefusesBeforeAnyConnection(t *testing.T) {
	host := fixtureHost(t)
	withPolicy(t, policyFIPS)
	_, _, err := host.files()
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "access.host-key-excluded" || !strings.Contains(reported[0].Message, "ssh-ed25519") {
		t.Fatalf("FIPS-like policy with an Ed25519 pin: %v", err)
	}
	withPolicy(t, policyFIPS+"ProxyCommand /usr/bin/false\n")
	if _, _, err = host.files(); len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != "access.crypto-policy-invalid" {
		t.Fatalf("a policy with a non-crypto directive: %v", err)
	}
}

func TestAPolicyValueWithASpaceStaysOneAnsibleArgument(t *testing.T) {
	if got := sshArgs([]string{"-F", "/dev/null", "-oRekeyLimit=1G 1h"}); got != "-F /dev/null '-oRekeyLimit=1G 1h'" {
		t.Fatalf("ssh_args = %s", got)
	}
}
