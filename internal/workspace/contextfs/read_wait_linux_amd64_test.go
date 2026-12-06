//go:build linux && amd64

package contextfs

import (
	"context"
	"syscall"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/logview"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// readsOf are the read entry points that wait briefly for the root lock: a
// lifecycle read, the registry view, the controller read and an inspection.
func readsOf(store *Store) map[string]func() error {
	ctx := context.Background()
	return map[string]func() error{
		"ReadLifecycle": func() error {
			return store.ReadLifecycle(ctx, "example", func(lifecycle.View) error { return nil })
		},
		"View": func() error { _, _, err := store.View(ctx); return err },
		"ReadController": func() error {
			return store.ReadController(ctx, "", func(prerequisites.StorageView) error { return nil })
		},
		"Inspect": func() error {
			return store.Inspect(ctx, "", func(contexts.Transaction) error { return nil })
		},
	}
}

// A read waits out a short exclusive publication on the root, up to the read
// wait, and refuses context.busy only when the root stays held past it.
func TestAReadWaitsOutAShortRootPublication(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	for name, read := range readsOf(store) {
		release := holdRoot(t, store, syscall.LOCK_EX)
		timer := time.AfterFunc(rootHold, release)
		started := time.Now()
		err := read()
		waited := time.Since(started)
		timer.Stop()
		release()
		if err != nil || waited < rootHold/2 {
			t.Fatalf("%s beside a short publication = %#v after %v", name, diagnostics.Of(err), waited)
		}
	}
	store.readWait = rootHold
	for name, read := range readsOf(store) {
		release := holdRoot(t, store, syscall.LOCK_EX)
		started := time.Now()
		err := read()
		waited := time.Since(started)
		release()
		requireBusy(t, err, name+" past the read wait")
		if waited < rootHold {
			t.Fatalf("%s refused after %v, before its read wait of %v", name, waited, rootHold)
		}
	}
}

// A logs poll still refuses at once while the root is held exclusively: log
// following skips that poll and counts it.
func TestALogsPollStillRefusesAtOnce(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	release := holdRoot(t, store, syscall.LOCK_EX)
	defer release()
	started := time.Now()
	err := store.ReadLogs(context.Background(), "example", func(logview.View) error { return nil })
	requireBusy(t, err, "a logs poll beside the exclusive root lock")
	if waited := time.Since(started); waited >= rootHold {
		t.Fatalf("the logs poll refused after %v instead of at once", waited)
	}
}

// A bounded run's bundle access holds the shared root lock only for the
// access, and waits out a short exclusive publication for it.
func TestABoundedRunsBundleAccessWaitsOutAShortRootPublication(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	sealed := sealedBundleFixture(t, store, record)
	if err := store.RunLifecycle(ctx, record.Name, func(view lifecycle.RunView) error {
		release := holdRoot(t, store, syscall.LOCK_EX)
		defer release()
		timer := time.AfterFunc(rootHold, release)
		defer timer.Stop()
		area, err := view.Controller().OpenBundle(ctx, sealed)
		if err != nil {
			return err
		}
		if area == nil {
			return state("missing sealed bundle")
		}
		return area.Verify(ctx)
	}); err != nil {
		t.Fatalf("the bounded run's bundle access refused a short publication: %#v", diagnostics.Of(err))
	}
}
