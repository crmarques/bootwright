//go:build linux && amd64

package main

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/workspace/contextfs"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// The context repository the command wires reads, under the deletion's lease,
// what the context's last done destroy left, through the same operation store
// every lifecycle read uses, so a context deletion after a destroy names it.
func TestTheWiredRepositoryNamesWhatTheLastDestroyLeft(t *testing.T) {
	t.Parallel()
	walkSkip(t, "lab-rhel+provided-time")
	engine := walkOf(t, "lab-rhel+provided-time")
	engine.applyWhole()
	planned, _ := engine.previewDestroy()
	engine.stopMachines(planned.PowerOff)
	result, _, err := engine.destroyOnce(planned)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || len(result.Remains) == 0 {
		t.Fatalf("the destroy ends %+v with Remains %+v: %+v", result.Receipt, result.Remains, diagnostics.Of(err))
	}
	options := repositoryOptions(processDependencies{})
	options.Root, options.Owner = engine.root, &contextfs.Ownership{UID: uint32(os.Getuid()), GID: uint32(os.Getgid())}
	var remains reconciliation.Remains
	ctx := context.Background()
	if err := contextfs.New(options).TransactDeletion(ctx, engine.name, func(tx contexts.Transaction) error {
		if _, err := tx.MutationState(ctx, engine.name); err != nil {
			return err
		}
		var err error
		remains, err = tx.Remains(ctx, engine.name)
		return err
	}); err != nil {
		t.Fatalf("%+v", diagnostics.Of(err))
	}
	if !reflect.DeepEqual(remains, result.Remains) {
		t.Fatalf("the deletion reads the Remains %+v, the destroy named %+v", remains, result.Remains)
	}
}
