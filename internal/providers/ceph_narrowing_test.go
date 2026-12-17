package providers

import (
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
)

// Proves: CEPH-91
func TestCephNarrowingNamesDroppedAlgorithms(t *testing.T) {
	r := engine.Record{Outcome: "done", Identity: "fsid-1", Request: "req", ApprovedPin: "pin"}
	plain := engine.Observation{State: "present", Verified: true, Identity: "fsid-1", Pin: "pin"}
	live := object{"sshNarrowing": object{"dropped": object{"KexAlgorithms": []any{"mlkem768x25519-sha256"}}}}
	o := pendingChanges(plain, r, "store", live, false)
	want := "cephadm's SSH sessions of CephCluster/store leave out what the image's AsyncSSH lacks: KexAlgorithms mlkem768x25519-sha256"
	if o.State != "present" || !o.Verified || o.LiveDrift || o.Note != want {
		t.Fatal("a narrowed cluster plans nothing and names the left-out algorithms", o)
	}
	if o := pendingChanges(plain, r, "store", object{"sshNarrowing": object{"dropped": object{}}}, false); o.Note != "" || !o.Verified {
		t.Fatal("a narrowed cluster that drops nothing needs no note", o)
	}
	if o := pendingChanges(plain, r, "store", live, true); !o.LiveDrift || o.Verified || o.Note != "Narrow the listener sources of CephCluster/store" {
		t.Fatal("listener drift keeps its own update", o)
	}
	interrupted := r
	interrupted.Outcome = "unknown"
	if again := pendingChanges(plain, interrupted, "store", live, true); again.State != "partial" || !again.Stopped || !again.RetrySafe {
		t.Fatal("an interrupted listener change must resume", again)
	}
}
