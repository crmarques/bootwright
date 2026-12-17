package runner

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/nativegate"
	"github.com/crmarques/bootwright/internal/trust"
)

// Proves: ACCESS-19, ACCESS-20, ACCESS-21.
func TestEnrollmentTransport(t *testing.T) {
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat("../controller/runtimelock/wheels/" + lock.Installer().Filename); os.IsNotExist(err) {
		nativegate.Missing(t, "the runtime wheels (run make wheels)")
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
	var sessions, active atomic.Int32
	var refuseStaging, missing atomic.Bool
	cancelCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	verified := make(chan []byte, 8)
	identities := make(chan string, 1)
	config := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if meta.User() == "installer" && bytes.Equal(password, secret) {
			sessions.Add(1)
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
				active.Add(1)
				defer active.Add(-1)
				defer client.Close()
				go ssh.DiscardRequests(requests)
				for incoming := range channels {
					ch, reqs, err := incoming.Accept()
					if err != nil {
						return
					}
					tty := false
					for req := range reqs {
						if req.Type != "exec" {
							if req.Type == "pty-req" {
								tty = true
							}
							req.Reply(req.Type == "pty-req", nil)
							continue
						}
						req.Reply(true, nil)
						// A valid directory-service login can have no local home.
						warning := []byte("Could not chdir to home directory: No such file or directory\r\n")
						if tty {
							ch.Write(warning)
						} else {
							ch.Stderr().Write(warning)
						}
						match := prompt.FindSubmatch(req.Payload)
						if match != nil {
							if !tty {
								ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{1}))
								ch.Close()
								break
							}
							// A terminal combines sudo diagnostics and command output.
							ch.Write([]byte("Session notice.\r\n"))
							ch.Write(match[0])
							answer, _ := bufio.NewReader(ch).ReadBytes('\n')
							verified <- bytes.TrimSuffix(answer, []byte("\n"))
							ch.Write([]byte("BECOME-SUCCESS-" + string(match[1]) + "\n"))
						}
						switch {
						case match != nil && bytes.Contains(req.Payload, []byte("/usr/bin/id -u")) && bytes.Contains(req.Payload, []byte("bootwright-admin-uid=%s")):
							identity := <-identities
							if identity == "cancel" {
								cancel()
							}
							ch.Write([]byte("Session notice.\r\n" + identity + "\r\n"))
						case match != nil && bytes.Contains(req.Payload, []byte("machine_authorized_key")):
							ch.Write([]byte("{\"status\":\"installed\",\"changed\":true,\"admin_uid\":0}\n"))
						case match != nil && bytes.Contains(req.Payload, []byte("getent")) && missing.Swap(false):
							ch.Write([]byte("{\"ansible_facts\":{\"getent_passwd\":{\"service\":null}}}\n"))
						case match != nil:
							ch.Write([]byte(`{"ansible_facts":{"getent_passwd":{"service":["x","2000","2000","","\/home\/service","/bin/sh"]}}}` + "\n"))
						case bytes.Contains(req.Payload, []byte("setfacl")), bytes.Contains(req.Payload, []byte("chown")), bytes.Contains(req.Payload, []byte("chmod +a")), bytes.Contains(req.Payload, []byte("chmod A+")):
							ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{1}))
							ch.Close()
							break
						case bytes.Contains(req.Payload, []byte("mkdir")):
							if refuseStaging.Load() || !bytes.Contains(req.Payload, []byte("/var/tmp/ansible-tmp-")) || !bytes.Contains(req.Payload, []byte("umask 77")) {
								ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{1}))
								ch.Close()
								break
							}
							ch.Write([]byte("ansible-tmp-fixture=/var/tmp/ansible-tmp-fixture\n"))
						case bytes.Contains(req.Payload, []byte("dd of=")):
							_, _ = io.Copy(io.Discard, ch)
						case bytes.Contains(req.Payload, []byte("echo")):
							ch.Write([]byte("/home/installer\n"))
						}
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
	path := filepath.Join(a.dir, "collections/ansible_collections/bootwright/core/playbooks/machine/enroll.yml")
	role, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The synthetic server accepts SSH exec channels only. Transfer
	// modules over those channels while exercising the complete role.
	play := bytes.Replace(role, []byte("  tasks:"), []byte("  vars:\n    ansible_ssh_transfer_method: piped\n  tasks:"), 1)
	if err = os.WriteFile(path, play, 0600); err != nil {
		t.Fatal(err)
	}
	// Exercise both existing and missing accounts
	// with a terminal, root-only sudo and no cross-user ACL support.
	for i, password := range [][]byte{sudo, secret} {
		missing.Store(i == 1)
		identities <- "bootwright-admin-uid=0"
		if err = a.Enroll(t.Context(), existing, login, EnrollmentCredentials{SSHPassword: secret, SudoPassword: password}); err != nil {
			t.Fatal(err)
		}
		if sessions.Load() != int32(i+1) {
			t.Fatalf("wanted one administrator authentication per run, got %d", sessions.Load())
		}
		for range 3 + 2*i {
			select {
			case answer := <-verified:
				if !bytes.Equal(answer, password) {
					t.Fatal("wrong sudo password")
				}
			default:
				t.Fatal("the sudo credential was never requested")
			}
		}
	}
	if active.Load() != 0 {
		t.Fatal("administrator session kept open after enrollment")
	}
	// Ansible reports a failed remote mkdir as unreachable even after
	// both login and sudo succeeded. Keep the failure at the lookup stage.
	refuseStaging.Store(true)
	identities <- "bootwright-admin-uid=0"
	err = a.Enroll(t.Context(), existing, login, EnrollmentCredentials{SSHPassword: secret, SudoPassword: sudo})
	if !errors.Is(err, ErrEnrollmentLookup) || len(verified) != 1 {
		t.Fatalf("wrong diagnostic for denied staging: %v", err)
	}
	<-verified
	refuseStaging.Store(false)
	// A banner containing a bare zero, a non-root UID or conflicting
	// records must stop the role before the account lookup.
	for _, reply := range []string{"0", "bootwright-admin-uid=1000", "bootwright-admin-uid=0\r\nbootwright-admin-uid=1000"} {
		identities <- reply
		err = a.Enroll(t.Context(), existing, login, EnrollmentCredentials{SSHPassword: secret, SudoPassword: sudo})
		if !errors.Is(err, ErrEnrollmentUID) {
			t.Fatalf("missing UID refusal: %v", err)
		}
		if len(verified) != 1 {
			t.Fatal("expected only the administrator probe")
		}
		<-verified
	}
	if _, err = os.Stat(helper + ".used"); err != nil {
		t.Fatal("bundled askpass helper was not used")
	}
	// Cancel an active session. A later invocation must start fresh.
	identities <- "cancel"
	if err = a.Enroll(cancelCtx, existing, login, EnrollmentCredentials{SSHPassword: secret, SudoPassword: sudo}); err == nil || active.Load() != 0 {
		t.Fatalf("cancelled administrator session: %v, still active %d", err, active.Load())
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
