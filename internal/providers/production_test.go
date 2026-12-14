package providers

import (
	"encoding/json"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestErasureRequiresCompleteCoverage(t *testing.T) {
	root := inspectedDisk{Serial: "root", WWN: "0x5000000000000001", Size: 8192}
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{OnRemoval: "metadataClear"}, DataDisks: []api.DataDisk{{SerialNumber: "other", SizeBytes: 8192, OnRemoval: "retain"}}}
	targets, err := eraseTargets(hw, root)
	if err != nil || len(targets) != 1 {
		t.Fatal(err, targets)
	}
	macs := []string{"00:00:5e:00:53:01"}
	const version = "physical-erase-v1"
	disk := object{"serialNumber": root.Serial, "sizeBytes": root.Size, "method": "metadataClear", "wwn": root.WWN, "deviceName": "/dev/disk/by-id/wwn-" + root.WWN, "written": root.Size, "verified": root.Size}
	receipt := object{"version": version, "request": "hash", "state": "complete", "originalAttempt": "op/node/1", "uuid": "uuid", "macs": macs, "targets": []object{disk}}
	check := func() bool {
		raw, _ := json.Marshal(object{"evidence": object{"version": version, "request": "hash", "prepared": true, "removed": true, "receipt": receipt}})
		complete, e := verifyErasure(raw, "hash", "op/node/1", "uuid", macs, targets)
		return complete && e == nil
	}
	if !check() {
		t.Fatal("complete read-back refused")
	}
	disk["verified"] = 4096
	if check() {
		t.Fatal("accepted short read")
	}
	disk["verified"] = root.Size
	receipt["originalAttempt"] = "other/node/1"
	if check() {
		t.Fatal("accepted stale completion")
	}
	hw.DataDisks[0].SerialNumber = root.Serial
	if _, e := eraseTargets(hw, root); e == nil {
		t.Fatal("aliased retained disk")
	}
}

func TestFencedRetry(t *testing.T) {
	now := time.Now()
	s := plan.Step{ID: "Machine/test", Action: "allocate", Request: "req"}
	r := engine.Record{Outcome: "unknown", Attempt: 1, Request: "req", Creator: "creator", Operation: "op", ApprovedPin: "pin", StopRequired: true, ObservedAt: now}
	proof := workerStop{Context: "owner", Step: s.ID, Operation: "op", Attempt: 1, Request: "req", Pin: "pin", Stopped: true, Checked: now, Expires: now.Add(time.Minute)}
	if !proof.valid(now, "owner", s, r) || proof.valid(proof.Expires, "owner", s, r) || !absentAllocation(s, r, "pin").RetrySafe || absentAllocation(s, r, "other").RetrySafe {
		t.Fatal("worker scope")
	}
	r.Outcome = "retiring"
	r.RetirementAttempt = 2
	r.RetirementPin = "remove"
	if proof.valid(now, "owner", s, r) {
		t.Fatal("apply proof released retirement")
	}
	proof.Attempt, proof.Pin = 2, "remove"
	if !proof.valid(now, "owner", s, r) {
		t.Fatal("retirement proof refused")
	}
	r.Outcome = "unknown"
	proof.Attempt, proof.Pin = 1, "pin"
	r.Attempt++
	if proof.valid(now, "owner", s, r) {
		t.Fatal("stale worker evidence")
	}
	live := object{"health": "HEALTH_OK", "owned": true, "partial": true, "exists": true, "ready": false, "removed": false, "incarnation": "one", "fsid": "fsid"}
	if !resumableCeph(live, r, "pin", "req") {
		t.Fatal("owned resume")
	}
	for _, key := range []string{"health", "owned", "partial", "incarnation", "fsid", "ready", "removed"} {
		prior := live[key]
		delete(live, key)
		if resumableCeph(live, r, "pin", "req") {
			t.Fatal("missing evidence", key)
		}
		live[key] = prior
	}
	r.Receipts = []engine.Receipt{{Kind: "VirtualMachine", UID: "vm"}}
	if absentAllocation(s, r, "pin").RetrySafe {
		t.Fatal("recreated a recorded VM")
	}
}

func TestCephRetirementPins(t *testing.T) {
	now := time.Now()
	host := object{"name": "node", "machine": "m", "devices": []object{{"serial": "one", "sizeBytes": int64(8192)}}}
	s := plan.Step{ID: "CephCluster/test", Request: "req"}
	r := engine.Record{Identity: "fs", Creator: "op", Request: "req", Outcome: "done", Receipts: []engine.Receipt{{Kind: "CephDaemon", Name: "osd.0", UID: "node", Basis: "fs"}, {Kind: "CephDisk", Name: "m/one", UID: "8192/", Basis: "fs"}}}
	p := clusterClearance{Step: s.ID, Request: s.Request, Identity: "fs", Inventory: digest(r.Receipts), Context: "owner", Checked: now, Expires: now.Add(time.Minute), WritersHeld: true, ConsumersStopped: true, RecoveryVerified: true, Exclusive: true}
	if _, e := purgeHost(host, r); e != nil || !p.valid(now, "owner", s, r) {
		t.Fatal(e)
	}
	r.Receipts[1].UID = "4096/"
	if _, e := purgeHost(host, r); e == nil || p.valid(now, "owner", s, r) {
		t.Fatal("accepted substituted disk")
	}
	for _, kind := range []string{"PersistentVolumeClaim", "ObjectBucketClaim", "StorageCluster", "Application", "MirrorPeer", "DRPolicy", "DRCluster", "DRPlacementControl", "DataProtectionApplication", "BackupSchedule", "Restore", "MultiClusterHub", "GitOpsCluster", "Placement"} {
		if !protectedStorageKind(kind) {
			t.Fatal(kind)
		}
	}
}

func TestRetirementGrantCheckpoint(t *testing.T) {
	g := engine.GrantRotation{OldIDs: map[string]int64{"reader": 1, "writer": 2}, NewIDs: map[string]int64{"reader": 3, "writer": 4}, Retired: map[string]int64{"reader": 1}}
	if !validRetirement(g) {
		t.Fatal("valid reader retirement")
	}
	g.Retired["reader"] = 4
	if validRetirement(g) {
		t.Fatal("replacement grant in retirement receipt")
	}
}

func TestCephChildrenBoundToFSID(t *testing.T) {
	const parent = "CephCluster/a"
	const bucket = "CephObjectBucket/a"
	state := &engine.State{Records: map[string]engine.Record{parent: {Identity: "fs"}}}
	for id, fsid := range map[string]string{bucket: "fs", "CephObjectBucket/b": "elsewhere", "CephReplication/r": "fs"} {
		state.Records[id] = engine.Record{Object: id, Creator: "op", Identity: "resource", Outcome: "done", Receipts: []engine.Receipt{{Kind: "CephResource", Basis: fsid, Name: id, UID: "native"}}}
	}
	if ids, e := OwnedCephResources(parent, state); e != nil || len(ids) != 1 || ids[0] != bucket {
		t.Fatal(ids, e)
	}
	r := state.Records[bucket]
	r.Creator = ""
	state.Records[bucket] = r
	if _, e := OwnedCephResources(parent, state); e == nil {
		t.Fatal("adopted resource selected")
	}
}

func TestServiceReviewCoversInstalledDependents(t *testing.T) {
	steps := []plan.Step{{ID: "direct", Needs: []string{"Secret/key"}}, {ID: "indirect", Needs: []string{"direct"}}}
	records := map[string]engine.Record{}
	for _, s := range steps {
		records[s.ID] = engine.Record{Identity: s.ID, Needs: s.Needs, Outcome: "done"}
	}
	if _, e := serviceConsumers("Secret/key", steps[:1], records); e == nil {
		t.Fatal("omitted installed consumer")
	}
	consumers, e := serviceConsumers("Secret/key", steps, records)
	if e != nil || len(consumers) != 2 {
		t.Fatal(consumers, e)
	}
	now := time.Now()
	review := serviceReview{Context: "owner", Secret: "key", Previous: "v1", Next: "v2", OldGrant: "a", NewGrant: "b", Overlap: true, Copy: "offline", Checked: now, Expires: now.Add(time.Minute), Consumers: map[string]string{"direct": "direct", "indirect": "indirect"}}
	change := engine.TrustTransition{Previous: "v1", Next: "v2", Consumers: consumers}
	if !review.matches(now, "owner", "key", change) || review.matches(review.Expires, "owner", "key", change) {
		t.Fatal("review validity")
	}
	consumers["indirect"] = "replacement"
	if review.matches(now, "owner", "key", change) {
		t.Fatal("stale consumer identity")
	}
}
