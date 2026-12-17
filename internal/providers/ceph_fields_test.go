package providers

import (
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func cephFieldsLayout(t *testing.T, mutate func(*runtime, *api.CephClusterSpec)) (cephLayout, error) {
	t.Helper()
	rt := platformRuntime(t)
	d := storage{runtime: rt, cluster: "ceph-stretch"}
	mutate(rt, rt.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec))
	return d.layout("op-" + strings.Repeat("a", 32))
}

// The worker's closed request validation for the core request.
func workerAdmitsCore(t *testing.T, layout cephLayout) error {
	t.Helper()
	sum := strings.Repeat("a", 64)
	request := maps.Clone(layout.core)
	hosts := slices.Clone(request["hosts"].([]object))
	for i, h := range hosts {
		h = maps.Clone(h)
		if h["physical"] == true {
			h["hardware"] = object{"uuid": fmt.Sprintf("259218dd-3233-4a47-9232-%012d", i), "macs": []string{fmt.Sprintf("02:00:00:00:00:%02x", i)}}
			h["rootSerial"] = fmt.Sprintf("root-%d", i)
		}
		hosts[i] = h
	}
	signer := []object{{"name": "unit", "keyData": "-----BEGIN PGP PUBLIC KEY BLOCK-----\nfixture"}}
	request["hosts"] = hosts
	request["image"], request["registry"] = "registry.example.test/ceph@sha256:"+sum, "registry.example.test"
	request["packages"] = object{"licenseAccepted": true, "version": "ceph-packages-v1", "signers": object{"ceph": signer, "platform": signer}, "sources": layout.sources, "repositoryProxy": ""}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "python3", "-B", "-c", `
import sys,json
sys.path.insert(0,"../../ansible/collections")
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native
ceph_native.validate(json.load(sys.stdin))
`)
	cmd.Stdin = strings.NewReader(string(data))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Logf("%s", out)
		return err
	}
	return nil
}

func TestCephRequestCarriesTheKeyType(t *testing.T) {
	// Proves: CEPH-82
	layout, err := cephFieldsLayout(t, func(*runtime, *api.CephClusterSpec) {})
	if err != nil {
		t.Fatal(err)
	}
	if _, set := layout.core["security"].(object)["cephxKeyType"]; set {
		t.Fatal("a key type without a declaration")
	}
	layout, err = cephFieldsLayout(t, func(_ *runtime, spec *api.CephClusterSpec) {
		spec.Security.CephX = &api.CephXSpec{KeyType: "aes256k"}
	})
	if err != nil {
		t.Fatal(err)
	}
	security := layout.core["security"].(object)
	if security["cephxKeyType"] != "aes256k" || security["fips"] != true {
		t.Fatalf("security %v", security)
	}
	if err := workerAdmitsCore(t, layout); err != nil {
		t.Fatal("the worker refuses the key type", err)
	}
}

func TestCephClusterFactNamesTheDeclaredKeyType(t *testing.T) {
	// Proves: PACKAGES-13
	spec := &api.CephClusterSpec{}
	if declaredKeyType(spec) != "" {
		t.Fatal("a key type without a declaration")
	}
	spec.Security.CephX = &api.CephXSpec{KeyType: "aes256k"}
	if declaredKeyType(spec) != "aes256k" {
		t.Fatal("lost the declared key type")
	}
}
