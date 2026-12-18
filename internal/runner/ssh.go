package runner

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/trust"
)

type SSH struct {
	Address, User string
	Port          int
	Sudo          bool
	HostKey       trust.HostKey
	PrivateKey    func() ([]byte, error)
}

var Untrusted = diagnostics.ErrHostKeyNotTrusted

// Discover stops the handshake at server authentication. No user key,
// password or agent is available to this connection.
func (s SSH) Discover(ctx context.Context) (trust.HostKey, error) {
	return s.discover(ctx, nil)
}

func (s SSH) discover(ctx context.Context, algorithms []string) (trust.HostKey, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	endpoint := net.JoinHostPort(s.Address, strconv.Itoa(s.Port))
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", endpoint)
	if err != nil {
		return trust.HostKey{}, Untrusted
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	var host trust.HostKey
	config := &ssh.ClientConfig{HostKeyAlgorithms: algorithms, HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
		host, _ = trust.ParseAuthorizedKey(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))))
		return Untrusted
	}}
	_, _, _, _ = ssh.NewClientConn(c, endpoint, config)
	if host.Validate() != nil || ctx.Err() != nil {
		return trust.HostKey{}, Untrusted
	}
	return host, nil
}

// The client and Ansible use the same isolated transport. One key, one
// endpoint and no multiplexed connection from another operation.
func (s SSH) files() ([]string, func(), error) {
	return s.keyFiles("")
}

func (s SSH) keyFiles(control string) ([]string, func(), error) {
	if s.HostKey.Validate() != nil {
		return nil, nil, Untrusted
	}
	key, err := s.PrivateKey()
	if err != nil {
		return nil, nil, err
	}
	paths, release, err := Lend(map[string][]byte{"id": key, "hosts": []byte(s.HostKey.Line(s.Address, s.Port))})
	if err != nil {
		return nil, nil, err
	}
	args, err := s.isolation(paths["hosts"], control)
	if err != nil {
		release()
		return nil, nil, err
	}
	return append(args, "-i", paths["id"], "-oBatchMode=yes", "-oPreferredAuthentications=publickey"), release, nil
}

var clientPolicy = trust.SystemPolicy

// -F /dev/null skips the system configuration and with it the crypto-policies
// include, so the policy's directives are passed explicitly (ACCESS-50).
// ConnectionAttempts repeats only a TCP connect; no command is sent twice.
func (s SSH) isolation(knownHosts, control string) ([]string, error) {
	policy, err := clientPolicy.Read()
	if err != nil {
		return nil, err
	}
	algorithms, err := policy.HostKeyAlgorithms(s.HostKey)
	if err != nil {
		return nil, err
	}
	args := append([]string{"-F", "/dev/null"}, policy.Options()...)
	if control == "" {
		args = append(args, "-oControlMaster=no", "-oControlPath=none")
	} else {
		args = append(args, "-oControlMaster=auto", "-oControlPath="+control, "-oControlPersist=15s")
	}
	args = append(args, "-oIdentityAgent=none", "-oIdentitiesOnly=yes",
		"-oClearAllForwardings=yes", "-oForwardAgent=no", "-oForwardX11=no", "-oConnectTimeout=10",
		"-oConnectionAttempts=3", "-oServerAliveInterval=15", "-oServerAliveCountMax=3",
		"-oStrictHostKeyChecking=yes", "-oUpdateHostKeys=no",
		"-oGlobalKnownHostsFile=/dev/null", "-oUserKnownHostsFile="+knownHosts,
		"-oHostKeyAlgorithms="+strings.Join(algorithms, ","))
	return args, nil
}

func (s SSH) Check(ctx context.Context) error {
	args, release, err := s.files()
	if err != nil {
		return err
	}
	defer release()
	args = append(args, "-T", "-p", strconv.Itoa(s.Port), "-l", s.User, "--", s.Address)
	if s.Sudo {
		args = append(args, "sudo", "-n", "--")
	}
	args = append(args, "id", "-u")
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh", args...)
	cmd.Env = []string{"PATH=/usr/bin:/usr/sbin", "LC_ALL=C"}
	var result uidProof
	cmd.Stdout = &result
	if err = nativeexec.Marked(ctx, cmd).Run(); err != nil {
		if ctx.Err() != nil {
			return diagnostics.ErrTimeout
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 && exit.ExitCode() != 255 {
			return errors.Join(diagnostics.ErrAccessNotReady, diagnostics.ErrSSHPrivilege)
		}
		if !matchesHostKey(ctx, s) {
			return Untrusted
		}
		return errors.Join(diagnostics.ErrAccessNotReady, diagnostics.ErrSSHLogin)
	}
	if string(result) != "0\n" {
		return errors.Join(diagnostics.ErrAccessNotReady, diagnostics.ErrSSHPrivilege)
	}
	return nil
}

func matchesHostKey(ctx context.Context, s SSH) bool {
	// A server may offer other algorithms ahead of the pinned key.
	policy, err := clientPolicy.Read()
	if err != nil {
		return false
	}
	algorithms, err := policy.HostKeyAlgorithms(s.HostKey)
	if err != nil {
		return false
	}
	k, err := s.discover(ctx, algorithms)
	return err == nil && k == s.HostKey
}

// Do not retain arbitrary output from a remote machine.
type uidProof []byte

func (u *uidProof) Write(data []byte) (int, error) {
	if len(*u)+len(data) > 2 {
		return 0, errors.New("unexpected identity response")
	}
	*u = append(*u, data...)
	return len(data), nil
}

func (a *Ansible) Remote(ctx context.Context, host SSH, book Book, variables any) ([]byte, error) {
	args, release, err := host.files()
	if err != nil {
		return nil, err
	}
	defer release()
	return a.run(ctx, book, variables, host.inventory(args), nil)
}
func (host SSH) inventory(args []string) map[string]any {
	return map[string]any{
		"ansible_connection": "ssh", "ansible_host": host.Address, "ansible_port": host.Port,
		"ansible_user": host.User, "ansible_become": host.Sudo, "ansible_become_method": "sudo",
		"ansible_become_flags": "-n", "ansible_ssh_args": sshArgs(args),
		"ansible_host_key_checking": true, "ansible_ssh_executable": "/usr/bin/ssh",
	}
}

// Ansible splits ssh_args with shlex. A policy value such as RekeyLimit may
// hold a space, and no argument holds a quote.
func sshArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = arg
		if strings.ContainsAny(arg, " \t") {
			quoted[i] = "'" + arg + "'"
		}
	}
	return strings.Join(quoted, " ")
}
