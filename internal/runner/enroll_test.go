package runner

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/trust"
)

// Proves: ACCESS-19, ACCESS-21.
func TestEnrollmentTransport(t *testing.T) {
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat("../controller/runtimelock/wheels/" + lock.Installer().Filename); os.IsNotExist(err) {
		t.Skip("run make wheels for the isolated runtime")
	}
	// Exercise the bundled Ansible SSH plugin against a synthetic endpoint.
	// Never run a command or change an account on the test host.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("fixture password!")
	sudo := []byte("separate fixture privilege password")
	prompt := regexp.MustCompile(`\[sudo via ansible, key=([a-z]+)\] password:`)
	verified := make(chan bool, 1)
	config := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if meta.User() == "installer" && bytes.Equal(password, secret) {
			return nil, nil
		}
		return nil, errors.New("rejected")
	}}
	config.AddHostKey(signer)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(15 * time.Second))
				client, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				defer client.Close()
				go ssh.DiscardRequests(requests)
				for incoming := range channels {
					ch, reqs, err := incoming.Accept()
					if err != nil {
						return
					}
					for req := range reqs {
						if req.Type != "exec" {
							req.Reply(req.Type == "pty-req", nil)
							continue
						}
						req.Reply(true, nil)
						match := prompt.FindSubmatch(req.Payload)
						if match != nil {
							ch.Write(match[0])
							answer, err := bufio.NewReader(ch).ReadBytes('\n')
							verified <- err == nil && bytes.Equal(bytes.TrimSpace(answer), sudo)
							ch.Write([]byte("BECOME-SUCCESS-" + string(match[1]) + "\n"))
						}
						ch.Write([]byte("fixture-response\n"))
						ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
						ch.Close()
						break
					}
				}
			}()
		}
	}()
	hostKey, err := trust.ParseAuthorizedKey(string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(signer.PublicKey()))))
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	login := SSH{Address: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, HostKey: hostKey, User: "service", PrivateKey: func() ([]byte, error) { return pem.EncodeToMemory(block), nil }}
	existing := login
	existing.User = "installer"
	existing.PrivateKey = nil
	existing.Sudo = true
	a := &Ansible{}
	defer a.Close()
	if err = a.stage(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Check that a host installation cannot mask a missing helper in the venv.
	helper := filepath.Join(a.dir, "runtime/bin/ansible")
	data, err := os.ReadFile(helper)
	if err != nil {
		t.Fatal(err)
	}
	marker := []byte("import pathlib; pathlib.Path(__file__+'.used').touch()")
	first, rest, _ := bytes.Cut(data, []byte("\n"))
	if err := os.WriteFile(helper, bytes.Join([][]byte{first, marker, rest}, []byte("\n")), 0700); err != nil {
		t.Fatal(err)
	}
	const play = `---
- name: Verify enrollment transport
  hosts: bootwright_target
  gather_facts: false
  tasks:
    - name: Start privilege proof
      bootwright.core.machine_privilege_protocol:
        phase: loaded

    - name: Exercise SSH with a synthetic command
      ansible.builtin.raw: fixture
      register: reply
      no_log: true

    - name: Require a reply
      ansible.builtin.assert:
        that: reply.stdout is search('fixture-response')

    - name: Finish privilege proof
      bootwright.core.machine_privilege_protocol:
        phase: completed
        outcome: unchanged
        uid: 0
`
	path := filepath.Join(a.dir, "collections/ansible_collections/bootwright/core/playbooks/machine/enroll.yml")
	role, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(play), 0600); err != nil {
		t.Fatal(err)
	}
	if err = a.Enroll(t.Context(), existing, login, EnrollmentCredentials{SSHPassword: secret, SudoPassword: sudo}); err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-verified:
		if !ok {
			t.Fatal("wrong sudo password")
		}
	default:
		t.Fatal("the sudo credential was never requested")
	}
	if _, err = os.Stat(helper + ".used"); err != nil {
		t.Fatal("bundled askpass helper was not used")
	}
	// Exercise the actual role on a rejected connection. Its censored stop
	// record must identify SSH as the failed stage.
	if err = os.WriteFile(path, role, 0600); err != nil {
		t.Fatal(err)
	}
	if err = a.Enroll(t.Context(), existing, login, EnrollmentCredentials{SSHPassword: []byte("invalid fixture")}); !errors.Is(err, ErrEnrollmentSSH) {
		t.Fatal("missing SSH diagnostic", err)
	}
}
