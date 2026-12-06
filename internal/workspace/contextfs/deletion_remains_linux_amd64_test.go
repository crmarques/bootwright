//go:build linux && amd64

package contextfs

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

type lastDestroyStore struct {
	lifecycle.OperationStore
	records operationstore.Area
}

const lastDestroyID = "op-00000000000000000000000000000001"

func (s lastDestroyStore) Index(ctx context.Context) (operationstore.Index, error) {
	if _, _, err := s.records.Read(ctx, "index.json", operationstore.MaxIndexBytes); err != nil {
		return operationstore.Index{}, err
	}
	return operationstore.Index{Current: lastDestroyID}, nil
}

func (lastDestroyStore) ReadOperation(_ context.Context, id string) (operationstore.Operation, error) {
	return operationstore.Operation{ID: id, Verb: reconciliation.Destroy, State: reconciliation.OperationDone}, nil
}

func (lastDestroyStore) ReadPlan(context.Context, string) (reconciliation.Plan, error) {
	return reconciliation.Plan{Verb: reconciliation.Destroy, Blocks: []reconciliation.Block{{BlockDefinition: reconciliation.BlockDefinition{
		ID: "cache", Kind: "ArtifactServer", Object: "cache", Inverse: &reconciliation.Inverse{Effects: []reconciliation.LocatedEffect{
			reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.LocationController, "the cache", reconciliation.RetainedOutlivesContext),
		}},
	}}}}, nil
}

func TestTheDeletionReadsWhatTheLastDestroyLeftUnderItsLease(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	opened := 0
	store.options.Operations = func(records, logs operationstore.Area) lifecycle.OperationStore {
		opened++
		if records == nil || logs == nil {
			t.Fatal("the deletion opened no operation area")
		}
		return lastDestroyStore{records: records}
	}
	want := reconciliation.Remains{{Place: reconciliation.LocationController, Lines: []reconciliation.RemainsLine{{Object: "the cache", Location: reconciliation.LocationController, Why: "outlives this context"}}}}
	var unleased, leased reconciliation.Remains
	if err := store.TransactDeletion(ctx, record.Name, func(tx contexts.Transaction) error {
		var err error
		if unleased, err = tx.Remains(ctx, record.Name); err != nil {
			return err
		}
		if _, err := tx.MutationState(ctx, record.Name); err != nil {
			return err
		}
		if _, err := tx.Remains(ctx, "another"); err == nil {
			t.Fatal("the deletion transaction read another context's Remains")
		}
		leased, err = tx.Remains(ctx, record.Name)
		return err
	}); err != nil {
		t.Fatalf("%#v", diagnostics.Of(err))
	}
	if unleased != nil || opened != 1 || !reflect.DeepEqual(leased, want) {
		t.Fatalf("the deletion read %+v before its lease and %+v under it, opening %d stores", unleased, leased, opened)
	}
}

type ownedDeletionStore struct{ lastDestroyStore }

func (ownedDeletionStore) BlockStates(context.Context, string, reconciliation.Plan) (reconciliation.BlockStates, error) {
	return reconciliation.BlockStates{"cache": reconciliation.BlockDone}, nil
}

func (ownedDeletionStore) Block(context.Context, string, string) (operationstore.BlockRecord, error) {
	return operationstore.BlockRecord{}, nil
}

func (ownedDeletionStore) LostBlockRecords(context.Context, string, reconciliation.Plan) ([]string, error) {
	return nil, nil
}

func TestOwnedObjectsReadsUnderTheHeldLease(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	store, record := lifecycleFixture(t)
	opened := 0
	store.options.Operations = func(records, _ operationstore.Area) lifecycle.OperationStore {
		opened++
		return ownedDeletionStore{lastDestroyStore: lastDestroyStore{records: records}}
	}
	want := []contexts.OwnedObject{{Kind: "ArtifactServer", Name: "cache", Life: "retained"}}
	err := store.TransactDeletion(ctx, record.Name, func(tx contexts.Transaction) error {
		if objects, err := tx.OwnedObjects(ctx, record.Name); err == nil || objects != nil || opened != 0 {
			t.Fatalf("inventory before the lease = %+v (%v), opened %d stores", objects, err, opened)
		}
		if _, err := tx.MutationState(ctx, record.Name); err != nil {
			return err
		}
		if _, err := tx.OwnedObjects(ctx, "another"); err == nil {
			t.Fatal("inventory read crossed the named context")
		}
		objects, err := tx.OwnedObjects(ctx, record.Name)
		if err != nil || !reflect.DeepEqual(objects, want) || opened != 1 {
			t.Fatalf("inventory under the lease = %+v (%v), opened %d stores", objects, err, opened)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
