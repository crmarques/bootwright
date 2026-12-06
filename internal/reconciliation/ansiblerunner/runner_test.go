package ansiblerunner

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/trust"
)

func localRequest() lifecycle.RunRequest {
	return lifecycle.RunRequest{
		Context: "context-canary", Block: "block-canary", Description: "Serve description-canary",
		Implementation: "artifact-server-nginx-v1", Operation: "apply", Variable: "bootwright_artifact_server",
		Digest:    strings.Repeat("d", 64),
		Canonical: []byte(`{"unit":"bootwright-lab-artifacts-lab"}`),
		Placement: machineref.Placement{Connection: "local", Machine: "controller"},
		Materials: []lifecycle.MaterialFile{
			{Name: "tls.crt", Part: secrets.CertificatePart, Secret: "artifact-server-tls", Variable: "certificate"},
			{Name: "tls.key", Part: secrets.PrivateKeyPart, Secret: "artifact-server-tls", Variable: "privateKey"},
		},
		Material: material(),
	}
}

func sshRequest() lifecycle.RunRequest {
	request := localRequest()
	request.Placement = machineref.Placement{
		Address: "192.0.2.9", Connection: "ssh", KnownHostsRef: "host-key",
		Machine: "services", Port: 2222, PrivateKeyRef: "services-key", User: "root",
	}
	request.Materials = append(slices.Clone(request.Materials), lifecycle.Materials(request.Placement)...)
	return request
}

const (
	pinnedHostKey    = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	pinnedKnownHosts = "[192.0.2.9]:2222 " + pinnedHostKey
)

func material() map[string]secrets.Material {
	return map[string]secrets.Material{
		"artifact-server-tls": secrets.NewMaterial(map[secrets.Part][]byte{
			secrets.CertificatePart: []byte("CERTIFICATE"), secrets.PrivateKeyPart: []byte("PRIVATE"),
		}),
		"services-key":  secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: []byte("SSHKEY")}),
		"host-key":      secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(pinnedKnownHosts)}),
		"services-sudo": secrets.NewMaterial(map[secrets.Part][]byte{secrets.PasswordPart: []byte("escalate\n")}),
	}
}

// Every implementation reaches the same fixed entrypoint set, and only through
// it: an implementation and operation the map does not name has no playbook.
// Keying on the implementation is what lets two implementations of one kind
// carry different automation without either reaching the other's.
func TestEveryImplementationAndOperationBindsOneFixedEntrypoint(t *testing.T) {
	bound := map[string]string{}
	for _, implementation := range []string{
		"artifact-server-nginx-v1", "proxy-squid-v1", "dns-server-dnsmasq-v1", "ntp-server-chrony-v1",
	} {
		for _, operation := range []string{"apply", "observe", "destroy"} {
			bound[implementation+"/"+operation] = "infrastructureservices/" + implementation + "_" + operation + ".yml"
		}
	}
	runner := New(bound, nil)
	for key, want := range bound {
		implementation, operation, _ := strings.Cut(key, "/")
		playbook, ok := runner.playbookFor(lifecycle.RunRequest{Implementation: implementation, Operation: operation})
		if !ok || playbook != want || strings.HasPrefix(playbook, "/") {
			t.Fatalf("%s resolved to %q", key, playbook)
		}
	}
	for _, request := range []lifecycle.RunRequest{
		{Implementation: "registry-quay-v1", Operation: "apply"},
		{Implementation: "artifact-server-nginx-v1", Operation: "reconcile"},
		{Implementation: "ArtifactServer", Operation: "apply"},
		{Implementation: "", Operation: ""},
	} {
		if _, ok := runner.playbookFor(request); ok {
			t.Fatalf("%s/%s resolved to a playbook", request.Implementation, request.Operation)
		}
	}
}

func TestMaterialFilesCoverExactlyTheBoundParts(t *testing.T) {
	names := []string{}
	for _, file := range sshRequest().Materials {
		names = append(names, file.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"id", "known_hosts", "tls.crt", "tls.key"}) {
		t.Fatalf("ssh material files = %v", names)
	}
	plain := localRequest()
	plain.Materials = lifecycle.Materials(plain.Placement)
	if len(plain.Materials) != 0 {
		t.Fatal("a local placement without serving material still demands a file")
	}
}

func TestMaterialBytesRefuseMissingOrUnusableParts(t *testing.T) {
	values := map[string][]byte{}
	err := materialBytes(localRequest(), values)
	if err != nil || string(values["tls.crt"]) != "CERTIFICATE" || string(values["tls.key"]) != "PRIVATE" {
		t.Fatalf("material = %v (%v)", values, err)
	}
	absent := localRequest()
	absent.Material = nil
	if err := materialBytes(absent, map[string][]byte{}); err == nil {
		t.Fatal("absent bound material was accepted")
	}
	empty := localRequest()
	empty.Material = map[string]secrets.Material{"artifact-server-tls": secrets.NewMaterial(map[secrets.Part][]byte{
		secrets.CertificatePart: nil, secrets.PrivateKeyPart: []byte("PRIVATE"),
	})}
	if err := materialBytes(empty, map[string][]byte{}); err == nil {
		t.Fatal("an empty part was accepted")
	}
}

func TestVariablesCarryPathsNotMaterial(t *testing.T) {
	paths := map[string]string{"tls.crt": "/job/tls.crt", "tls.key": "/job/tls.key", "id": "/job/id", "known_hosts": "/job/known_hosts"}
	request := sshRequest()
	request.MaterialValues = map[string]string{"fingerprint": strings.Repeat("f", 64)}
	values, err := variables(request, paths)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"CERTIFICATE", "PRIVATE", "BEGIN", "SSHKEY", "ansible_become_password", "escalate", "context-canary", "block-canary", "description-canary"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("the variables carry %q", forbidden)
		}
	}
	if !strings.Contains(string(encoded), "/job/tls.key") {
		t.Fatal("the variables do not name the prepared material file")
	}
	material := values["bootwright_artifact_server_material"].(map[string]any)
	public := values["bootwright_artifact_server_values"].(map[string]any)
	if material["fingerprint"] != nil || public["fingerprint"] != request.MaterialValues["fingerprint"] || len(public) != 1 {
		t.Fatal("the public fingerprint did not stay outside the material paths")
	}
	if values["bootwright_artifact_server_digest"] != strings.Repeat("d", 64) {
		t.Fatal("the frozen request digest was not passed to the adapter")
	}
}

func TestInventoryPinsTheSSHIdentityAndHostKey(t *testing.T) {
	paths := map[string]string{"id": "/job/id", "known_hosts": "/job/known_hosts"}
	value := inventory(sshRequest().Placement, "/interpreter", paths)
	host := value["all"].(map[string]any)["children"].(map[string]any)["bootwright_target"].(map[string]any)["hosts"].(map[string]any)["services"].(map[string]any)
	if host["ansible_connection"] != "ssh" || host["ansible_host"] != "192.0.2.9" || host["ansible_port"] != 2222 || host["ansible_user"] != "root" {
		t.Fatalf("ssh host = %+v", host)
	}
	if host["ansible_ssh_private_key_file"] != "/job/id" {
		t.Fatalf("identity file = %v", host["ansible_ssh_private_key_file"])
	}
	arguments, _ := host["ansible_ssh_common_args"].(string)
	for _, required := range []string{
		"UserKnownHostsFile=/job/known_hosts", "StrictHostKeyChecking=yes", "IdentitiesOnly=yes",
		"PasswordAuthentication=no", "IdentityAgent=none", "BatchMode=yes",
	} {
		if !strings.Contains(arguments, required) {
			t.Fatalf("ssh arguments = %q, missing %q", arguments, required)
		}
	}
	local := inventory(localRequest().Placement, "/interpreter", nil)
	host = local["all"].(map[string]any)["children"].(map[string]any)["bootwright_target"].(map[string]any)["hosts"].(map[string]any)["controller"].(map[string]any)
	if host["ansible_connection"] != "local" || host["ansible_python_interpreter"] != "/interpreter" {
		t.Fatalf("local host = %+v", host)
	}
	if _, present := host["ansible_ssh_common_args"]; present {
		t.Fatal("local placement carries SSH arguments")
	}
}

// Every ssh the SSH arm starts reads only the job's generated configuration and
// takes no ambient known hosts, proxy, agent or forwarding, and a peer that
// stops answering ends the connection instead of hanging the run.
func TestTheSSHArmUsesAGeneratedConfigurationAndKeepalives(t *testing.T) {
	paths := map[string]string{"id": "/job/id", "known_hosts": "/job/known_hosts", "ssh_config": "/job/ssh_config"}
	value := inventory(sshRequest().Placement, "/interpreter", paths)
	host := value["all"].(map[string]any)["children"].(map[string]any)["bootwright_target"].(map[string]any)["hosts"].(map[string]any)["services"].(map[string]any)
	arguments := strings.Fields(host["ansible_ssh_common_args"].(string))
	if len(arguments) < 2 || arguments[0] != "-F" || arguments[1] != "/job/ssh_config" {
		t.Fatalf("ssh arguments = %q, not led by the generated configuration", arguments)
	}
	options := map[string]bool{}
	for index := 2; index < len(arguments); index += 2 {
		if arguments[index] != "-o" || index+1 >= len(arguments) {
			t.Fatalf("ssh arguments = %q, not -o pairs after -F", arguments)
		}
		options[arguments[index+1]] = true
	}
	for _, required := range []string{
		"UserKnownHostsFile=/job/known_hosts", "GlobalKnownHostsFile=none", "KnownHostsCommand=none",
		"VerifyHostKeyDNS=no", "UpdateHostKeys=no", "CheckHostIP=no", "StrictHostKeyChecking=yes",
		"IdentitiesOnly=yes", "IdentityAgent=none", "PasswordAuthentication=no", "KbdInteractiveAuthentication=no",
		"GSSAPIAuthentication=no", "HostbasedAuthentication=no", "ForwardAgent=no", "ProxyCommand=none",
		"ProxyJump=none", "BatchMode=yes", "ServerAliveInterval=15", "ServerAliveCountMax=3",
		"ConnectionAttempts=3",
	} {
		if !options[required] {
			t.Fatalf("ssh arguments = %q, missing %q", arguments, required)
		}
	}
}

// The SSH arm's ssh, as the controller's OpenSSH runs it with ansible-core's
// connect timeout, makes the TCP connect again when it is refused, and never
// opens a second connection once one was accepted, so a loss after the connect
// is reported unreachable rather than sent again.
func TestTheSSHArmRetriesOnlyTheConnectItself(t *testing.T) {
	binary, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("no OpenSSH client on this controller")
	}
	directory := t.TempDir()
	paths := map[string]string{"id": filepath.Join(directory, "id"), "known_hosts": filepath.Join(directory, "known_hosts"), "ssh_config": filepath.Join(directory, "ssh_config")}
	for _, name := range []string{"id", "known_hosts", "ssh_config"} {
		if err := os.WriteFile(paths[name], nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	host := inventory(sshRequest().Placement, "/interpreter", paths)["all"].(map[string]any)["children"].(map[string]any)["bootwright_target"].(map[string]any)["hosts"].(map[string]any)["services"].(map[string]any)
	connect := func(port int) error {
		arguments := append([]string{"-o", "ConnectTimeout=10"}, strings.Fields(host["ansible_ssh_common_args"].(string))...)
		arguments = append(arguments, "-p", strconv.Itoa(port), "-l", "root", "127.0.0.1", "true")
		command := exec.Command(binary, arguments...)
		command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + directory}
		return command.Run()
	}
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := reserved.Addr().(*net.TCPAddr).Port
	_ = reserved.Close()
	opened := make(chan net.Listener, 1)
	accepted := make(chan int, 1)
	go func() {
		time.Sleep(300 * time.Millisecond)
		listener, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			close(opened)
			accepted <- -1
			return
		}
		opened <- listener
		count := 0
		for {
			connection, err := listener.Accept()
			if err != nil {
				accepted <- count
				return
			}
			count++
			_ = connection.Close()
		}
	}()
	if err := connect(port); err == nil {
		t.Fatal("ssh reached a listener that speaks no SSH")
	}
	if listener, ok := <-opened; ok {
		_ = listener.Close()
	}
	if count := <-accepted; count != 1 {
		t.Fatalf("the listener accepted %d connections after a refused first connect, want exactly one", count)
	}
}

// The installed arm is the SSH arm as the account a Machine's installation
// created, which becomes root through the passwordless sudo rule that
// installation wrote; the SSH arm and the local arm never escalate.
func TestOnlyTheInstalledArmBecomesRoot(t *testing.T) {
	paths := map[string]string{"id": "/job/id", "known_hosts": "/job/known_hosts", "ssh_config": "/job/ssh_config"}
	installed := sshRequest().Placement
	installed.Connection, installed.User, installed.Port = machineref.ConnectionInstalled, "bootwright", 22
	value := inventory(installed, "/interpreter", paths)
	host := value["all"].(map[string]any)["children"].(map[string]any)["bootwright_target"].(map[string]any)["hosts"].(map[string]any)["services"].(map[string]any)
	if host["ansible_connection"] != "ssh" || host["ansible_user"] != "bootwright" || host["ansible_become"] != true ||
		host["ansible_become_method"] != "sudo" || host["ansible_become_user"] != "root" || host["ansible_ssh_private_key_file"] != "/job/id" {
		t.Fatalf("installed host = %+v", host)
	}
	if arguments, _ := host["ansible_ssh_common_args"].(string); !strings.Contains(arguments, "UserKnownHostsFile=/job/known_hosts") || !strings.Contains(arguments, "StrictHostKeyChecking=yes") {
		t.Fatalf("installed ssh arguments = %q", arguments)
	}
	for name, placement := range map[string]machineref.Placement{"ssh": sshRequest().Placement, "local": localRequest().Placement} {
		value := inventory(placement, "/interpreter", paths)
		for _, host := range value["all"].(map[string]any)["children"].(map[string]any)["bootwright_target"].(map[string]any)["hosts"].(map[string]any) {
			for _, key := range []string{"ansible_become", "ansible_become_method", "ansible_become_user"} {
				if _, present := host.(map[string]any)[key]; present {
					t.Fatalf("the %s arm sets %s", name, key)
				}
			}
		}
	}
}

// An installed placement pinned to the host key its installation proved passes
// the runner's host-key check with that one entry for its address and port,
// and one left unpinned refuses before any connection.
func TestAnInstalledPlacementConnectsOnlyAgainstItsProvedHostKey(t *testing.T) {
	placement := machineref.Placement{Address: "198.51.100.20", Connection: machineref.ConnectionInstalled, Machine: "mirror", Port: 22, PrivateKeyRef: "services-key", User: "bootwright"}
	proved := func(_ []lifecycle.BlockEvidence, machine, address string) (trust.HostKey, error) {
		if machine != "mirror" || address != "198.51.100.20" {
			t.Fatalf("the proof was read for %s at %s", machine, address)
		}
		return trust.ParseAuthorizedKey(pinnedHostKey)
	}
	execution, pinned, err := lifecycle.PinInstalledHost(lifecycle.Execution{Material: material()}, placement, proved)
	if err != nil {
		t.Fatal(err)
	}
	request := lifecycle.RunFor(execution, lifecycle.Invocation{Implementation: "artifact-server-nginx-v1", Operation: "apply", Placement: pinned})
	line, err := checkHostKey(request)
	if err != nil || line != "198.51.100.20 "+pinnedHostKey+"\n" {
		t.Fatalf("host key line = %q (%v)", line, err)
	}
	unpinned := lifecycle.RunFor(lifecycle.Execution{Material: material()}, lifecycle.Invocation{Implementation: "artifact-server-nginx-v1", Operation: "apply", Placement: placement})
	if _, err := checkHostKey(unpinned); err == nil {
		t.Fatal("an installed placement with no proved host key was admitted")
	}
}
