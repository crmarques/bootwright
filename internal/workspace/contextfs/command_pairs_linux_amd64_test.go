//go:build linux && amd64

package contextfs

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/logview"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// pairWait is the bound each pair injects for the root lock, lease and read
// waits, short against the production bounds and long against a refusal at
// once on a loaded host.
const pairWait = 1500 * time.Millisecond

// pairStores are the two commands of a pair on one root: first holds, second
// meets it, each naming its own verb.
func pairStores(t *testing.T, first, second string) (*Store, *Store, contexts.Record) {
	t.Helper()
	store, sources := fixture(t)
	record := publish(t, store, "example", sources)
	publish(t, store, "other", sources)
	publishControllerState(t, store, syntheticControllerState(t))
	winner, loser := as(store, first), as(store, second)
	for _, s := range []*Store{winner, loser} {
		s.rootWait, s.leaseWait, s.readWait = pairWait, pairWait, pairWait
	}
	return winner, loser, record
}

func admit(store *Store, name string) error {
	return store.AdmitLifecycle(context.Background(), name, func(lifecycle.View) error { return nil }, func(lifecycle.Transaction) error { return nil })
}

func observe(store *Store, name string) error {
	return store.RunLifecycle(context.Background(), name, func(lifecycle.RunView) error { return nil })
}

func read(store *Store, name string) error {
	return store.ReadLifecycle(context.Background(), name, func(lifecycle.View) error { return nil })
}

func history(store *Store, name string) error {
	return store.ReadHistory(context.Background(), name, "", func(lifecycle.ContextIdentity, contexts.SelectionHistory, operationstore.Area, lifecycle.JournalRead) error {
		return nil
	})
}

// refusedNaming requires context.busy at once, naming the first command.
func refusedNaming(t *testing.T, first string, run func() error) {
	t.Helper()
	started := time.Now()
	message := busyMessage(t, run())
	if waited := time.Since(started); waited >= pairWait {
		t.Errorf("the second command refused after %v instead of at once", waited)
	}
	if !strings.Contains(message, "bootwright "+first+" (pid ") {
		t.Errorf("the refusal %q does not name the %s holding the lock", message, first)
	}
}

// runsBeside requires the second command to run at once beside the first.
func runsBeside(t *testing.T, run func() error) {
	t.Helper()
	started := time.Now()
	if err := run(); err != nil {
		t.Fatalf("the second command refused: %#v", diagnostics.Of(err))
	}
	if waited := time.Since(started); waited >= pairWait {
		t.Errorf("the second command waited %v beside a lock it does not need", waited)
	}
}

// waitsOut requires the second command to wait for a first that releases
// within the bound, then succeed.
func waitsOut(t *testing.T, release func(), run func() error) {
	t.Helper()
	timer := time.AfterFunc(pairWait/2, release)
	defer timer.Stop()
	started := time.Now()
	if err := run(); err != nil {
		t.Fatalf("the second command did not wait out a short hold: %#v", diagnostics.Of(err))
	}
	if waited := time.Since(started); waited < pairWait/4 {
		t.Errorf("the second command ran after %v, while the first still held its lock", waited)
	}
}

// refusedPastTheBound requires context.busy only after the injected wait,
// naming the first command.
func refusedPastTheBound(t *testing.T, first string, run func() error) {
	t.Helper()
	started := time.Now()
	message := busyMessage(t, run())
	if waited := time.Since(started); waited < pairWait {
		t.Errorf("the second command refused after %v, before its wait of %v", waited, pairWait)
	}
	if !strings.Contains(message, "bootwright "+first+" (pid ") {
		t.Errorf("the refusal %q does not name the %s holding the lock", message, first)
	}
}

// rootPublication holds the root lock exclusively the way a short
// publication of the first command does, until the returned release.
func rootPublication(t *testing.T, store *Store) func() {
	return holding(t, func(held func()) error {
		return store.Transact(context.Background(), false, nil, func(contexts.Transaction) error { held(); return nil })
	})
}

// TestTheThirteenCommandPairs pins each pair of the audit 009 X3 table as
// this package decides it: which lock decides, who waits and for how long,
// who refuses, and that the loser's context.busy names the first command.
func TestTheThirteenCommandPairs(t *testing.T) {
	t.Parallel()
	for _, pair := range []struct {
		name          string
		first, second string
		check         func(t *testing.T, first, second *Store, record contexts.Record)
	}{
		{"apply + apply", "apply", "apply", func(t *testing.T, first, second *Store, record contexts.Record) {
			defer holdLease(t, first)()
			refusedNaming(t, "apply", func() error { return admit(second, record.Name) })
		}},
		{"apply + destroy", "apply", "destroy", func(t *testing.T, first, second *Store, record contexts.Record) {
			defer holdLease(t, first)()
			refusedNaming(t, "apply", func() error { return admit(second, record.Name) })
		}},
		{"apply + status", "apply", "status", func(t *testing.T, first, second *Store, record contexts.Record) {
			defer holdLease(t, first)()
			runsBeside(t, func() error { return read(second, record.Name) })
			waitsOut(t, rootPublication(t, first), func() error { return read(second, record.Name) })
		}},
		{"apply + status --history", "apply", "status --history", func(t *testing.T, first, second *Store, record contexts.Record) {
			defer holdLease(t, first)()
			runsBeside(t, func() error { return history(second, record.Name) })
			waitsOut(t, rootPublication(t, first), func() error { return history(second, record.Name) })
		}},
		{"apply + diff", "apply", "diff", func(t *testing.T, first, second *Store, record contexts.Record) {
			release := holdLease(t, first)
			runsBeside(t, func() error { return read(second, record.Name) })
			refusedNaming(t, "apply", func() error { return observe(second, record.Name) })
			release()
			sealed := sealedBundleFixture(t, first, record)
			if err := second.RunLifecycle(context.Background(), record.Name, func(view lifecycle.RunView) error {
				publication := rootPublication(t, first)
				defer publication()
				timer := time.AfterFunc(pairWait/2, publication)
				defer timer.Stop()
				area, err := view.Controller().OpenBundle(context.Background(), sealed)
				if err != nil {
					return err
				}
				if area == nil {
					return state("missing sealed bundle")
				}
				return area.Verify(context.Background())
			}); err != nil {
				t.Fatalf("an observing diff refused an apply's short root publication: %#v", diagnostics.Of(err))
			}
		}},
		{"apply + logs --follow", "apply", "logs --follow", func(t *testing.T, first, second *Store, record contexts.Record) {
			release := holdLease(t, first)
			if !mutating(t, second) {
				t.Error("the logs probe did not see the apply holding the lease")
			}
			release()
			if mutating(t, second) {
				t.Error("the logs probe saw a writer after the apply released the lease")
			}
			defer rootPublication(t, first)()
			started := time.Now()
			err := second.ReadLogs(context.Background(), record.Name, func(logview.View) error { return nil })
			requireBusy(t, err, "a logs poll beside a root publication")
			if waited := time.Since(started); waited >= pairWait {
				t.Errorf("the logs poll refused after %v instead of at once", waited)
			}
		}},
		{"apply + context update", "apply", "context update", func(t *testing.T, first, second *Store, record contexts.Record) {
			defer holdLease(t, first)()
			refusedNaming(t, "apply", func() error {
				return second.Transact(context.Background(), false, nil, func(tx contexts.Transaction) error {
					_, err := tx.MutationState(context.Background(), record.Name)
					return err
				})
			})
		}},
		{"apply + context delete", "apply", "context delete", func(t *testing.T, first, second *Store, record contexts.Record) {
			defer holdLease(t, first)()
			refusedNaming(t, "apply", func() error {
				return second.Transact(context.Background(), false, nil, func(tx contexts.Transaction) error {
					if _, err := tx.MutationState(context.Background(), record.Name); err != nil {
						return err
					}
					return tx.Delete(context.Background(), record)
				})
			})
		}},
		{"apply + machine power", "apply", "machine power", func(t *testing.T, first, second *Store, record contexts.Record) {
			release := holdLease(t, first)
			refusedNaming(t, "apply", func() error { return observe(second, record.Name) })
			release()
			power := holdBounded(t, second)
			waitsOut(t, power, func() error {
				return first.AwaitLifecycle(context.Background(), record.Name, func(lifecycle.Transaction) error { return nil })
			})
			power = holdBounded(t, second)
			defer power()
			refusedPastTheBound(t, "machine power", func() error {
				return first.AwaitLifecycle(context.Background(), record.Name, func(lifecycle.Transaction) error { return nil })
			})
		}},
		{"apply + cluster update-admin-creds", "apply", "cluster update-admin-creds", func(t *testing.T, first, second *Store, record contexts.Record) {
			defer holdLease(t, first)()
			refusedNaming(t, "apply", func() error { return mutate(second) })
		}},
		{"apply + secret set", "apply", "secret set", func(t *testing.T, first, second *Store, record contexts.Record) {
			defer holdLease(t, first)()
			refusedNaming(t, "apply", func() error {
				return second.MutateSecrets(context.Background(), secretToken(record), func(secretstore.Area) error { return nil })
			})
		}},
		{"destroy + destroy", "destroy", "destroy", func(t *testing.T, first, second *Store, record contexts.Record) {
			defer holdLease(t, first)()
			refusedNaming(t, "destroy", func() error { return admit(second, record.Name) })
		}},
		{"two contexts, one host", "context update", "apply", func(t *testing.T, first, second *Store, _ contexts.Record) {
			runsBeside(t, func() error { return read(second, "other") })
			waitsOut(t, rootPublication(t, first), func() error {
				return second.MutateLifecycle(context.Background(), "other", func(lifecycle.Transaction) error { return nil })
			})
			waitsOut(t, rootPublication(t, first), func() error { return read(second, "other") })
			release := rootPublication(t, first)
			defer release()
			refusedPastTheBound(t, "context update", func() error {
				return second.MutateLifecycle(context.Background(), "other", func(lifecycle.Transaction) error { return nil })
			})
			refusedPastTheBound(t, "context update", func() error { return read(second, "other") })
		}},
	} {
		t.Run(pair.name, func(t *testing.T) {
			t.Parallel()
			first, second, record := pairStores(t, pair.first, pair.second)
			pair.check(t, first, second, record)
		})
	}
}
