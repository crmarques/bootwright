package providers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type mirrorBooks struct {
	books  []string
	finals []bool
	exists bool
	fail   bool
}

func (f *mirrorBooks) Local(_ context.Context, book runner.Book, variables any) ([]byte, error) {
	vars := variables.(object)
	req := vars["bootwright_ceph_replication_request"].(object)
	f.books = append(f.books, book.Path+" "+textField(req, "primary.poolObject"))
	final, _ := req["final"].(bool)
	f.finals = append(f.finals, final)
	if f.fail {
		return nil, errors.New("interrupted")
	}
	images := []object{}
	for range req["images"].([]object) {
		images = append(images, object{})
	}
	for i, image := range req["images"].([]object) {
		images[i] = object{"name": image["name"], "globalID": "", "primaryID": "", "secondaryID": "", "synced": false}
	}
	return json.Marshal(object{"evidence": object{
		"version": "ceph-replication-evidence-v1", "request": vars["bootwright_ceph_replication_digest"], "owner": "ctx", "object": "mirror",
		"primaryFSID": "fsid-east", "secondaryFSID": "fsid-west", "owned": f.exists, "exists": f.exists, "ready": false, "images": images,
	}})
}

func withdrawalFixture(f *mirrorBooks) (replication, replicationJob) {
	pair := func(pool string) object {
		return object{
			"version": "ceph-replication-v1", "object": "mirror", "mode": "image",
			"primary":   object{"scope": object{"owner": "ctx", "fsid": "fsid-east"}, "poolObject": pool},
			"secondary": object{"scope": object{"owner": "ctx", "fsid": "fsid-west"}, "poolObject": pool + "-peer"},
			"images":    []object{{"name": "disk"}},
		}
	}
	j := replicationJob{pairs: []object{pair("a"), pair("b")}, material: map[string][]byte{"primaryKnownHosts": []byte("known")}, pin: "pin"}
	return replication{cephInstall: cephInstall{local: f}, spec: &api.CephReplicationSpec{}}, j
}

// Proves: CEPH-RESOURCES-55
func TestReplicationWithdrawalRunsEachPairAndMarksTheLast(t *testing.T) {
	f := &mirrorBooks{}
	d, j := withdrawalFixture(f)
	if err := d.withdraw(t.Context(), j, engine.Record{ApprovedPin: "pin"}); err != nil {
		t.Fatal(err)
	}
	if len(f.books) != 2 || f.books[0] != "storage/replication_destroy.yml a" || f.books[1] != "storage/replication_destroy.yml b" {
		t.Fatalf("books %v", f.books)
	}
	if f.finals[0] || !f.finals[1] {
		t.Fatalf("only the last pair removes the cluster credential: %v", f.finals)
	}
	if _, set := j.pairs[1]["final"]; set {
		t.Fatal("the frozen apply request was changed")
	}
}

// Proves: CEPH-RESOURCES-55
func TestReplicationWithdrawalRefusesUnprovedState(t *testing.T) {
	d, j := withdrawalFixture(&mirrorBooks{exists: true})
	if err := d.withdraw(t.Context(), j, engine.Record{ApprovedPin: "pin"}); !errors.Is(err, unverifiedCeph) {
		t.Fatalf("records still held after the step: %v", err)
	}
	f := &mirrorBooks{}
	d, j = withdrawalFixture(f)
	if err := d.withdraw(t.Context(), j, engine.Record{ApprovedPin: "other"}); !errors.Is(err, retirementBlocked) || len(f.books) != 0 {
		t.Fatalf("a changed request must run nothing: %v %v", err, f.books)
	}
	if err := d.Remove(t.Context(), plan.Step{Action: "forget"}, engine.Record{Outcome: "retiring", Identity: "id"}); !errors.Is(err, retirementBlocked) {
		t.Fatal("only a destroy of a retiring record withdraws:", err)
	}
	if err := d.Remove(t.Context(), plan.Step{Action: "destroy"}, engine.Record{Outcome: "done", Identity: "id"}); !errors.Is(err, retirementBlocked) {
		t.Fatal("an unapproved record withdraws nothing:", err)
	}
	d, j = withdrawalFixture(&mirrorBooks{fail: true})
	if err := d.withdraw(t.Context(), j, engine.Record{ApprovedPin: "pin"}); err == nil {
		t.Fatal("an interrupted pair must fail the step")
	}
}

// Proves: CEPH-RESOURCES-55, CEPH-RESOURCES-57
func TestReplicationWithdrawalObservation(t *testing.T) {
	j := replicationJob{pin: "pin"}
	retiring := engine.Record{Outcome: "retiring", Identity: "id", Receipts: []engine.Receipt{{Kind: "CephMirrorPool"}}}
	for name, tc := range map[string]struct {
		r             engine.Record
		ready, absent bool
		handled       bool
		state         string
	}{
		"ready relation reviewed before removal":     {engine.Record{Outcome: "done", Identity: "id"}, true, false, false, ""},
		"unready relation of a done record":          {engine.Record{Outcome: "done", Identity: "id"}, false, false, false, ""},
		"retiring and fully retracted":               {retiring, false, true, true, "absent"},
		"retiring with a pair still holding records": {retiring, false, false, true, "present"},
		"retiring but never identified":              {engine.Record{Outcome: "retiring"}, false, true, false, ""},
	} {
		o, handled := resumeWithdrawal(tc.r, j, tc.ready, tc.absent)
		if handled != tc.handled || o.State != tc.state {
			t.Errorf("%s: handled %v state %q", name, handled, o.State)
		}
		if o.State == "present" && (!o.Verified || o.Identity != "id" || o.Pin != "pin" || len(o.Receipts) != 1) {
			t.Errorf("%s: a resumable relation keeps its identity: %+v", name, o)
		}
		if o.State == "absent" && !o.Stopped {
			t.Errorf("%s: absence must be stopped", name)
		}
	}
}
