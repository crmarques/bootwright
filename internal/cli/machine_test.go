package cli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/controller/privilege"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type hardwareReader struct {
	offlineRunner
	reads atomic.Int32
}

func (h *hardwareReader) Remote(_ context.Context, _ runner.SSH, book runner.Book, variables any) ([]byte, error) {
	if book.Path != "machine/hardware_observe.yml" {
		return nil, errors.New("offline fixture")
	}
	h.reads.Add(1)
	vars := variables.(map[string]any)
	return json.Marshal(map[string]any{"evidence": map[string]any{"addresses": []string{"00:00:5e:00:53:01"}, "postcondition": true,
		"request": vars["bootwright_machine_hardware_digest"], "version": "machine-hardware-evidence-v1"}})
}

type enrollmentFixture struct {
	offlineRunner
	ready   *atomic.Bool
	called  bool
	failure error
}

func (f *enrollmentFixture) Enroll(_ context.Context, initial, login runner.SSH, credentials runner.EnrollmentCredentials) error {
	if initial.User != "installer" || login.User != "root" || login.HostKey != initial.HostKey || len(credentials.SSHPassword) != 0 || len(credentials.SudoPassword) != 0 {
		return runner.EnrollFailed
	}
	f.called = true
	f.ready.Store(f.failure == nil)
	return f.failure
}

func sshTestHost(t *testing.T, ready *atomic.Bool) (int, ssh.Signer, *atomic.Int32, <-chan string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var logins atomic.Int32
	received := make(chan string, 1)
	config := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if !ready.Load() {
			return nil, errors.New("not enrolled")
		}
		logins.Add(1)
		return nil, nil
	}}
	_, key, _ := ed25519.GenerateKey(nil)
	signer, _ := ssh.NewSignerFromKey(key)
	config.AddHostKey(signer)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				client, chans, reqs, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				defer client.Close()
				go ssh.DiscardRequests(reqs)
				for incoming := range chans {
					ch, r, err := incoming.Accept()
					if err != nil {
						return
					}
					for request := range r {
						if request.Type != "exec" {
							request.Reply(false, nil)
							continue
						}
						request.Reply(true, nil)
						if strings.Contains(string(request.Payload), "mapfile") {
							payload, _ := io.ReadAll(ch)
							received <- string(payload)
							ch.Write([]byte("received\n"))
							ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{23}))
							ch.Close()
							break
						}
						ch.Write([]byte("0\n"))
						ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
						ch.Close()
						break
					}
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, signer, &logins, received
}

func providedInputs(t *testing.T, ports map[string]int) (string, func(string, string)) {
	t.Helper()
	dir := t.TempDir()
	file := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	env, err := os.ReadFile("../../examples/standalone/input-files/environment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	file("environment", string(env))
	for name, port := range ports {
		file(name, fmt.Sprintf(`apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: %s

  labels:
    group: test

spec:
  os:
    provided: {}

  access:
    ssh:
      user: root
      privilege: root
      port: %d
      keyPairRef: login

  network:
    contacts:
      - name: ssh
        address: 127.0.0.1
`, name, port))
	}
	file("login", `apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: login

spec:
  type: sshKeyPair
  generate: {}
`)
	return dir, file
}

func TestMachineTrust(t *testing.T) {
	ctx := t.Context()
	var ready atomic.Bool
	ready.Store(true)
	port, signer, logins, received := sshTestHost(t, &ready)
	dir, file := providedInputs(t, map[string]int{"host": port})
	var output bytes.Buffer
	hardware := &hardwareReader{}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &output, Err: &output, Local: hardware}
	run := func(ok bool, opts ...string) string {
		t.Helper()
		output.Reset()
		code := app.Run(ctx, append(opts, "-o", "json"))
		if (code == 0) != ok {
			t.Fatalf("%v: %d %s", opts, code, output.String())
		}
		return output.String()
	}
	run(true, "context", "init", "--from-dir", dir, "--name", "test", "--yes")
	args := []string{"machine", "trust", "--context", "test", "--name", "host"}
	out := run(true, append(args, "--dry-run")...)
	if !strings.Contains(out, ssh.FingerprintSHA256(signer.PublicKey())) {
		t.Fatal(out)
	}
	run(false, append(args, "--yes")...)
	run(false, "apply", "--context", "test", "--yes")
	if logins.Load() != 0 {
		t.Fatal("credential offered before acceptance")
	}
	var preview struct {
		Operation struct {
			AcceptanceID string `json:"acceptanceId"`
		} `json:"operation"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil || preview.Operation.AcceptanceID == "" {
		t.Fatal(out)
	}
	session := []string{"machine", "exec", "--context", "test", "--name", "host", "--sudo", "--", "printf", "a b", ""}
	if app.Run(ctx, session) != 255 || logins.Load() != 0 {
		t.Fatal("session permitted without pin")
	}
	run(true, append(args, "--accept", preview.Operation.AcceptanceID)...)
	// Proves: ACCESS-4, ACCESS-21.
	// A trusted host still needs the lifecycle key.
	if msg := run(false, "machine", "enroll", "--context", "test", "--name", "host", "--dry-run"); !strings.Contains(msg, "Machine/host") || !strings.Contains(msg, "lifecycle SSH") || !strings.Contains(msg, "bootwright get --context test --kind Machine --name host") || strings.Contains(msg, "kubeconfig") || logins.Load() != 0 {
		t.Fatal(msg)
	}
	run(true, "secret", "generate", "--context", "test", "--yes")
	output.Reset()
	if code := app.Run(ctx, session); code != 23 || output.String() != "received\n" {
		t.Fatal(code, output.String())
	}
	if got := <-received; got != "6\x00/usr/bin/sudo\x00-n\x00--\x00printf\x00a b\x00\x00complete\x00" {
		t.Fatalf("argv: %q", got)
	}
	if present, err := app.Store.CheckClaims(); err != nil || present {
		t.Fatal("claimed before apply", present, err)
	}
	run(true, "apply", "--context", "test", "--yes")
	if logins.Load() == 0 {
		t.Fatal("missing login proof")
	}
	// Proves: SAFETY-58.
	if present, err := app.Store.CheckClaims(); err != nil || !present || hardware.reads.Load() == 0 {
		t.Fatal("apply used a provided Machine without claiming its server", present, err)
	}
	delegate := app
	var audit []string
	delegate.delegate = &delegation{account: privilege.Account{Name: "root", UID: 0}, audit: func(_ context.Context, op, machine, grant, outcome string) error {
		audit = append(audit, strings.Join([]string{op, machine, grant, outcome}, "/"))
		return nil
	}}
	policy := `apiVersion: bootwright.io/v1alpha1
kind: SessionAccessPolicy
metadata:
  name: test

spec:
  grants:
    - name: read
      subjects:
        - user: root
      targets:
        - kind: Machine
          names:
            - host
      remoteUser: root
      exec:
        commands:
          - - /usr/bin/uptime

    - name: restricted
      subjects:
        - user: root
      targets:
        - kind: Machine
          selector:
            matchLabels:
              support: allowed
      remoteUser: root
      rsh: {}
`
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	run(true, "access", "set", "--context", "test", "--from-file", path, "--yes")
	granted := []string{"machine", "exec", "--context", "test", "--name", "host", "--", "/usr/bin/uptime"}
	output.Reset()
	if code := delegate.Run(ctx, granted); code != 23 || output.String() != "received\n" {
		t.Fatal(code, output.String(), audit)
	}
	if got := <-received; got != "1\x00/usr/bin/uptime\x00complete\x00" {
		t.Fatal(got)
	}
	if len(audit) != 1 || audit[0] != "machine exec/host/read/admitted" {
		t.Fatal(audit)
	}
	baseline := logins.Load()
	for _, line := range [][]string{
		{"machine", "exec", "--name", "host", "--", "/usr/bin/uptime"},
		{"machine", "exec", "--context=", "--name", "host", "--", "/usr/bin/uptime"},
		{"machine", "exec", "--context", "test", "--name", "host", "--ssh-user=", "--", "/usr/bin/uptime"},
		{"machine", "exec", "--context", "test", "--name", "host", "--sudo", "--", "/usr/bin/uptime"},
		{"machine", "exec", "--context", "test", "--name", "host", "--", "/usr/bin/uptime", "-p"},
		{"machine", "rsh", "--context", "test", "--name", "host"},
		{"access", "delete", "--context", "test", "--yes"},
		{"apply", "--context", "test", "--yes"},
	} {
		if code := delegate.Run(ctx, line); code != 255 || logins.Load() != baseline || !strings.HasSuffix(audit[len(audit)-1], "/denied") {
			t.Fatal(line, code, audit)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "host.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(data), "    group: test", "    support: allowed", 1)
	file("host", updated)
	file("second", strings.Replace(string(data), "  name: host", "  name: second", 1))
	run(true, "git", "update", "--context", "test", "--from-dir", dir, "--yes")
	for _, line := range [][]string{
		{"machine", "rsh", "--context", "test", "--name", "host"},
		{"machine", "exec", "--context", "test", "--name", "host,second", "--", "/usr/bin/uptime"},
	} {
		if code := delegate.Run(ctx, line); code != 255 || logins.Load() != baseline {
			t.Fatal(line, code, audit)
		}
	}
	ready.Store(false)
	fixture := &enrollmentFixture{ready: &ready}
	app.Local = fixture
	before := logins.Load()
	base := []string{"machine", "enroll", "--context", "test", "--name", "host"}
	for _, tc := range []struct {
		flags            []string
		user, auth, sudo string
	}{
		{nil, "tester", "password", "prompt (Enter reuses SSH password)"},
		{[]string{"--ssh-user", "installer"}, "installer", "password", "prompt (Enter reuses SSH password)"},
		{[]string{"--ssh-user", "root"}, "root", "password", ""},
		{[]string{"--sudo-ask-password=false"}, "tester", "password", "non-interactive"},
		{[]string{"--ssh-ask-password=false", "--sudo-ask-password"}, "tester", "lifecycle key", "prompt for password"},
	} {
		report := run(true, append(append(base, "--dry-run"), tc.flags...)...)
		var doc struct {
			Result struct{ Account, ExistingAccount, SSHAuthentication, AdministratorSudo string }
		}
		if json.Unmarshal([]byte(report), &doc) != nil || doc.Result.Account != "root" || doc.Result.ExistingAccount != tc.user || doc.Result.SSHAuthentication != tc.auth || doc.Result.AdministratorSudo != tc.sudo {
			t.Errorf("unexpected enrollment preview %v: %s", tc.flags, report)
		}
	}
	if msg := run(false, append(base, "--ssh-id-file", filepath.Join(dir, "absent-key"), "--dry-run")...); !strings.Contains(msg, "--ssh-id-file") || strings.Contains(msg, "kubeconfig") || strings.Contains(msg, "absent-key") {
		t.Fatal(msg)
	}
	run(false, append(base, "--yes")...)
	run(false, append(base, "--ssh-user", "root", "--sudo-ask-password", "--dry-run")...)
	opts := append(base, "--ssh-user", "installer")
	run(true, append(opts, "--ssh-ask-password", "--sudo-ask-password", "--dry-run")...)
	run(false, append(opts, "--sudo-ask-password", "--yes")...)
	run(false, append(opts, "--ssh-ask-password", "--sudo-ask-password", "--yes")...)
	if fixture.called || before != logins.Load() {
		t.Fatal("dry-run enrolled")
	}
	opts = append(opts, "--ssh-ask-password=false")
	if report := run(true, append(opts, "--yes")...); !fixture.called || logins.Load() <= before || !strings.Contains(report, `"verified":true`) {
		t.Fatal(report)
	}
	output.Reset()
	if app.Run(ctx, append(opts, "--yes")) != 0 || strings.Count(output.String(), "Machine enroll") != 1 || !strings.Contains(output.String(), "Lifecycle login verified for host") {
		t.Fatal(output.String())
	}
	fixture.called = false
	if msg := run(true, append(base, "--yes")...); fixture.called || !strings.Contains(msg, `"alreadyReady":true`) || !strings.Contains(msg, `"checkMs"`) {
		t.Fatal(msg)
	}
	ready.Store(false)
	fixture.failure = runner.ErrEnrollmentSSH
	if msg := run(false, append(opts, "--yes")...); !strings.Contains(msg, "existing account") || !strings.Contains(msg, "access.enroll-failed") {
		t.Fatal(msg)
	}
	fixture.failure = fmt.Errorf("untrusted adapter output")
	if msg := run(false, append(opts, "--yes")...); strings.Contains(msg, "untrusted adapter output") {
		t.Fatal(msg)
	}
	active, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := active.Hosts()
	if err != nil {
		t.Fatal(err)
	}
	count := logins.Load()
	hosts.Hosts[0].Port = 22
	if err = active.SaveHosts(hosts); err != nil {
		t.Fatal(err)
	}
	if app.Run(ctx, session) != 255 || logins.Load() != count {
		t.Fatal("different endpoint used same pin")
	}
}

type batchEnrollment struct {
	offlineRunner
	entered  atomic.Int32
	both     chan struct{}
	failPort int
	ready    map[int]*atomic.Bool
}

func (f *batchEnrollment) Enroll(ctx context.Context, admin, login runner.SSH, credentials runner.EnrollmentCredentials) error {
	n := f.entered.Add(1)
	if f.both != nil {
		if n == 2 {
			close(f.both)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.both:
		case <-time.After(5 * time.Second):
			return runner.ErrEnrollmentAdmin
		}
	}
	if login.Port == f.failPort {
		return runner.ErrEnrollmentSSH
	}
	f.ready[login.Port].Store(true)
	return nil
}

// Proves: ACCESS-18, ACCESS-19, ACCESS-20, ACCESS-21, PLAN-23.
func TestEnrollmentSelection(t *testing.T) {
	var readyA, readyB atomic.Bool
	a, _, proofA, _ := sshTestHost(t, &readyA)
	b, _, proofB, _ := sshTestHost(t, &readyB)
	dir, _ := providedInputs(t, map[string]int{"alpha": a, "beta": b})
	var out bytes.Buffer
	fixture := &batchEnrollment{both: make(chan struct{}), failPort: b, ready: map[int]*atomic.Bool{a: &readyA, b: &readyB}}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out, Local: fixture}
	run := func(ok bool, args ...string) string {
		t.Helper()
		out.Reset()
		if code := app.Run(t.Context(), args); (code == 0) != ok {
			t.Fatalf("%v: %d %s", args, code, out.String())
		}
		return out.String()
	}
	run(true, "context", "init", "--from-dir", dir, "--name", "test", "--default", "--yes")
	run(true, "secret", "generate", "--yes")
	trust := func(name string) {
		t.Helper()
		preview := run(true, "machine", "trust", "--name", name, "--dry-run", "-o", "json")
		var doc struct{ Operation struct{ AcceptanceID string } }
		if json.Unmarshal([]byte(preview), &doc) != nil || doc.Operation.AcceptanceID == "" {
			t.Fatal(preview)
		}
		run(true, "machine", "trust", "--name", name, "--accept", doc.Operation.AcceptanceID)
	}
	trust("alpha")
	for _, opts := range [][]string{nil, {"--name", "alpha,alpha"}, {"--name", "alpha,missing"}, {"--name", "alpha", "-l", "group=test"}, {"-l", "group=none"}, {"-l", "group=test"}} {
		run(false, append([]string{"machine", "enroll", "--ssh-ask-password=false", "--yes"}, opts...)...)
	}
	if fixture.entered.Load() != 0 {
		t.Fatal("partial enrollment before selection was trusted")
	}
	trust("beta")
	preview := run(true, "machine", "enroll", "--name", "beta,alpha", "--dry-run", "-o", "json")
	if !strings.Contains(preview, `"machine":"beta"`) || strings.Index(preview, `"machine":"beta"`) >= strings.Index(preview, `"machine":"alpha"`) || fixture.entered.Load() != 0 {
		t.Fatal(preview)
	}
	report := run(false, "machine", "enroll", "-l", "group=test", "--parallelism", "2", "--yes", "--ssh-ask-password=false", "-o", "json")
	var doc struct {
		Result struct {
			Machines []struct {
				Machine  string
				Verified bool
			}
		}
		Diagnostics []diagnostic
	}
	if json.Unmarshal([]byte(report), &doc) != nil || len(doc.Result.Machines) != 2 || len(doc.Diagnostics) != 1 || doc.Diagnostics[0].Details["machine"] != "beta" {
		t.Fatal(report)
	}
	rows := doc.Result.Machines
	if rows[0].Machine != "alpha" || !rows[0].Verified || rows[1].Machine != "beta" || rows[1].Verified || proofA.Load() == 0 || proofB.Load() != 0 {
		t.Fatal(report)
	}
	fixture.both = nil
	fixture.failPort = 0
	result := run(true, "machine", "enroll", "--name", "beta,alpha", "--parallelism", "1", "--yes", "--ssh-ask-password=false")
	if fixture.entered.Load() != 3 || !strings.Contains(result, "Verify login") || strings.Count(result, "verified") != 2 || proofB.Load() == 0 || strings.Count(result, "Machine enroll") != 1 {
		t.Fatal(result)
	}
}

// Proves: ACCESS-19, ACCESS-20, ACCESS-21.
func TestEnrollmentStages(t *testing.T) {
	for _, tc := range []struct {
		cause  error
		verify bool
		want   string
	}{
		{runner.ErrEnrollmentAdmin, false, "--sudo-ask-password"},
		{runner.ErrEnrollmentUID, false, "effective UID 0"},
		{runner.ErrEnrollmentLookup, false, "getent"},
		{runner.ErrEnrollmentLookup, false, "/var/tmp"},
		{runner.ErrEnrollmentProof, false, "final"},
		{runner.ErrEnrollmentIdentity, false, "UID"},
		{runner.ErrEnrollmentHome, false, "lifecycle home"},
		{runner.ErrEnrollmentDirectory, false, ".ssh"},
		{runner.ErrEnrollmentRestrictions, false, "restrictions"},
		{runner.ErrEnrollmentKey, false, "ownership"},
		{diagnostics.ErrSSHLogin, true, "lifecycle login failed"},
		{diagnostics.ErrSSHPrivilege, true, "passwordless sudo"},
	} {
		err := (&command{}).enrollmentFailure("host", "installer", tc.cause, tc.verify)
		if !strings.Contains(err.Error(), tc.want) {
			t.Error(err)
		}
	}
}

// Proves: ACCESS-20, ACCESS-21.
func TestEnrollmentSudoPrompt(t *testing.T) {
	c := command{}
	c.askSudoPassword = true
	if msg := c.enrollmentFailure("host", "installer", runner.ErrEnrollmentAdmin, false).Error(); strings.Contains(msg, "--sudo-ask-password") || !strings.Contains(msg, "sudo") {
		t.Fatal(msg)
	}
	for _, label := range []string{"SSH password", "SUDO password"} {
		if _, err := enrollmentPassword(label, func(string) ([]byte, error) { return nil, nil }); err == nil || !strings.Contains(err.Error(), label+" was empty") {
			t.Fatal(err)
		}
	}
	const reusePrompt = "SUDO password [if empty, ssh password will be reused]"
	for _, tc := range []struct {
		name, ssh, response, label, want string
		readErr                          error
	}{
		{"reuse", "ssh", "", reusePrompt, "ssh", nil},
		{"separate", "ssh", "separate", reusePrompt, "separate", nil},
		{"literal yes", "ssh", "yes", reusePrompt, "yes", nil},
		{"whitespace", "ssh", " ", reusePrompt, " ", nil},
		{"interrupted", "ssh", "", reusePrompt, "", io.EOF},
		{"key", "", "separate", "SUDO password", "separate", nil},
		{"empty with key", "", "", "SUDO password", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			got, err := sudoPassword([]byte(tc.ssh), func(label string) ([]byte, error) {
				calls++
				if label != tc.label {
					t.Errorf("unexpected prompt %q", label)
				}
				return []byte(tc.response), tc.readErr
			})
			if calls != 1 || (err != nil) != (tc.want == "") || string(got) != tc.want {
				t.Fatalf("unexpected sudo credential or prompt count (%d)", calls)
			}
			if tc.readErr != nil && !errors.Is(err, tc.readErr) {
				t.Fatal("interruption was not propagated")
			}
		})
	}
}

// Proves: SECRETS-9, SECRETS-70.
func TestOneKeyUnderTwoSecretsRefusedAtPlan(t *testing.T) {
	dir, file := providedInputs(t, map[string]int{"host": 22})
	file("environment", `apiVersion: bootwright.io/v1alpha1
kind: Environment
metadata:
  name: lab

spec:
  domains:
    base: example.test

  remoteMachinesAccessKey:
    keyPairRef: fleet
`)
	file("fleet", `apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: fleet

spec:
  type: sshKeyPair
  generate: {}
`)
	var output bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &output, Err: &output}
	run := func(code int, args ...string) string {
		t.Helper()
		output.Reset()
		if got := app.Run(t.Context(), args); got != code {
			t.Fatalf("%v: %d %s", args, got, output.String())
		}
		return output.String()
	}
	run(0, "context", "init", "--from-dir", dir, "--name", "test", "--yes")
	run(0, "secret", "generate", "--context", "test", "--yes")
	run(0, "validate", "--context", "test")
	active, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	login, err := active.Current("login")
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]string{}
	for name, value := range login.Parts {
		parts[name] = string(value)
	}
	data, err := json.Marshal(parts)
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "key.json")
	if err = os.WriteFile(copied, data, 0600); err != nil {
		t.Fatal(err)
	}
	run(0, "secret", "set", "--context", "test", "--name", "fleet", "--from-file", copied, "--yes")
	run(0, "validate", "--context", "test")
	out := run(3, "apply", "--context", "test", "--dry-run")
	if !strings.Contains(out, "secrets.invalid") || !strings.Contains(out, "environment-access") || !strings.Contains(out, "machine-access") || strings.Contains(out, string(login.Parts["ssh-publickey"])) {
		t.Fatal(out)
	}
}
