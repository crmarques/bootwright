package runner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/crmarques/bootwright/internal/nativefs"
)

func TestLifecycleScratch(t *testing.T) {
	for _, book := range []string{"managedos/install_observe.yml", "managedos/install_apply.yml", "substrate/libvirt_host_apply.yml"} {
		if !needsScratch(book) {
			t.Fatal(book)
		}
	}
	if needsScratch("containercluster/install_apply.yml") {
		t.Fatal("replaced private media paths")
	}
	dir := t.TempDir()
	owner := nativefs.Ownership{Top: dir, Owners: nativefs.AccountOwner(uint32(os.Geteuid()))}
	input := map[string]any{"bootwright_run_scratch": "material"}
	vars, release, err := prepareScratch(dir, owner, input)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	root := vars["bootwright_run_scratch"].(string)
	if input["bootwright_run_scratch"] != "material" || filepath.Dir(root) != filepath.Join(dir, "bootwright-staging", "runs") {
		t.Fatal("incorrect staging path")
	}
	// Run the role's actual directory guard without requiring an installed
	// Ansible distribution. Only main() uses the AnsibleModule entry point.
	const check = `
import os, sys, types, runpy
sys.modules["ansible.module_utils.basic"] = types.SimpleNamespace(AnsibleModule=None)
manage=runpy.run_path(sys.argv[1])["manage"]
root=sys.argv[2]
def use(state):
    return manage(root, "managedos-install", state, parent_path=os.path.dirname(root),owner=os.geteuid())
p=use("present")
assert os.stat(p).st_mode & 0o777 == 0o700
open(os.path.join(p, "first"), "x").close()
use("absent")
assert not os.path.exists(p)
open(os.path.join(use("present"), "interrupted"), "x").close()
`
	module := "../../ansible/collections/ansible_collections/bootwright/core/plugins/modules/lifecycle_scratch.py"
	if out, err := exec.CommandContext(t.Context(), "python3", "-I", "-B", "-c", check, module, root).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err = release(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("interrupted scratch survived")
	}
	if err = os.Chmod(filepath.Dir(root), 0755); err != nil {
		t.Fatal(err)
	}
	if _, _, err = prepareScratch(dir, owner, input); !errors.Is(err, invalidScratch) {
		t.Fatal("nonprivate parent accepted")
	}
	other := t.TempDir()
	if err = os.Symlink(dir, filepath.Join(other, "bootwright-staging")); err != nil {
		t.Fatal(err)
	}
	owner.Top = other
	if _, _, err = prepareScratch(other, owner, input); !errors.Is(err, invalidScratch) {
		t.Fatal("symlink accepted")
	}
}
