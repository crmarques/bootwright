package providers

import (
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"reflect"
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
	if layout.core["security"].(object)["cephxKeyType"] != "" {
		t.Fatal("a key type without a declaration")
	}
	if err := workerAdmitsCore(t, layout); err != nil {
		t.Fatal("the worker refuses an undeclared key type", err)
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

func TestCephProvidedHostKeepsItsName(t *testing.T) {
	// Proves: CEPH-33, CEPH-84
	const name = "arbiter.dc3.example.test"
	layout, err := cephFieldsLayout(t, func(_ *runtime, spec *api.CephClusterSpec) {
		spec.Topology.Hosts[len(spec.Topology.Hosts)-1].Hostname = name
		cephService(t, spec, "mon")["placement"] = map[string]any{"hosts": []any{"ceph-dc1-01", "ceph-dc1-02", "ceph-dc2-01.machines.example.test", "ceph-dc2-02", "ceph-dc3-arbiter"}}
	})
	if err != nil {
		t.Fatal(err)
	}
	stretch := layout.core["stretch"].(object)
	if stretch["tiebreaker"] != name || stretch["tiebreakerSite"] != "dc3" {
		t.Fatalf("tiebreaker %v", stretch)
	}
	var found bool
	for _, host := range layout.core["hosts"].([]object) {
		if host["machine"] == "ceph-dc3-arbiter" {
			found = host["name"] == name
		}
	}
	if !found {
		t.Fatal("the host entry lost its declared name")
	}
	placed := layout.docs["mon"]["placement"].(object)["hosts"].([]string)
	if !slices.Contains(placed, name) || slices.Contains(placed, "ceph-dc3-arbiter.machines.example.test") {
		t.Fatalf("placement %v", placed)
	}
	if err := workerAdmitsCore(t, layout); err != nil {
		t.Fatal(err)
	}
}

func TestCephRequestCarriesTheConfig(t *testing.T) {
	// Proves: CEPH-86
	layout, err := cephFieldsLayout(t, func(*runtime, *api.CephClusterSpec) {})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(layout.core["config"], object{}) {
		t.Fatal("a config without a declaration", layout.core["config"])
	}
	if err := workerAdmitsCore(t, layout); err != nil {
		t.Fatal("the worker refuses an empty config", err)
	}
	layout, err = cephFieldsLayout(t, func(_ *runtime, spec *api.CephClusterSpec) {
		spec.Config = &api.CephConfig{
			Global: &api.CephPoolDefaults{Size: "2", MinSize: "2"},
			OSD:    &api.CephOSDMemory{Autotune: "false", Target: "4294967296"},
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	want := object{
		"global": object{"osd_pool_default_size": "2", "osd_pool_default_min_size": "2"},
		"osd":    object{"osd_memory_target_autotune": "false", "osd_memory_target": "4294967296"},
	}
	if !reflect.DeepEqual(layout.core["config"], want) {
		t.Fatalf("config %v", layout.core["config"])
	}
	if err := workerAdmitsCore(t, layout); err != nil {
		t.Fatal("the worker refuses the config", err)
	}
	layout, err = cephFieldsLayout(t, func(_ *runtime, spec *api.CephClusterSpec) { spec.Config = &api.CephConfig{} })
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(layout.core["config"], object{}) {
		t.Fatal("an empty block must send an empty config", layout.core["config"])
	}
}
