package providers

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
)

type checkpointRecorder struct {
	saved map[string]map[string][]byte
	order []string
}

func (c *checkpointRecorder) Outputs(key, version string) (map[string][]byte, error) {
	return c.saved[key+"@"+version], nil
}

func (c *checkpointRecorder) SaveOutputs(key, version string, parts map[string][]byte) error {
	if c.saved == nil {
		c.saved = map[string]map[string][]byte{}
	}
	c.order = append(c.order, key+"@"+version)
	c.saved[key+"@"+version] = parts
	return nil
}

func (c *checkpointRecorder) render() string {
	var b strings.Builder
	for _, key := range c.order {
		b.WriteString(key + "\n")
		parts := c.saved[key]
		for _, name := range slices.Sorted(maps.Keys(parts)) {
			b.WriteString("  " + name + "=" + string(parts[name]) + "\n")
		}
	}
	return b.String()
}

// Live contexts hold these records. Their keys, versions and bytes never move.
const installCheckpointGolden = `OpenShiftCluster/hub/boot@creator-1-request
  Machine/m0=machine-0
  Machine/m1=machine-1
  identity=1111111111111111111111111111111111111111111111111111111111111111
  imageIdentity=2222222222222222222222222222222222222222222222222222222222222222
  imageSHA256=3333333333333333333333333333333333333333333333333333333333333333
  root/Machine/m0={"volumeProof":"44","serialNumber":"S0","wwn":"0x5000","model":"disk","sizeBytes":1024,"blank":true}
OpenShiftCluster/hub/completed@creator-1-request
  installer-state=state
  kubeadmin-password=password
  kubeconfig=config
OpenShiftCluster/hub/verified@creator-1-request
  cluster=cluster-id
  members=members
  owner=owner-uid
  pin=approved-pin
  versionUID=version-uid
OpenShiftCluster/hub/clean@creator-1-request
  cluster=cluster-id
  members=members
  owner=owner-uid
  pin=approved-pin
  versionUID=version-uid
`

func writeInstallCheckpoints(t *testing.T, journal replayJournal, id string, r engine.Record) {
	t.Helper()
	anchor := installAttempt(r)
	root, err := json.Marshal(inspectedDisk{VolumeProof: "44", Serial: "S0", WWN: "0x5000", Model: "disk", Size: 1024, Blank: true})
	if err != nil {
		t.Fatal(err)
	}
	proof := bootIntent{identity: strings.Repeat("1", 64), imageSHA256: strings.Repeat("3", 64), imageIdentity: strings.Repeat("2", 64)}
	proof.machines = map[string]string{"Machine/m0": "machine-0", "Machine/m1": "machine-1"}
	proof.roots = map[string][]byte{"Machine/m0": root}
	if err := saveBootIntent(journal, id, anchor, proof); err != nil {
		t.Fatal(err)
	}
	if err := journal.SaveOutputs(id+"/completed", anchor, map[string][]byte{"installer-state": []byte("state"), "kubeconfig": []byte("config"), "kubeadmin-password": []byte("password")}); err != nil {
		t.Fatal(err)
	}
	clean := installProof{pin: r.ApprovedPin, cluster: "cluster-id", owner: "owner-uid", versionUID: "version-uid", members: "members"}
	if err := saveVerifiedProof(journal, id, anchor, clean); err != nil {
		t.Fatal(err)
	}
	if err := saveCleanProof(journal, id, anchor, clean); err != nil {
		t.Fatal(err)
	}
}

// Proves: OPENSHIFT-17
func TestInstallCheckpointGolden(t *testing.T) {
	r := engine.Record{Creator: "creator", Attempt: 3, Request: "request", ApprovedPin: "approved-pin"}
	var journal checkpointRecorder
	writeInstallCheckpoints(t, &journal, "OpenShiftCluster/hub", r)
	if got := journal.render(); got != installCheckpointGolden {
		t.Fatalf("install checkpoints moved:\n%s", got)
	}
}

func TestInstallCheckpointReaders(t *testing.T) {
	r := engine.Record{Creator: "creator", Attempt: 3, Request: "request", ApprovedPin: "approved-pin"}
	var journal checkpointRecorder
	writeInstallCheckpoints(t, &journal, "OpenShiftCluster/hub", r)
	anchor := installAttempt(r)
	boot, err := readBootIntent(&journal, "OpenShiftCluster/hub", anchor)
	if err != nil || !boot.recorded() || boot.imageSHA256 != strings.Repeat("3", 64) || boot.imageIdentity != strings.Repeat("2", 64) || len(boot.machines) != 2 || boot.machines["Machine/m1"] != "machine-1" {
		t.Fatalf("boot intent: %+v %v", boot, err)
	}
	if root, ok := boot.root("Machine/m0"); !ok || root.Serial != "S0" || root.Size != 1024 {
		t.Fatalf("root: %+v", root)
	}
	if _, ok := boot.root("Machine/m1"); ok {
		t.Fatal("accepted a missing root")
	}
	for _, read := range []func(replayJournal, string, string) (installProof, error){readCleanProof, readVerifiedProof} {
		p, err := read(&journal, "OpenShiftCluster/hub", anchor)
		if err != nil || !p.stored || p.pin != "approved-pin" || p.cluster != "cluster-id" || p.owner != "owner-uid" || p.versionUID != "version-uid" || p.members != "members" {
			t.Fatalf("proof: %+v %v", p, err)
		}
	}
	missing, err := readCleanProof(&journal, "OpenShiftCluster/other", anchor)
	if err != nil || missing.stored {
		t.Fatal("an absent clean proof must read as not stored")
	}
	if empty, _ := readBootIntent(&journal, "OpenShiftCluster/other", anchor); empty.recorded() {
		t.Fatal("an absent boot intent must not be recorded")
	}
}
