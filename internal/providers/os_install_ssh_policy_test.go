package providers

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/workspace"
)

const installRole = "../../ansible/collections/ansible_collections/bootwright/core/roles/managedos_install_anaconda/tasks/apply.yml"

// The role builds the bound key list from these request fields, so a change
// on either side of the boundary fails here.
var roleKeyRefs = []string{
	"{'ref': 'Secret/' ~ bootwright_os_install_request.fleetKeyRef,",
	"{'ref': bootwright_os_install_request.target.hostKeyRef,",
}

// Proves: OS-72.
func TestInstallRequestKeyRefsPassTheSSHPolicyCheck(t *testing.T) {
	role, err := os.ReadFile(filepath.FromSlash(installRole))
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range roleKeyRefs {
		if !strings.Contains(string(role), ref) {
			t.Fatalf("the install role no longer names a key by %q", ref)
		}
	}
	rt := platformRuntime(t)
	root := inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true}
	var keys []object
	for _, o := range rt.b.Objects {
		m, ok := o.Spec.(*api.MachineSpec)
		if !ok || m.OS.Install == nil {
			continue
		}
		p := rt.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
		d := osInstall{runtime: rt, name: o.Metadata.Name, m: m, profile: p, hardware: &physical{claim: workspace.MachineClaim{Endpoint: "https://controller.example.test"}}}
		j, err := d.documents(root)
		if err != nil {
			t.Fatal(o.Metadata.Name, err)
		}
		target := j.request["target"].(object)
		if target["hostKeyRef"] != "Machine/"+o.Metadata.Name+"/ssh-host-keys" {
			t.Fatalf("%s names its host keys %v", o.Metadata.Name, target["hostKeyRef"])
		}
		keys = append(keys,
			object{"ref": "Secret/" + textField(j.request, "fleetKeyRef"), "type": "ssh-ed25519", "usage": "fleet"},
			object{"ref": target["hostKeyRef"], "type": "ecdsa-sha2-nistp256", "usage": "host"})
	}
	if len(keys) == 0 {
		t.Fatal("the platform installs no Machine")
	}
	data, err := json.Marshal(keys)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "-B", "-c", `
import sys,json
sys.path.insert(0,"../../ansible/collections")
from ansible_collections.bootwright.core.plugins.module_utils import ssh_key_policy
every = ",".join(sorted({name for names in ssh_key_policy.ALGORITHMS.values() for name in names.split(",")}))
ssh_key_policy.check_keys({"hostKeyAlgorithms": every, "fleetKeyAlgorithms": every}, json.load(sys.stdin))
`)
	cmd.Stdin = strings.NewReader(string(data))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the SSH policy check refuses the key references the provider builds: %v\n%s", err, out)
	}
}
