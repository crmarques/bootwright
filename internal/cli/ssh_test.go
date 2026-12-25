package cli

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// sshServer starts the real one as this account, on a port of this host. It gives the port, and the public host key.
func sshServer(t *testing.T, folder string) (port int, hostKey string) {
	t.Helper()
	const sshd = "/usr/sbin/sshd"
	if _, err := os.Stat(sshd); err != nil || os.Geteuid() == 0 {
		t.Skip("needs sshd and a normal account")
	}
	for _, name := range []string{"host", "other", "login"} {
		out, err := exec.Command("/usr/bin/ssh-keygen", "-q", "-t", "ecdsa", "-N", "", "-C", "", "-f", folder+"/"+name).CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	port = listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	write(t, folder+"/sshd_config", fmt.Sprintf("ListenAddress 127.0.0.1:%d\nHostKey %s/host\nAuthorizedKeysFile %s/login.pub\nStrictModes no\nUsePAM no\nPidFile none\n",
		port, folder, folder), 0o600)
	server := exec.Command(sshd, "-D", "-e", "-f", folder+"/sshd_config")
	server.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	says, err := server.StderrPipe()
	ok(t, err)
	ok(t, server.Start())
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	_, err = bufio.NewReader(says).ReadString('\n') // now it listens
	ok(t, err)
	return port, publicKey(t, folder+"/host.pub")
}

func publicKey(t *testing.T, file string) string {
	t.Helper()
	text, err := os.ReadFile(file)
	ok(t, err)
	return strings.TrimSpace(string(text))
}

// Proves: TRUST-36, TRUST-37, TRUST-60, CONTROLLER-82, SECRETS-46
func TestALoginOnAMachine(t *testing.T) {
	b := newBench(t)
	keys := t.TempDir()
	port, hostKey := sshServer(t, keys)
	account, err := user.Current()
	ok(t, err)
	declare := func(hostKey string) {
		write(t, b.repo+"/input-files/machines/remote.yaml", fmt.Sprintf(`apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: remote

spec:
  os:
    provided: {}

  access:
    ssh:
      user: %s
      port: %d
      keyPairRef: login
      hostKey: %s

  network:
    contacts:
      - name: ssh
        address: 127.0.0.1
`, account.Username, port, hostKey), 0o644)
	}
	declare(hostKey)
	b.commit()
	c := b.context()
	private, err := os.ReadFile(keys + "/login")
	ok(t, err)
	b.in(string(private))
	b.want("secret set --name login --part ssh-privatekey --yes", 0)

	run := func(in string, args ...string) (int, string, string) {
		cmd := b.process(append([]string{"ssh", "--name", "remote", "--"}, args...)...)
		var out, complaint bytes.Buffer
		cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(in), &out, &complaint
		_ = cmd.Run()
		return cmd.ProcessState.ExitCode(), out.String(), complaint.String()
	}
	if code, out, complaint := run("typed", "cat; echo to-err >&2; exit 7"); code != 7 || out != "typed" || complaint != "to-err\n" {
		t.Errorf("%d %q %q", code, out, complaint)
	}

	// While the login lasts, no folder has the private key.
	cmd := b.process("ssh", "--name", "remote", "--", "echo ready; cat")
	input, err := cmd.StdinPipe()
	ok(t, err)
	output, err := cmd.StdoutPipe()
	ok(t, err)
	ok(t, cmd.Start())
	_, err = bufio.NewReader(output).ReadString('\n')
	ok(t, err)
	middle := private[len(private)/3 : len(private)/2]
	ok(t, filepath.WalkDir(b.root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		if text, err := os.ReadFile(name); err != nil || bytes.Contains(text, middle) {
			t.Errorf("%s holds the private key, or %v", name, err)
		}
		return nil
	}))
	ok(t, cmd.Process.Signal(syscall.SIGTERM))
	if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 130 {
		t.Error("after an interrupt:", cmd.ProcessState)
	}
	input.Close()

	declare(publicKey(t, keys+"/other.pub"))
	if code, out, complaint := run("", "echo in"); code != 255 || out != "" || !strings.Contains(complaint, "Host key verification failed") || !strings.Contains(complaint, "calls.host-key") {
		t.Errorf("with another host key: %d %q %q", code, out, complaint)
	}
	if found, err := c.FindLogs(""); err != nil || len(found) > 0 {
		t.Error("a login has a log:", found, err)
	}
}

// Proves: CONTROLLER-26, CONTROLLER-41, CLI-38
func TestTheShellOfTheControllerHasANewEnvironment(t *testing.T) {
	b := newBench(t)
	for i, object := range strings.Split(withProxy, "---\n") {
		if i < 4 { // without the authority of the proxy
			write(t, fmt.Sprintf("%s/input-files/way-%d.yaml", b.repo, i), strings.Replace(object, "  trustBundleRef: way-authority\n", "", 1), 0o644)
		}
	}
	ok(t, os.Remove(b.repo+"/input-files/machines/controller.yaml"))
	c := b.context()
	w, err := c.Lock("secret set")
	ok(t, err)
	ok(t, w.ChangeKeyring(func(ring keyring.Ring) error {
		return ring.Set("Secret/way-login", keyring.Spec{Type: "usernamePassword"}, map[string][]byte{"username": []byte("ops"), "password": []byte("pass")})
	}))
	w.Unlock()
	cmd := b.process("ssh", "--name", "controller", "--", "env")
	cmd.Env = append(cmd.Env, "HTTPS_PROXY=http://caller:hidden@proxy.example.test", "SUDO_USER=alice", "BASH_ENV=/x", "EVIL=1", "TERM=dumb", "LANG=C.UTF-8", "PATH=/evil")
	var complaint bytes.Buffer
	cmd.Stderr = &complaint
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err, complaint.String())
	}
	const way = "http://ops:pass@way.example.test:3128"
	want := map[string]string{"PATH": "/usr/sbin:/usr/bin", "HOME": "/root", "TERM": "dumb", "LANG": "C.UTF-8", "https_proxy": way, "HTTPS_PROXY": way}
	for text := range strings.Lines(string(out)) {
		name, value, _ := strings.Cut(strings.TrimSpace(text), "=")
		switch name {
		case "no_proxy", "NO_PROXY":
			if !strings.Contains(value, ".outside.example.test") {
				t.Error(text)
			}
		case "PWD", "SHLVL", "_", "OLDPWD": // of the shell itself
		default:
			if want[name] != value {
				t.Errorf("%q", text)
			}
			delete(want, name)
		}
	}
	if len(want) > 0 {
		t.Error("missing:", want)
	}
}

// A person gets the same protection as a module.
//
// Proves: TRUST-60
func TestTheSettingsOfSSHAreThoseOfTheRuntime(t *testing.T) {
	source, err := fs.ReadFile(bootwright.Files, "runtime/bootwright/ssh.py")
	ok(t, err)
	settings := regexp.MustCompile(`(?s)\nCONFIG = """(.*?)"""`).FindSubmatch(source)
	if settings == nil {
		t.Fatal("ssh.py has no CONFIG")
	}
	for line := range strings.Lines(string(settings[1])) {
		if name := strings.Fields(line)[0]; !strings.Contains(sshConfig, line) && !strings.Contains(line, "{") && name != "RequestTTY" || !strings.Contains(sshConfig, name) && name != "RequestTTY" && name[0] != '{' {
			t.Errorf("%q is missing here", line)
		}
	}
}
