package workspace

import (
	"errors"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
)

// Proves: GIT-6
func TestEnrollToken(t *testing.T) {
	for _, lost := range []bool{false, true} {
		store := Store{Root: t.TempDir(), Account: "operator"}
		active, err := store.Init(t.Context(), "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		expiry := time.Now().UTC().AddDate(0, 0, 90).Format(time.DateOnly)
		writes := 0
		issue := func(reserve func() error) ([]byte, error) {
			if err := reserve(); err != nil {
				return nil, err
			}
			writes++
			if lost {
				return nil, errors.New("response lost")
			}
			return []byte("issued"), nil
		}
		if err := active.EnrollToken("owner", "marker", expiry, issue); (err != nil) != lost {
			t.Fatal(err)
		}
		if active.EnrollToken("owner", "marker", expiry, issue) == nil || writes != 1 {
			t.Fatal("retried one-time issuance")
		}
		ring, err := active.Keyring()
		if err != nil {
			t.Fatal(err)
		}
		v := ring.Current("owner")
		if lost && v.ID != "" || !lost && (string(v.Parts["token"]) != "issued" || v.Expires.Format(time.DateOnly) != expiry) {
			t.Fatal("invalid stored token")
		}
	}
}

// Proves: GIT-6
func TestInstallationIsNotCheckpoint(t *testing.T) {
	state := &engine.State{Last: &engine.Operation{Command: "apply", Scope: "[null,false]", Complete: true, Commit: "current", Commits: map[string]string{"blueprint": "current"}, PendingEnrollment: []string{"owner"}}}
	CaptureCheckpoint(state)
	if state.Checkpoint != nil {
		t.Fatal("partial installation became a full checkpoint")
	}
	state.Last.PendingEnrollment = nil
	CaptureCheckpoint(state)
	if state.Checkpoint == nil {
		t.Fatal("full application lost checkpoint")
	}
}

// Proves: GIT-6
func TestTokenEnrollmentRecovery(t *testing.T) {
	active, err := (Store{Root: t.TempDir(), Account: "operator"}).Init(t.Context(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	slot := TokenEnrollment{Context: active, Name: "owner", Version: "planned", Marker: "unique"}
	read := func() Keyring {
		k, err := active.Keyring()
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	if err = slot.Reserve(); err != nil {
		t.Fatal(err)
	}
	if _, err = slot.Pending(read()); err == nil || slot.Reserve() == nil {
		t.Fatal("lost response permits another issuance")
	}
	expiry := time.Now().UTC().AddDate(0, 0, 30).Format(time.DateOnly)
	parts := map[string][]byte{"token": []byte("issued"), "id": []byte("3"), "user": []byte("2"), "expires": []byte(expiry)}
	if err = slot.Stage(parts); err != nil {
		t.Fatal(err)
	}
	k := read()
	staged, err := slot.Pending(k)
	if err != nil || string(staged["token"]) != "issued" || k.Current("owner").ID != "" || slot.Stage(parts) == nil {
		t.Fatal("staging was not private or immutable")
	}
	if err = slot.Publish(); err != nil {
		t.Fatal(err)
	}
	k = read()
	v := k.Current("owner")
	if v.ID != slot.Version || string(v.Parts["token"]) != "issued" || v.Expires.Format(time.DateOnly) != expiry || slot.Reserve() == nil || slot.Publish() == nil || len(k.Current(slot.key()).Parts["token"]) != 0 {
		t.Fatal("invalid publication or repeated enrollment")
	}
}
