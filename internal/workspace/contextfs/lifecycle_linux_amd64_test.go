//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets/localkeyring"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func deleteContext(t *testing.T, store *Store, record contexts.Record) error {
	t.Helper()
	return store.Transact(context.Background(), false, nil, func(tx contexts.Transaction) error {
		if record.Mode == contexts.Ready {
			if _, err := tx.MutationState(context.Background(), record.Name); err != nil {
				return err
			}
		}
		return tx.Delete(context.Background(), record)
	})
}

func TestExplicitRootUsesRootOwnershipByDefault(t *testing.T) {
	t.Parallel()
	if os.Geteuid() != 0 || os.Getegid() != 0 {
		t.Skip("requires namespace root with mapped user and group IDs")
	}
	for _, owner := range []Ownership{{UID: 1}, {GID: 1}} {
		t.Run(fmt.Sprintf("uid-%d-gid-%d", owner.UID, owner.GID), func(t *testing.T) {
			fixtureStore, sources := fixture(t)
			store := New(Options{Root: fixtureStore.options.Root})
			record := publish(t, store, "example", sources)
			err := filepath.WalkDir(store.options.Root, func(path string, _ fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := os.Lstat(path)
				if err != nil {
					return err
				}
				stat, ok := info.Sys().(*syscall.Stat_t)
				if !ok || stat.Uid != 0 || stat.Gid != 0 {
					return errors.New("default storage ownership is not root:root")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			reservation := filepath.Join(store.options.Root, "contexts", record.Name, "state", "reservation.json")
			if err := os.Chown(reservation, int(owner.UID), int(owner.GID)); err != nil {
				t.Fatal(err)
			}
			_, err = store.ReadInputs(context.Background(), record.Name)
			expectState(t, err)
		})
	}
}

func TestDirectNamedLayoutAndPermanentDeletion(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	record := publish(t, store, "example", sources)
	base := filepath.Join(store.options.Root, "contexts", "example")
	for _, relative := range []string{"context.yaml", "state/reservation.json", "state/mutation.json", "desired-state/revisions/" + record.Revision + "/manifest.json", "secrets"} {
		info, err := os.Stat(filepath.Join(base, relative))
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0600)
		if info.IsDir() {
			want = 0700
		}
		if info.Mode().Perm() != want {
			t.Fatalf("wrong permissions for %s", relative)
		}
	}
	if err := deleteContext(t, store, record); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(base); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("deleted context tree remains")
	}
	registry, _, err := store.View(context.Background())
	if err != nil || registry.Version != contexts.RegistryVersion || len(registry.Contexts) != 0 {
		t.Fatalf("deletion registry state: %#v %v", registry, err)
	}
	// The name is the identity, so it becomes free. What must not come back is
	// the deleted context's content.
	next := publish(t, store, "example", changedSources(sources, "version: recreated\n"))
	if next.Name != record.Name || next.Revision == record.Revision {
		t.Fatalf("recreated name inherited its predecessor's revision: %#v", next)
	}
	if _, err := os.Stat(filepath.Join(base, "desired-state", "revisions", record.Revision)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("deleted revision survived name reuse")
	}
	for _, name := range []string{"archives", "staging"} {
		if _, err := os.Stat(filepath.Join(store.options.Root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected %s directory", name)
		}
	}
}

func TestInterruptedDeletionResumesOnlyRecordedIdentity(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"before-context-unlink", "before-context-rmdir"} {
		t.Run(point, func(t *testing.T) {
			store, sources := fixture(t)
			record := publish(t, store, "example", sources)
			failed := false
			store.fail = func(name string) error {
				if name == point && !failed {
					failed = true
					return errors.New("synthetic interruption")
				}
				return nil
			}
			expectState(t, deleteContext(t, store, record))
			store.fail = nil
			registry, _, err := store.View(context.Background())
			if err != nil || len(registry.Contexts) != 1 || registry.Contexts[0].Mode != contexts.Deleting {
				t.Fatalf("pending deletion: %#v %v", registry, err)
			}
			if _, err := store.ReadInputs(context.Background(), "example"); err == nil {
				t.Fatal("deleting context remained usable")
			}
			if err := deleteContext(t, store, registry.Contexts[0]); err != nil {
				t.Fatal(err)
			}
			next := publish(t, store, "example", changedSources(sources, "version: recreated\n"))
			if next.Name != record.Name || next.Revision == record.Revision {
				t.Fatalf("resumed deletion left its predecessor's input behind: %#v", next)
			}
		})
	}
}

// A deleted name is reservable again, and its replacement is an independent
// context with a freshly created directory rather than an adopted one. The
// test holds the deleted directory open: an open descriptor keeps its inode
// allocated after the unlink, so no filesystem can hand that number to the
// replacement, and comparing identities does not depend on inode reuse.
func TestDeletedNameIsReservableAgainWithAFreshDirectory(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	record := publish(t, store, "example", sources)
	base := filepath.Join(store.options.Root, "contexts", "example")
	held, err := os.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	var before syscall.Stat_t
	if err := syscall.Fstat(int(held.Fd()), &before); err != nil {
		t.Fatal(err)
	}
	if err := deleteContext(t, store, record); err != nil {
		t.Fatal(err)
	}
	var removed syscall.Stat_t
	if err := syscall.Fstat(int(held.Fd()), &removed); err != nil {
		t.Fatal(err)
	}
	if removed.Nlink != 0 {
		t.Fatalf("deletion left the context directory linked: nlink %d", removed.Nlink)
	}
	config := contexts.Configuration{Name: "example", SecretStore: contexts.SecretStoreConfiguration{Type: "local-keyring"}}.Canonical()
	err = store.Transact(context.Background(), true, nil, func(tx contexts.Transaction) error {
		_, err := tx.Reserve(context.Background(), "example", "", config)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	registry, _, err := store.View(context.Background())
	if err != nil || len(registry.Contexts) != 1 || registry.Contexts[0].Name != "example" || registry.Contexts[0].Revision != "" {
		t.Fatalf("reserved name after deletion: %#v %v", registry, err)
	}
	var after syscall.Stat_t
	if err := syscall.Stat(base, &after); err != nil {
		t.Fatal("reused name did not create its context directory")
	}
	if after.Dev == before.Dev && after.Ino == before.Ino {
		t.Fatal("reused name adopted the deleted context's directory")
	}
	if got := registry.Contexts[0]; got.DirectoryDevice != after.Dev || got.DirectoryInode != after.Ino {
		t.Fatalf("registry records directory %d/%d, created %d/%d", got.DirectoryDevice, got.DirectoryInode, after.Dev, after.Ino)
	}
}

func TestDeletionRefusesUnknownObjectsBeforeRemovingAnything(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"unknown", "link", "hardlink", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			store, sources := fixture(t)
			record := publish(t, store, "example", sources)
			base := filepath.Join(store.options.Root, "contexts", record.Name)
			target := filepath.Join(base, "secrets", "unexpected")
			switch kind {
			case "unknown":
				if err := os.Mkdir(filepath.Join(base, "unknown"), 0700); err != nil {
					t.Fatal(err)
				}
			case "link":
				if err := os.Symlink(filepath.Join(base, "context.yaml"), target); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(filepath.Join(base, "context.yaml"), target); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := syscall.Mkfifo(target, 0600); err != nil {
					t.Fatal(err)
				}
			}
			expectState(t, deleteContext(t, store, record))
			if _, err := os.Stat(filepath.Join(base, "state", "reservation.json")); err != nil {
				t.Fatal("refused deletion removed context identity")
			}
		})
	}
}

func TestPendingInitializationDoesNotPoisonUnrelatedContexts(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	ready := publish(t, store, "ready", sources)
	config := contexts.DefaultConfiguration("pending").Canonical()
	var pending contexts.Record
	err := store.Transact(context.Background(), true, nil, func(tx contexts.Transaction) error {
		var err error
		pending, err = tx.Reserve(context.Background(), "pending", "", config)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	registry, _, err := store.View(context.Background())
	if err != nil || len(registry.Contexts) != 2 {
		t.Fatalf("pending list: %v", err)
	}
	if _, err := store.ReadInputs(context.Background(), "ready"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadInputs(context.Background(), "pending"); err == nil {
		t.Fatal("initializing context was usable")
	}
	updated := publish(t, store, "ready", sources)
	if updated.Name != ready.Name {
		t.Fatal("pending context disturbed another identity")
	}
	err = store.Transact(context.Background(), false, nil, func(tx contexts.Transaction) error {
		resumed, err := tx.Reserve(context.Background(), "pending", "", config)
		if err != nil {
			return err
		}
		if resumed.Name != pending.Name {
			t.Fatal("retry changed identity")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(store.options.Root, "contexts", "pending")
	if err := os.Rename(base, base+"-replaced"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	expectState(t, store.Transact(context.Background(), false, nil, func(tx contexts.Transaction) error {
		_, err := tx.Reserve(context.Background(), "pending", "", config)
		return err
	}))
}

func TestInitializationInterruptionReservesExactIdentity(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"after-context-reservation", "after-context-directory", "before-context-ready"} {
		t.Run(point, func(t *testing.T) {
			store, sources := fixture(t)
			ready := publish(t, store, "ready", sources)
			config := contexts.DefaultConfiguration("pending").Canonical()
			store.fail = func(name string) error {
				if name == point {
					return errors.New("synthetic initialization interruption")
				}
				return nil
			}
			err := store.Transact(context.Background(), true, nil, func(tx contexts.Transaction) error {
				record, err := tx.Reserve(context.Background(), "pending", "", config)
				if err != nil {
					return err
				}
				if _, err := tx.MutationState(context.Background(), record.Name); err != nil {
					return err
				}
				registry := tx.Registry()
				for i := range registry.Contexts {
					if registry.Contexts[i].Name == record.Name {
						registry.Contexts[i].Mode = contexts.Ready
					}
				}
				return tx.Commit(context.Background(), registry)
			})
			expectState(t, err)
			store.fail = nil
			registry, _, err := store.View(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			index := slices.IndexFunc(registry.Contexts, func(record contexts.Record) bool { return record.Name == "pending" })
			if index < 0 || registry.Contexts[index].Mode != contexts.Initializing {
				t.Fatal("interruption lost pending identity")
			}
			if _, err := store.ReadInputs(context.Background(), ready.Name); err != nil {
				t.Fatal(err)
			}
			pending := registry.Contexts[index]
			err = store.Transact(context.Background(), false, nil, func(tx contexts.Transaction) error {
				record, err := tx.Reserve(context.Background(), "pending", "", config)
				if err == nil && record.Name != pending.Name {
					t.Fatal("retry changed identity")
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The registry records the context directory's identity only after its
// reservation is written, so until then the reservation alone attributes the
// directory. A reservation write interrupted once its bytes are complete,
// whether refused or cancelled, must therefore leave it for the retry.
func TestInterruptedReservationWriteRemainsResumable(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"sync-file", "sync-directory"} {
		for _, cancelled := range []bool{false, true} {
			mode := "refused"
			if cancelled {
				mode = "cancelled"
			}
			t.Run(point+"/"+mode, func(t *testing.T) {
				store, _ := fixture(t)
				config := contexts.DefaultConfiguration("pending").Canonical()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				// The first file created after the context directory is its
				// reservation, so the interruption counts from there.
				directory, reservation, fired := false, false, false
				store.fail = func(name string) error {
					switch {
					case fired:
					case name == "after-context-directory":
						directory = true
					case directory && name == "create-file":
						reservation = true
					case reservation && name == point:
						fired = true
						if cancelled {
							cancel()
							return ctx.Err()
						}
						return errors.New("synthetic reservation interruption")
					}
					return nil
				}
				err := store.Transact(ctx, true, nil, func(tx contexts.Transaction) error {
					_, err := tx.Reserve(ctx, "pending", "", config)
					return err
				})
				if !fired || err == nil {
					t.Fatalf("the reservation write was not interrupted at %s (%v)", point, err)
				}
				store.fail = nil
				var resumed contexts.Record
				err = store.Transact(context.Background(), false, nil, func(tx contexts.Transaction) error {
					var err error
					resumed, err = tx.Reserve(context.Background(), "pending", "", config)
					return err
				})
				if err != nil {
					t.Fatalf("the retry refused the interrupted reservation: %#v", diagnostics.Of(err))
				}
				registry, _, err := store.View(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				index := slices.IndexFunc(registry.Contexts, func(record contexts.Record) bool { return record.Name == "pending" })
				if index < 0 || registry.Contexts[index] != resumed || resumed.Mode != contexts.Initializing || resumed.DirectoryInode == 0 {
					t.Fatalf("the retry did not attribute the context directory: %+v", resumed)
				}
			})
		}
	}
}

func TestEagerSecretInitializationNeedsNoDesiredInput(t *testing.T) {
	t.Parallel()
	store, _ := fixture(t)
	var ready contexts.Record
	err := store.Transact(context.Background(), true, nil, func(tx contexts.Transaction) error {
		record, err := tx.Reserve(context.Background(), "empty", "", contexts.DefaultConfiguration("empty").Canonical())
		if err != nil {
			return err
		}
		err = tx.InitializeSecrets(context.Background(), record.Name, func(area secretstore.Area) error {
			session, err := localkeyring.New().Initialize(context.Background(), secretToken(record), area, nil)
			if err != nil {
				return err
			}
			return session.Close()
		})
		if err != nil {
			return err
		}
		registry := tx.Registry()
		ready = record
		ready.Mode = contexts.Ready
		registry.Contexts[0] = ready
		return tx.Commit(context.Background(), registry)
	})
	if err != nil {
		t.Fatalf("eager initialization: %#v", err)
	}
	revisions, err := os.ReadDir(filepath.Join(store.options.Root, "contexts", "empty", "desired-state", "revisions"))
	if err != nil || len(revisions) != 0 {
		t.Fatalf("initial desired-state revision directory: %#v %v", revisions, err)
	}
	snapshot, err := store.SecretContext(context.Background(), "empty")
	if err != nil || snapshot.Context != secretToken(ready) || snapshot.SecretStoreType != "local-keyring" || len(snapshot.Inputs.Files) != 0 {
		t.Fatalf("empty snapshot: %#v %v", snapshot, err)
	}
	err = secretstore.NewAccess(store, secretstore.NewCatalog(localkeyring.New()), nil).View(context.Background(), snapshot.Context, true, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		_, err := session.Inspect(context.Background())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.ReadInputs(context.Background(), "empty")
	diagnostics := diagnostics.Of(err)
	if len(diagnostics) != 1 || diagnostics[0].Code != "context.input" || diagnostics[0].Message != "context empty has no desired state" || diagnostics[0].Remediation != "import it with bootwright context update --name empty --input-dir <dir>" {
		t.Fatalf("missing-input guidance: %#v", diagnostics)
	}
	if err := deleteContext(t, store, ready); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store.options.Root, "contexts", "empty")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("permanent delete retained context key material")
	}
}

func TestInterruptedInitializationCanBePurgedBeforeIdentityPublication(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"after-context-directory", "after-context-publish"} {
		t.Run(point, func(t *testing.T) {
			store, _ := fixture(t)
			ctx := context.Background()
			store.fail = func(name string) error {
				if name == point {
					return errors.New("interrupted init")
				}
				return nil
			}
			err := store.Transact(ctx, true, nil, func(tx contexts.Transaction) error {
				_, err := tx.Reserve(ctx, "pending", "", contexts.DefaultConfiguration("pending").Canonical())
				return err
			})
			if err == nil {
				t.Fatal("init did not interrupt")
			}
			store.fail = nil
			err = store.TransactDeletion(ctx, "pending", func(tx contexts.Transaction) error {
				for _, record := range tx.Registry().Contexts {
					if record.Name == "pending" {
						return tx.Delete(ctx, record)
					}
				}
				return errors.New("pending name lost")
			})
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			registry, _, err := store.View(ctx)
			if err != nil || len(registry.Contexts) != 0 {
				t.Fatalf("purge left registry %+v: %v", registry, err)
			}
		})
	}
}

func TestPublishedContextWithoutItsReservationIsNeverAttributed(t *testing.T) {
	t.Parallel()
	store, _ := fixture(t)
	ctx := t.Context()
	const name = "pending"
	published := filepath.Join(store.options.Root, "contexts", name)
	store.fail = func(point string) error {
		if point == string(checkpointAfterContextPublish) {
			if err := os.Remove(filepath.Join(published, "state", "reservation.json")); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	err := store.Transact(ctx, true, nil, func(tx contexts.Transaction) error {
		_, err := tx.Reserve(ctx, name, "", contexts.DefaultConfiguration(name).Canonical())
		return err
	})
	if err == nil {
		t.Fatal("initialization attributed a directory without its reservation")
	}
	if _, err := os.Stat(filepath.Join(published, "context.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("initialization populated an unproved directory: %v", err)
	}
}

func TestInitializingRecoveryNeverAdoptsAForeignFinalDirectoryOrStage(t *testing.T) {
	t.Parallel()
	for _, shape := range []string{"empty-final", "foreign-stage", "public-stage", "linked-reservation"} {
		for _, purge := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/purge-%t", shape, purge), func(t *testing.T) {
				store, _ := fixture(t)
				ctx := context.Background()
				store.fail = func(point string) error {
					if point == "after-context-reservation" {
						return errors.New("interrupted before mkdir")
					}
					return nil
				}
				_ = store.Transact(ctx, true, nil, func(tx contexts.Transaction) error {
					_, err := tx.Reserve(ctx, "pending", "", contexts.DefaultConfiguration("pending").Canonical())
					return err
				})
				store.fail = nil
				parent := filepath.Join(store.options.Root, "contexts")
				if err := os.MkdirAll(parent, 0700); err != nil {
					t.Fatal(err)
				}
				entry := filepath.Join(parent, "pending")
				if shape != "empty-final" {
					registry, _, err := store.View(ctx)
					if err != nil || len(registry.Contexts) != 1 {
						t.Fatalf("the pending reservation was not recorded: %+v (%v)", registry, err)
					}
					entry = filepath.Join(parent, initializationStagePrefix(registry.Contexts[0])+strings.Repeat("a", 32))
				}
				if err := os.Mkdir(entry, 0700); err != nil {
					t.Fatal(err)
				}
				switch shape {
				case "foreign-stage":
					if err := os.WriteFile(filepath.Join(entry, "foreign"), []byte("preserve"), 0600); err != nil {
						t.Fatal(err)
					}
				case "public-stage":
					if err := os.Chmod(entry, 0755); err != nil {
						t.Fatal(err)
					}
				case "linked-reservation":
					state := filepath.Join(entry, "state")
					if err := os.Mkdir(state, 0700); err != nil {
						t.Fatal(err)
					}
					reservation := filepath.Join(state, "reservation.json")
					if err := os.WriteFile(reservation, []byte("partial"), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Link(reservation, filepath.Join(t.TempDir(), "held")); err != nil {
						t.Fatal(err)
					}
				}
				before := snapshotRootEntries(t, store.options.Root)
				var err error
				if purge {
					err = store.TransactDeletion(ctx, "pending", func(tx contexts.Transaction) error { return tx.Delete(ctx, tx.Registry().Contexts[0]) })
				} else {
					err = store.Transact(ctx, false, nil, func(tx contexts.Transaction) error {
						_, err := tx.Reserve(ctx, "pending", "", contexts.DefaultConfiguration("pending").Canonical())
						return err
					})
				}
				if err == nil {
					t.Fatal("foreign initialization content admitted")
				}
				if !reflect.DeepEqual(before, snapshotRootEntries(t, store.options.Root)) {
					t.Fatal("refusal changed foreign content")
				}
			})
		}
	}
}
