package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func abandonFixture(t *testing.T) (Store, Context) {
	t.Helper()
	s := Store{Root: t.TempDir(), Account: "tester"}
	c, err := s.Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	id := "op-" + strings.Repeat("d", 32)
	state := &engine.State{Last: &engine.Operation{ID: id, Plan: &plan.Plan{}}, Records: map[string]engine.Record{
		"Machine/srv-01/os": {Object: "Machine/srv-01", Creator: "apply", Outcome: "unknown"},
	}}
	if err = c.Save(state); err != nil {
		t.Fatal(err)
	}
	claim := MachineClaim{Context: c.ID, Machine: "srv-01", Endpoint: "https://192.0.2.10", UUID: "uuid-1", Addresses: []string{"192.0.2.11"}}
	if err = s.TakeClaim(claim); err != nil {
		t.Fatal(err)
	}
	reserve := MachineClaim{Context: c.ID, Machine: "srv-02", Endpoint: "https://192.0.2.20", UUID: "uuid-2"}
	if err = s.ReserveHardware([]MachineClaim{reserve}); err != nil {
		t.Fatal(err)
	}
	return s, c
}

// Proves: STATE-45, STATE-83, STATE-84.
func TestAbandonUnreadableContext(t *testing.T) {
	for name, damage := range map[string][]byte{
		"corrupt": []byte("{not json"),
		"format":  []byte(`{"records":{},"last":{"id":"op-dddddddddddddddddddddddddddddddd","plan":{}}}`),
	} {
		t.Run(name, func(t *testing.T) {
			s, c := abandonFixture(t)
			if err := writeFile(filepath.Join(c.dir, "records"), damage); err != nil {
				t.Fatal(err)
			}
			if _, err := s.InspectDeletion(t.Context(), c); err == nil {
				t.Fatal("deleted a context with unreadable records")
			}
			release, err := c.HoldAll()
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			review, err := s.InspectAbandon(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			want := "records (safety.unknown-state)"
			if name == "format" {
				want = "records (state.store-format)"
			}
			if !slices.Contains(review.CannotRead, want) || len(review.Records) != 0 {
				t.Fatal("unlisted records not named", review.CannotRead)
			}
			if !slices.Equal(review.Claims, []string{"srv-01"}) || len(review.Reservations) != 1 || review.Repositories["blueprint"] == "" {
				t.Fatal("readable parts not listed", review)
			}
			stale := review
			stale.State = "changed"
			if s.Abandon(t.Context(), c, stale) == nil {
				t.Fatal("accepted another review")
			}
			if err = s.Abandon(t.Context(), c, review); err != nil {
				t.Fatal(err)
			}
			if _, err = os.Stat(c.dir); !os.IsNotExist(err) {
				t.Fatal("context directory remains", err)
			}
			if present, err := s.CheckClaims(); err != nil || present {
				t.Fatal("claims remain", err)
			}
		})
	}
}

// Proves: STATE-84.
func TestAbandonListsUnfinishedOperation(t *testing.T) {
	s, c := abandonFixture(t)
	if _, err := s.InspectDeletion(t.Context(), c); err == nil {
		t.Fatal("deleted a context that owns a Machine")
	}
	release, err := c.HoldAll()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	review, err := s.InspectAbandon(t.Context(), c)
	if err != nil || len(review.CannotRead) != 0 || !slices.Equal(review.Records, []string{"Machine/srv-01"}) || review.Unfinished == "" {
		t.Fatal(review, err)
	}
}

// Proves: STATE-84.
func TestAbandonRefusesHeldLock(t *testing.T) {
	_, c := abandonFixture(t)
	for _, lock := range []string{"operations", "records", "foreign"} {
		path := filepath.Join(c.dir, lock+".lock")
		if err := writeFile(path, nil); err != nil {
			t.Fatal(err)
		}
		held, err := c.lockFile(lock, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.HoldAll(); !errors.Is(err, contextBusy) {
			t.Error(lock, "abandoned under a live lock", err)
		}
		held.Close()
	}
	release, err := c.HoldAll()
	if err != nil {
		t.Fatal(err)
	}
	release()
}

// Proves: STATE-84, STATE-S27.
func TestAbandonBesideUnreadableClaims(t *testing.T) {
	s, c := abandonFixture(t)
	ledger := filepath.Join(s.Root, "claims.json")
	readable, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if err = writeFile(ledger, []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	release, err := c.HoldAll()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	review, err := s.InspectAbandon(t.Context(), c)
	if err != nil || !slices.Contains(review.CannotRead, "hardware claims") || len(review.Claims) != 0 {
		t.Fatal(review, err)
	}
	if err = writeFile(ledger, readable); err != nil {
		t.Fatal(err)
	}
	if err = s.Abandon(t.Context(), c, review); err == nil || !strings.HasPrefix(err.Error(), "safety.acceptance-required") {
		t.Fatal("accepted a review of a ledger that became readable", err)
	}
	if _, err = os.Stat(c.dir); err != nil {
		t.Fatal("context removed", err)
	}
	if err = writeFile(ledger, []byte(`[{"context":"x","machine":"m"}]`)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.InspectAbandon(t.Context(), c); err == nil || !strings.HasPrefix(err.Error(), "destroy.in-use") {
		t.Fatal("admitted an incomplete claim", err)
	}
}
