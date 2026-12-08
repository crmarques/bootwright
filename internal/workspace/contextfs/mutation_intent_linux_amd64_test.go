//go:build linux && amd64

package contextfs

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestPublishingEvidenceRequiresTheRecordExactlyOneGenerationAfterTheHeldOne(t *testing.T) {
	store, record := lifecycleFixture(t)
	path := filepath.Join(store.options.Root, "contexts", record.Name, "state", "mutation.json")
	initial := reconciliation.InitialMutationRecord()
	held, err := initial.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	replaceFile(t, path, held)
	intentID := "op-00000000000000000000000000000001"
	intent, err := initial.Advance(intentID, reconciliation.Evidence{
		Operation: reconciliation.MutationPending,
		Ownership: reconciliation.OwnershipRetained,
	})
	if err != nil {
		t.Fatal(err)
	}
	intentBytes, err := intent.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	skipped := intent
	skipped.Generation++
	skippedBytes, err := skipped.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	respelled := []byte(`{"version":1,"operation":"pending","ownership":"retained"}` + "\n")
	for name, data := range map[string][]byte{
		"a skipped generation":                  skippedBytes,
		"the held generation":                   held,
		"an old-format record":                  respelled,
		"a record without its trailing newline": bytes.TrimSuffix(intentBytes, []byte("\n")),
		"nothing":                               nil,
	} {
		if err := store.MutateLifecycle(t.Context(), record.Name, func(scope lifecycle.Transaction) error {
			if err := scope.PublishEvidence(t.Context(), data); err == nil {
				t.Errorf("%s was published", name)
			}
			if !bytes.Equal(scope.Evidence(), held) {
				t.Errorf("%s changed the evidence this transaction holds", name)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if stored, err := os.ReadFile(path); err != nil || !bytes.Equal(stored, held) {
			t.Fatalf("%s changed the durable record to %q (%v)", name, stored, err)
		}
	}
	if err := store.MutateLifecycle(t.Context(), record.Name, func(scope lifecycle.Transaction) error {
		if err := scope.PublishEvidence(t.Context(), intentBytes); err != nil {
			return err
		}
		if err := scope.PublishEvidence(t.Context(), intentBytes); err == nil {
			t.Error("republishing the same next record published it twice")
		}
		if err := scope.PublishEvidence(t.Context(), held); err == nil {
			t.Error("a later transaction step replaced the intent with its predecessor")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, intentBytes) {
		t.Fatalf("wrong durable record after the rejected writes: %q, want %q", stored, intentBytes)
	}
	if err := store.MutateLifecycle(t.Context(), record.Name, func(scope lifecycle.Transaction) error {
		if err := scope.PublishEvidence(t.Context(), intentBytes); err == nil {
			t.Error("a stale predecessor republished the record in a later transaction")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if stored, err := os.ReadFile(path); err != nil || !bytes.Equal(stored, intentBytes) {
		t.Fatalf("the stale republication changed the durable record to %q (%v)", stored, err)
	}
}

func TestPublishingEvidenceOverUnreadableBytesStartsAfterTheInitialGeneration(t *testing.T) {
	store, record := lifecycleFixture(t)
	path := filepath.Join(store.options.Root, "contexts", record.Name, "state", "mutation.json")
	initial := reconciliation.InitialMutationRecord()
	second, err := initial.Advance("op-00000000000000000000000000000001", reconciliation.Evidence{Operation: reconciliation.MutationPending, Ownership: reconciliation.OwnershipRetained})
	if err != nil {
		t.Fatal(err)
	}
	third, err := second.Advance(second.OperationID, reconciliation.Evidence{Operation: reconciliation.MutationApplied, Ownership: reconciliation.OwnershipRetained})
	if err != nil {
		t.Fatal(err)
	}
	encoded := map[string][]byte{}
	for name, record := range map[string]reconciliation.MutationRecord{"initial": initial, "second": second, "third": third} {
		data, err := record.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		encoded[name] = data
	}
	unreadable := []byte("not a mutation record\n")
	replaceFile(t, path, unreadable)
	for _, refused := range []string{"initial", "third"} {
		if err := store.MutateLifecycle(t.Context(), record.Name, func(scope lifecycle.Transaction) error {
			if err := scope.PublishEvidence(t.Context(), encoded[refused]); err == nil {
				t.Errorf("the %s generation replaced unreadable evidence", refused)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if stored, err := os.ReadFile(path); err != nil || !bytes.Equal(stored, unreadable) {
			t.Fatalf("the %s generation changed unreadable evidence to %q (%v)", refused, stored, err)
		}
	}
	if err := store.MutateLifecycle(t.Context(), record.Name, func(scope lifecycle.Transaction) error {
		return scope.PublishEvidence(t.Context(), encoded["second"])
	}); err != nil {
		t.Fatal(err)
	}
	if stored, err := os.ReadFile(path); err != nil || !bytes.Equal(stored, encoded["second"]) {
		t.Fatalf("the generation after the initial one was not published: %q (%v)", stored, err)
	}
}
