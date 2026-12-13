package providers

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
)

func TestObjectKeyBounds(t *testing.T) {
	for _, v := range []string{"a", strings.Repeat("~", 128), "A/1+=!?"} {
		if !fitsObjectKey([]byte(v)) {
			t.Fatal("valid key refused")
		}
	}
	for _, v := range []string{"", strings.Repeat("a", 129), "a b", "abc\n", "é", "a<", "b>", "a&"} {
		if fitsObjectKey([]byte(v)) {
			t.Fatal("unfit key accepted")
		}
	}
}

func TestObjectChangeReceipts(t *testing.T) {
	for _, action := range []string{"object-user", "object-bucket"} {
		t.Run(action, func(t *testing.T) {
			l := cephLayout{core: object{"fsid": "fsid"}}
			field, id := "displayName", "CephObjectUser/uploader"
			if action == "object-bucket" {
				field, id = "policy", "CephObjectBucket/uploads"
			}
			body := object{field: "before", "gateway": "store"}
			j := cephJob{units: []nativeUnit{l.unit(action, body)}}
			before := j.objectChange()
			result := engine.Observation{State: "present", Verified: true, Pin: "pin"}
			live := object{"fsid": "fsid", "resource": object{"id": "native"}, "objectConfig": before.config.UID}
			observed, err := before.observe(id, live, result, engine.Record{})
			if err != nil || len(observed.Receipts) != 2 || !observed.Verified {
				t.Fatal(observed, err)
			}
			prior := engine.Record{Identity: observed.Identity, Outcome: "done", Receipts: observed.Receipts}
			body[field] = "after"
			after := j.objectChange()
			preview, err := after.observe(id, live, result, prior)
			if err != nil || !preview.LiveDrift || preview.Verified || preview.Identity != prior.Identity {
				t.Fatal(preview, err)
			}
			body["gateway"] = "other"
			if j.objectChange().prior(prior) {
				t.Fatal("accepted change to gateway")
			}
			body["gateway"] = "store"
			live["objectConfig"] = "unrecorded"
			if _, err = after.observe(id, live, result, prior); err == nil {
				t.Fatal("accepted foreign configuration")
			}
			if err = after.authorize(j, prior); err != nil || textField(body, "previous.id") != "native" || textField(body, "previous.config") != before.config.UID {
				t.Fatal("missing precondition", err)
			}
			prior.Outcome = "unknown"
			prior.ApprovedPin = "pin"
			pending := object{"objectPending": true, "exists": true, "partial": true, "removed": false, "health": "HEALTH_OK", "resource": object{"id": "native"}}
			if !after.pending(pending, prior, "pin") || after.pending(pending, prior, "other") {
				t.Fatal("resume requires the approved input")
			}
			pending["resource"] = object{"id": "different"}
			if after.pending(pending, prior, "pin") {
				t.Fatal("resumed a replacement")
			}
			live["objectConfig"] = before.config.UID
			retry, err := after.observe(id, live, result, prior)
			if err != nil || retry.State != "partial" || !retry.Stopped || !retry.RetrySafe {
				t.Fatal("cannot resume interrupted update", err)
			}
			live["objectConfig"] = after.config.UID
			done, err := after.observe(id, live, result, prior)
			if err != nil || !done.Verified || done.Identity != prior.Identity || done.Receipts[1] != after.config {
				t.Fatal(done, err)
			}
			live["resource"] = object{"id": "new"}
			if got, err := after.observe(id, live, result, prior); err != nil || got.State != "foreign" {
				t.Fatal("adopted replacement", got, err)
			}
		})
	}
}

func TestCephCapacity(t *testing.T) {
	for _, member := range []string{"subvolume", "rbd"} {
		body := object{"sizeBytes": 1024, "pool": "data"}
		job := cephJob{units: []nativeUnit{{request: object{"action": member, member: body}}}}
		path := ""
		if member == "subvolume" {
			path = "/volumes/_nogroup/data/id"
		}
		live := object{"fsid": "cluster", "resource": object{"id": "id", "path": path}, "capacityBytes": "1024"}
		base := engine.Observation{State: "present", Verified: true, Pin: "pin"}
		first, err := job.objectChange().observe(member, live, base, engine.Record{})
		if err != nil || !first.Verified {
			t.Fatal(first, err)
		}
		r := engine.Record{Identity: first.Identity, Receipts: first.Receipts, Outcome: "done"}
		body["sizeBytes"] = 2048
		change := job.objectChange()
		o, err := change.observe(member, live, base, r)
		if err != nil || !o.LiveDrift || o.Verified || o.Identity != r.Identity {
			t.Fatal("capacity drift", o, err)
		}
		if err = change.authorize(job, r); err != nil || textField(body, "previous.config") != "1024" || textField(body, "previous.id") != "id" {
			t.Fatal("approval", err)
		}
		live["resizePending"] = true
		if _, err := change.observe(member, live, base, r); err == nil {
			t.Fatal("unapproved resize accepted")
		}
		r.Outcome = "unknown"
		if o, err = change.observe(member, live, base, r); err != nil || !o.RetrySafe || o.State != "partial" {
			t.Fatal("interrupted resize", o, err)
		}
		live["resizePending"], live["capacityBytes"] = false, "2048"
		if o, err = change.observe(member, live, base, r); err != nil || !o.Verified || o.Identity != first.Identity {
			t.Fatal("readback", o, err)
		}
		body["sizeBytes"] = 512
		if member == "rbd" && job.objectChange().authorize(job, r) != changeNotPossible {
			t.Fatal("shrink accepted")
		}
		body["pool"] = "changed"
		if job.objectChange().authorize(job, r) == nil {
			t.Fatal("pool changed")
		}
	}
}
