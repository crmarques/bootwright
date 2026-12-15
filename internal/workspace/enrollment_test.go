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
