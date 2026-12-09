//go:build linux && amd64

package localkeyring

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

// Staging the bytes a binding pins again makes that version current with no
// new version, and every version a binding still pins is kept; bytes equal to
// no candidate publish nothing.
func TestReselectKeepsEveryPinnedVersionAcrossAnInterruptedPublication(t *testing.T) {
	h := newIntegrationStore(t)
	credential := declaration("credential", "opaque", "contextStore")
	first, second, other := opaque("first"), opaque("second"), opaque("other")
	defer first.Clear()
	defer second.Clear()
	defer other.Clear()
	var pinned, moved secretstore.Version
	steps := []func(secretstore.StoreSession) error{
		func(session secretstore.StoreSession) error {
			versions, err := session.PutBatch(context.Background(), []secretstore.Put{{Declaration: credential, Material: first}})
			if err == nil {
				pinned = versions[0]
			}
			return err
		},
		func(session secretstore.StoreSession) error {
			_, err := session.Bind(context.Background(), []secretstore.BoundInput{{Declaration: credential, Version: pinned.ID, Material: first}})
			return err
		},
		func(session secretstore.StoreSession) error {
			versions, err := session.PutBatch(context.Background(), []secretstore.Put{{Declaration: credential, Material: second}})
			if err == nil {
				moved = versions[0]
			}
			return err
		},
		func(session secretstore.StoreSession) error {
			_, err := session.Bind(context.Background(), []secretstore.BoundInput{{Declaration: credential, Version: moved.ID, Material: second}})
			return err
		},
	}
	for _, step := range steps {
		if err := h.mutate(step); err != nil {
			t.Fatal(err)
		}
	}
	inspect := func() secretstore.Snapshot {
		t.Helper()
		var snapshot secretstore.Snapshot
		if err := h.view(func(session secretstore.StoreSession) error {
			var err error
			snapshot, err = session.Inspect(context.Background())
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	run := func(material func(secretstore.StoreSession) (bool, error)) bool {
		t.Helper()
		var done bool
		if err := h.mutate(func(session secretstore.StoreSession) error {
			var err error
			done, err = material(session)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return done
	}
	versions := len(inspect().Versions)
	if run(func(session secretstore.StoreSession) (bool, error) {
		return session.(secretstore.Reselector).Reselect(context.Background(), "credential", []string{pinned.ID, moved.ID}, other)
	}) {
		t.Fatal("bytes equal to no pinned version were reselected")
	}
	record, reservations := h.storeRecord(), h.reserved()
	killed := &stagedThenKilledArea{root: h.secretsRoot()}
	ctx := t.Context()
	err := h.workspace.MutateSecrets(ctx, h.context, func(area secretstore.Area) error {
		killed.Area = area
		session, err := h.implementation.Open(ctx, h.context, killed, readTestSelector(t, area), nil)
		if err != nil {
			return err
		}
		defer session.Close()
		_, err = session.(secretstore.Reselector).Reselect(ctx, "credential", []string{pinned.ID}, first)
		return err
	})
	if err == nil || killed.staged == "" || !bytes.Equal(record, h.storeRecord()) || !slices.Equal(reservations, h.reserved()) {
		t.Fatal("interrupting reselect before publishing moved the selector or its reservations")
	}
	if !run(func(session secretstore.StoreSession) (bool, error) {
		return session.(secretstore.Reselector).Reselect(context.Background(), "credential", []string{pinned.ID, moved.ID}, first)
	}) {
		t.Fatal("the bytes a binding pins were not reselected")
	}
	snapshot := inspect()
	current, _ := currentVersionOf(snapshot, "credential")
	if current != pinned.ID || len(snapshot.Versions) != versions {
		t.Fatalf("the reselect left %s current over %d versions, want %s over %d", current, len(snapshot.Versions), pinned.ID, versions)
	}
	for _, id := range []string{pinned.ID, moved.ID} {
		if !slices.ContainsFunc(snapshot.Versions, func(version secretstore.Version) bool { return version.ID == id }) {
			t.Fatalf("the reselect collected %s, which a binding still pins", id)
		}
	}
}

func currentVersionOf(snapshot secretstore.Snapshot, name string) (string, bool) {
	for _, current := range snapshot.Current {
		if current.Name == name {
			return current.Version, true
		}
	}
	return "", false
}
