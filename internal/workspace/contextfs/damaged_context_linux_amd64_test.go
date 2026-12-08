//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation/contextguard"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// damagedPair publishes the ready contexts alpha and beta and returns their
// records.
func damagedPair(t *testing.T) (*Store, contexts.Record, contexts.Record) {
	t.Helper()
	store, sources := fixture(t)
	return store, publish(t, store, "alpha", sources), publish(t, store, "beta", sources)
}

// damage removes one entry of a context, as an operator's hand or a failing
// disk does.
func damage(t *testing.T, store *Store, entry string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(store.options.Root, entry)); err != nil {
		t.Fatal(err)
	}
}

// loosen gives one entry of a context the mode an operator's chmod leaves,
// which the store refuses to open.
func loosen(t *testing.T, store *Store, entry string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(filepath.Join(store.options.Root, entry), mode); err != nil {
		t.Fatal(err)
	}
}

// rewrite replaces one file of a context in place, keeping its mode, owner and
// link count, as a partial restore of other content does.
func rewrite(t *testing.T, store *Store, entry string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(store.options.Root, entry), []byte("version: other\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

// overgrow extends one file of a context past the manifest limit, sparsely.
func overgrow(t *testing.T, store *Store, entry string) {
	t.Helper()
	if err := os.Truncate(filepath.Join(store.options.Root, entry), maxManifest+1); err != nil {
		t.Fatal(err)
	}
}

// revisionEntry is the path of beta's selected revision, or of one file in it.
func revisionEntry(beta contexts.Record, name ...string) string {
	return filepath.Join(append([]string{"contexts", beta.Name, "desired-state", "revisions", beta.Revision}, name...)...)
}

// damageRows are the nine ways one ready context's mapping fails its proof,
// each with the entry relative to the state root, the cause it names and its
// exit: the purge only for an entry it can remove.
func damageRows() []struct {
	name, exit, cause string
	entry             func(contexts.Record) string
	damage            func(*testing.T, *Store, string)
} {
	const purge = "bootwright context delete --name beta --purge"
	unsafe := detachRemediation("beta")
	return []struct {
		name, exit, cause string
		entry             func(contexts.Record) string
		damage            func(*testing.T, *Store, string)
	}{
		{"directory removed", "bootwright context delete --name beta --purge --allow-orphans", "no such file or directory",
			func(contexts.Record) string { return "contexts/beta" }, damage},
		{"configuration removed", purge, "no such file or directory",
			func(contexts.Record) string { return "contexts/beta/context.yaml" }, damage},
		{"reservation removed", "bootwright context delete --name beta --purge --allow-orphans", "no such file or directory",
			func(contexts.Record) string { return "contexts/beta/state/reservation.json" }, damage},
		{"revision removed", purge, "no such file or directory",
			func(beta contexts.Record) string { return revisionEntry(beta) }, damage},
		{"configuration inconsistent", purge, "persisted context configuration is inconsistent",
			func(contexts.Record) string { return "contexts/beta/context.yaml" }, rewrite},
		{"manifest beyond its limit", purge, "manifest exceeds its byte limit",
			func(beta contexts.Record) string { return revisionEntry(beta, "manifest.json") }, overgrow},
		{"configuration readable by others", unsafe, "state file type, owner, permissions, links or size is unsafe",
			func(contexts.Record) string { return "contexts/beta/context.yaml" },
			func(t *testing.T, store *Store, entry string) { loosen(t, store, entry, 0644) }},
		{"revision searchable by others", unsafe, "state directory type, owner, permissions or device is unsafe",
			func(beta contexts.Record) string { return revisionEntry(beta) },
			func(t *testing.T, store *Store, entry string) { loosen(t, store, entry, 0755) }},
		{"manifest readable by others", unsafe, "manifest handle is unsafe",
			func(beta contexts.Record) string { return revisionEntry(beta, "manifest.json") },
			func(t *testing.T, store *Store, entry string) { loosen(t, store, entry, 0644) }},
	}
}

// reserveFor runs one lifecycle mutation of a context that reserves a host key.
func reserveFor(ctx context.Context, store *Store, name string) error {
	return store.MutateLifecycle(ctx, name, func(tx lifecycle.Transaction) error {
		return tx.Reserve(ctx, []infrastructureservices.HostReservation{{Context: name, Kind: "substrate-machine", Service: name, Keys: []string{"unit:bootwright-" + name}}})
	})
}

// A damaged context is its own fault domain: the store lists it with its
// damage, every command naming it refuses with the damage, naming the entry
// relative to the state root and the kernel's answer or the store's own
// refusal, never the root's absolute path, with that damage's exit, and every
// command naming a healthy context beside it runs.
func TestADamagedContextIsNamedEverywhere(t *testing.T) {
	t.Parallel()
	for _, row := range damageRows() {
		t.Run(row.name, func(t *testing.T) {
			store, alpha, beta := damagedPair(t)
			publishControllerState(t, store, syntheticControllerState(t))
			entry := row.entry(beta)
			row.damage(t, store, entry)
			ctx := context.Background()
			want := "context beta cannot be verified: " + entry + ": " + row.cause
			registry, damaged, err := store.View(ctx)
			if err != nil || len(registry.Contexts) != 2 || len(damaged) != 1 {
				t.Fatalf("view = %+v %+v (%#v)", registry.Contexts, damaged, diagnostics.Of(err))
			}
			if got := damaged[0]; got.Scope != contexts.ContextDamage || got.Subject != "beta" || got.Entry != entry || got.Code != "context.state" || got.Message != want || !strings.Contains(got.Exit, row.exit) {
				t.Fatalf("beta's damage = %+v, want %q naming %q", got, want, row.exit)
			}
			_, inputs := store.ReadInputs(ctx, alpha.Name)
			_, secret := store.SecretContext(ctx, alpha.Name)
			read := store.ReadLifecycle(ctx, alpha.Name, func(lifecycle.View) error { return nil })
			mutation := reserveFor(ctx, store, alpha.Name)
			_, deletion, purged := purge(ctx, store, alpha)
			for name, err := range map[string]error{"inputs": inputs, "secret context": secret, "lifecycle read": read, "lifecycle mutation": mutation, "deletion state": deletion, "deletion": purged} {
				if err != nil {
					t.Fatalf("%s of alpha beside a damaged beta refused: %#v", name, diagnostics.Of(err))
				}
			}
			_, inputs = store.ReadInputs(ctx, beta.Name)
			_, secret = store.SecretContext(ctx, beta.Name)
			read = store.ReadLifecycle(ctx, beta.Name, func(lifecycle.View) error { return nil })
			mutation = reserveFor(ctx, store, beta.Name)
			for name, err := range map[string]error{"inputs": inputs, "secret context": secret, "lifecycle read": read, "lifecycle mutation": mutation} {
				reported := diagnostics.Of(err)
				if len(reported) != 1 || reported[0].Code != "context.state" || reported[0].Message != want || !strings.Contains(reported[0].Remediation, row.exit) {
					t.Fatalf("%s of beta refused with %v %#v, want %q naming %q", name, err, reported, want, row.exit)
				}
				if strings.Contains(reported[0].Message+reported[0].Remediation, store.options.Root) {
					t.Fatalf("%s names the state root: %#v", name, reported)
				}
			}
			if !strings.Contains(row.exit, "--purge") && strings.Contains(damaged[0].Exit, "--purge") {
				t.Fatalf("damage the purge refuses names the purge: %+v", damaged[0])
			}
		})
	}
}

// Evidence removed from a ready context's present directory reads as empty,
// which no guard reads, so the orphan acknowledgement deletes the context, and
// evidence that reappears after that reading refuses the deletion, which then
// removes nothing. An initializing context, whose init writes its evidence
// first, still refuses evidence it cannot find.
func TestEvidenceAbsentFromAReadyContextReadsEmpty(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _, beta := damagedPair(t)
	mutation := filepath.Join("contexts", beta.Name, "state", "mutation.json")
	directory := filepath.Join(store.options.Root, "contexts", beta.Name)
	damage(t, store, mutation)
	expectState(t, store.TransactDeletion(ctx, beta.Name, func(tx contexts.Transaction) error {
		if data, err := tx.MutationState(ctx, beta.Name); err != nil || data == nil || len(data) != 0 {
			t.Fatalf("absent evidence read as %q (%v)", data, err)
		}
		writePrivate(t, filepath.Join(store.options.Root, mutation), []byte(pristineMutation))
		return tx.Delete(ctx, beta)
	}))
	if _, err := os.Stat(directory); err != nil {
		t.Fatalf("the refused deletion removed the context (%v)", err)
	}
	damage(t, store, mutation)
	if err := store.TransactDeletion(ctx, beta.Name, func(tx contexts.Transaction) error {
		if _, err := tx.MutationState(ctx, beta.Name); err != nil {
			return err
		}
		return tx.Delete(ctx, beta)
	}); err != nil {
		t.Fatalf("the deletion over absent evidence refused: %#v", diagnostics.Of(err))
	}
	if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the deleted context remains (%v)", err)
	}
	initializing, sources := fixture(t)
	if err := initializing.Transact(ctx, true, sources.Roots, func(tx contexts.Transaction) error {
		record, err := tx.Reserve(ctx, "gamma", sources.Roots[0], contexts.DefaultConfiguration("gamma").Canonical())
		if err != nil {
			return err
		}
		damage(t, initializing, filepath.Join("contexts", record.Name, "state", "mutation.json"))
		_, err = tx.MutationState(ctx, record.Name)
		return err
	}); err == nil {
		t.Fatal("an initializing context read evidence it cannot find")
	}
}

// purge runs the deletion of one context over its scoped transaction as the
// service does: it reads its mutation state, then releases and deletes.
func purge(ctx context.Context, store *Store, record contexts.Record) ([]string, error, error) {
	var released []string
	var state error
	err := store.TransactDeletion(ctx, record.Name, func(tx contexts.Transaction) error {
		_, state = tx.MutationState(ctx, record.Name)
		if state != nil && !errors.Is(state, contexts.ErrLostContext) {
			return state
		}
		keys, err := tx.HostReservations(ctx, record.Name)
		if err != nil {
			return err
		}
		released = keys
		return tx.Delete(ctx, record)
	})
	return released, state, err
}

func requireOnlyAlpha(t *testing.T, store *Store, alpha contexts.Record) {
	t.Helper()
	registry, _, err := store.View(context.Background())
	if err != nil || len(registry.Contexts) != 1 || registry.Contexts[0] != alpha {
		t.Fatalf("after the purge the store holds %+v (%v)", registry.Contexts, err)
	}
	if _, err := store.ReadInputs(context.Background(), alpha.Name); err != nil {
		t.Fatalf("alpha's input no longer reads: %#v", diagnostics.Of(err))
	}
}

// claimForBeta binds the controller to beta and reserves one host key for it,
// so that beta's deletion must republish the controller record, and returns the
// key and a count of what the controller record still holds for beta.
func claimForBeta(t *testing.T, store *Store, beta contexts.Record) ([]string, func() (int, int)) {
	t.Helper()
	ctx := context.Background()
	keys := []string{"unit:bootwright-beta"}
	scope := prerequisites.SetupContext{Name: beta.Name, Revision: beta.Revision, Machine: "controller"}
	value := syntheticControllerState(t)
	hostDigest, err := value.Host.PrivateDigest()
	if err != nil {
		t.Fatal(err)
	}
	value.Bindings = []prerequisites.ControllerBinding{{Context: beta.Name, Machine: scope.Machine, HostDigest: hostDigest}}
	publishControllerState(t, store, value)
	if err := store.MutateLifecycle(ctx, beta.Name, func(tx lifecycle.Transaction) error {
		return tx.Reserve(ctx, []infrastructureservices.HostReservation{{Context: beta.Name, Kind: "substrate-machine", Service: "beta", Keys: keys}})
	}); err != nil {
		t.Fatalf("reserving for beta failed: %#v", diagnostics.Of(err))
	}
	claims := func() (bindings, reservations int) {
		t.Helper()
		if err := store.ReadController(ctx, "", func(view prerequisites.StorageView) error {
			bindings = len(slices.DeleteFunc(slices.Clone(view.State.Bindings), func(binding prerequisites.ControllerBinding) bool { return binding.Context != beta.Name }))
			reservations = len(slices.DeleteFunc(slices.Clone(view.State.Reservations), func(reservation infrastructureservices.HostReservation) bool { return reservation.Context != beta.Name }))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return bindings, reservations
	}
	if bindings, reservations := claims(); bindings != 1 || reservations != 1 {
		t.Fatalf("the fixture holds %d bindings and %d reservations for beta", bindings, reservations)
	}
	return keys, claims
}

// The purge of a damaged context verifies every other context and runs over
// exactly that one: a context whose evidence is readable is deleted as any
// other, a missing or inconsistent entry included, a lost directory is refused
// as lost and then abandoned with its claims, an entry the store refuses to
// open refuses the purge too, and another damaged context stays listed as
// damaged.
func TestThePurgeOfADamagedContextRunsOverExactlyThatContext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("configuration removed", func(t *testing.T) {
		store, alpha, beta := damagedPair(t)
		damage(t, store, "contexts/beta/context.yaml")
		if _, state, err := purge(ctx, store, beta); state != nil || err != nil {
			t.Fatalf("the purge refused: %#v %#v", diagnostics.Of(state), diagnostics.Of(err))
		}
		if _, err := os.Lstat(filepath.Join(store.options.Root, "contexts", "beta")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the purged directory remains (%v)", err)
		}
		requireOnlyAlpha(t, store, alpha)
	})
	for name, row := range map[string]struct {
		entry  func(contexts.Record) string
		damage func(*testing.T, *Store, string)
	}{
		"configuration inconsistent": {func(contexts.Record) string { return "contexts/beta/context.yaml" }, rewrite},
		"revision removed":           {func(beta contexts.Record) string { return revisionEntry(beta) }, damage},
		"manifest beyond its limit":  {func(beta contexts.Record) string { return revisionEntry(beta, "manifest.json") }, overgrow},
	} {
		t.Run(name, func(t *testing.T) {
			store, alpha, beta := damagedPair(t)
			row.damage(t, store, row.entry(beta))
			if _, state, err := purge(ctx, store, beta); state != nil || err != nil {
				t.Fatalf("the purge refused: %#v %#v", diagnostics.Of(state), diagnostics.Of(err))
			}
			requireOnlyAlpha(t, store, alpha)
		})
	}
	// An unsafe entry refuses purge and names the acknowledged detachment exit.
	for name, row := range map[string]struct {
		entry string
		mode  os.FileMode
	}{
		"configuration readable by others": {"contexts/beta/context.yaml", 0644},
		"revision searchable by others":    {"", 0755},
		"manifest readable by others":      {"manifest.json", 0644},
	} {
		t.Run(name, func(t *testing.T) {
			store, _, beta := damagedPair(t)
			entry := row.entry
			if !strings.HasPrefix(entry, "contexts/") {
				entry = revisionEntry(beta, row.entry)
			}
			loosen(t, store, entry, row.mode)
			if _, state, err := purge(ctx, store, beta); !errors.Is(state, contexts.ErrUnprovedContextDirectory) || err == nil {
				t.Fatal("the purge ran over an entry the store refuses to open")
			}
			registry, damaged, err := store.View(ctx)
			if err != nil || len(registry.Contexts) != 2 || len(damaged) != 1 || damaged[0].Subject != beta.Name || damaged[0].Exit != detachRemediation(beta.Name) {
				t.Fatalf("after the refused purge the store lists %+v %+v (%#v)", registry.Contexts, damaged, diagnostics.Of(err))
			}
		})
	}
	t.Run("directory removed", func(t *testing.T) {
		store, alpha, beta := damagedPair(t)
		keys, claims := claimForBeta(t, store, beta)
		damage(t, store, "contexts/beta")
		released, state, err := purge(ctx, store, beta)
		reported := diagnostics.Of(state)
		if !errors.Is(state, contexts.ErrLostContext) || len(reported) != 1 || reported[0].Code != "context.unsafe-delete" ||
			reported[0].Message != "context beta has lost its directory (contexts/beta: no such file or directory), so what it owned cannot be listed" ||
			!strings.Contains(reported[0].Remediation, "bootwright context delete --name beta --purge --allow-orphans") {
			t.Fatalf("the lost directory's mutation state = %v %#v", state, reported)
		}
		if err != nil || !slices.Equal(released, keys) {
			t.Fatalf("the abandonment released %v (%#v)", released, diagnostics.Of(err))
		}
		if bindings, reservations := claims(); bindings != 0 || reservations != 0 {
			t.Fatalf("the abandoned context still holds %d bindings and %d reservations", bindings, reservations)
		}
		requireOnlyAlpha(t, store, alpha)
	})
	t.Run("directory removed, abandonment interrupted", func(t *testing.T) {
		store, alpha, beta := damagedPair(t)
		keys, claims := claimForBeta(t, store, beta)
		damage(t, store, "contexts/beta")
		interrupted := errors.New("synthetic refusal before the controller record's rename")
		fired := false
		store.fail = func(point string) error {
			if point != string(checkpointBeforeControllerRename) || fired {
				return nil
			}
			fired = true
			return interrupted
		}
		_, state, err := purge(ctx, store, beta)
		store.fail = nil
		if !fired || err == nil || !errors.Is(state, contexts.ErrLostContext) {
			t.Fatalf("the injected refusal fired=%t: %v %#v", fired, err, diagnostics.Of(err))
		}
		registry, _, err := store.View(ctx)
		if err != nil {
			t.Fatalf("an interrupted abandonment blocks the store: %#v", diagnostics.Of(err))
		}
		recorded := slices.IndexFunc(registry.Contexts, func(record contexts.Record) bool { return record.Name == beta.Name })
		if recorded < 0 || registry.Contexts[recorded].Mode != contexts.Deleting {
			t.Fatalf("the interrupted abandonment left %+v, want beta recorded as deleting", registry.Contexts)
		}
		if bindings, reservations := claims(); bindings != 1 || reservations != 1 {
			t.Fatalf("the refused republication dropped %d bindings and %d reservations", 1-bindings, 1-reservations)
		}
		var released []string
		if err := store.TransactDeletion(ctx, beta.Name, func(tx contexts.Transaction) error {
			deleting := tx.Registry().Contexts[slices.IndexFunc(tx.Registry().Contexts, func(record contexts.Record) bool { return record.Name == beta.Name })]
			reserved, err := tx.HostReservations(ctx, beta.Name)
			if err != nil {
				return err
			}
			released = reserved
			return tx.Delete(ctx, deleting)
		}); err != nil {
			t.Fatalf("the resumed deletion refused: %#v", diagnostics.Of(err))
		}
		if !slices.Equal(released, keys) {
			t.Fatalf("the resumed deletion released %v, want %v", released, keys)
		}
		if bindings, reservations := claims(); bindings != 0 || reservations != 0 {
			t.Fatalf("the resumed deletion left %d bindings and %d reservations", bindings, reservations)
		}
		requireOnlyAlpha(t, store, alpha)
	})
	t.Run("reservation removed", func(t *testing.T) {
		store, _, beta := damagedPair(t)
		damage(t, store, "contexts/beta/state/reservation.json")
		_, state, err := purge(ctx, store, beta)
		reported := diagnostics.Of(err)
		if state == nil || len(reported) != 1 || reported[0].Code != "context.state" ||
			reported[0].Message != "context beta cannot be verified: contexts/beta/state/reservation.json: no such file or directory" ||
			!errors.Is(state, contexts.ErrUnreadableEvidence) ||
			!strings.Contains(reported[0].Remediation, "--purge --allow-orphans") {
			t.Fatalf("the purge over a missing reservation = %v %#v", err, reported)
		}
	})
	t.Run("container removed", func(t *testing.T) {
		store, sources := fixture(t)
		beta := publish(t, store, "beta", sources)
		damage(t, store, "contexts")
		_, state, err := purge(ctx, store, beta)
		reported := diagnostics.Of(err)
		if errors.Is(state, contexts.ErrLostContext) || len(reported) != 1 || reported[0].Code != "context.state" ||
			reported[0].Message != "context beta cannot be verified: contexts: no such file or directory" ||
			reported[0].Remediation != restoreStoreRemediation {
			t.Fatalf("the purge without a contexts container = %v %#v", err, reported)
		}
	})
	t.Run("another context damaged", func(t *testing.T) {
		store, _, beta := damagedPair(t)
		damage(t, store, "contexts/beta/context.yaml")
		damage(t, store, "contexts/alpha/context.yaml")
		if _, state, err := purge(ctx, store, beta); state != nil || err != nil {
			t.Fatalf("the purge of beta beside a damaged alpha refused: %#v %#v", diagnostics.Of(state), diagnostics.Of(err))
		}
		registry, damaged, err := store.View(ctx)
		if err != nil || len(registry.Contexts) != 1 || len(damaged) != 1 || !strings.HasPrefix(damaged[0].Message, "context alpha cannot be verified: contexts/alpha/context.yaml") {
			t.Fatalf("after beta's purge the store lists %+v %+v (%#v)", registry.Contexts, damaged, diagnostics.Of(err))
		}
	})
	t.Run("scope", func(t *testing.T) {
		store, alpha, beta := damagedPair(t)
		refusals := map[string]error{}
		err := store.TransactDeletion(ctx, beta.Name, func(tx contexts.Transaction) error {
			_, refusals["publish"] = tx.Publish(ctx, beta.Name, "", checkpointSources(store.options.Root, "version: next\n"), contexts.SelectionSummary{})
			_, refusals["reserve"] = tx.Reserve(ctx, "gamma", "", contexts.DefaultConfiguration("gamma").Canonical())
			_, refusals["configuration"] = tx.Configuration(ctx, beta.Name)
			refusals["secrets"] = tx.InitializeSecrets(ctx, beta.Name, func(secretstore.Area) error { return nil })
			refusals["commit"] = tx.Commit(ctx, tx.Registry())
			_, refusals["other mutation state"] = tx.MutationState(ctx, alpha.Name)
			_, refusals["other reservations"] = tx.HostReservations(ctx, alpha.Name)
			refusals["other deletion"] = tx.Delete(ctx, alpha)
			refusals["unleased deletion"] = tx.Delete(ctx, beta)
			return nil
		})
		if err != nil {
			t.Fatalf("the deletion transaction failed: %#v", diagnostics.Of(err))
		}
		for name, refusal := range refusals {
			if reported := diagnostics.Of(refusal); len(reported) != 1 || reported[0].Code != "context.state" {
				t.Fatalf("%s inside beta's deletion = %v %#v", name, refusal, reported)
			}
		}
		registry, _, err := store.View(ctx)
		if err != nil || len(registry.Contexts) != 2 {
			t.Fatalf("the refused calls changed the store: %+v (%v)", registry.Contexts, err)
		}
	})
}

func TestPurgeWithoutAReservationRequiresAcknowledgementAndDirectoryBirth(t *testing.T) {
	t.Parallel()
	for _, replaced := range []bool{false, true} {
		name := "proved directory"
		if replaced {
			name = "reused inode"
		}
		t.Run(name, func(t *testing.T) {
			store, alpha, beta := damagedPair(t)
			damage(t, store, "contexts/beta/state/reservation.json")
			if replaced {
				changeRecordedBirth(t, store, beta)
			}
			selection := &heldSelection{contexts.Selection{Version: 1, Name: beta.Name}}
			service := contexts.New(nil, nil, store, contextguard.Guard{}, nil, contexts.Options{Selection: selection})
			request := contexts.DeleteRequest{Name: beta.Name, Purge: true, SkipConfirmation: true}
			if result, err := service.Delete(t.Context(), request); err == nil || result != nil {
				t.Fatalf("purge without acknowledgement = %+v, %v", result, err)
			}
			request.AllowOrphans = true
			result, err := service.Delete(t.Context(), request)
			if replaced {
				if err != nil || result == nil || result.Outcome != "detached" || !result.OrphansAbandoned {
					t.Fatalf("detachment of reused inode = %+v, %v", result, err)
				}
				if _, err := os.Stat(filepath.Join(store.options.Root, "contexts", beta.Name)); err != nil {
					t.Fatalf("purge removed the unproved directory: %v", err)
				}
				return
			}
			if err != nil || result == nil || !result.OrphansAbandoned || !result.CurrentCleared {
				t.Fatalf("purge of verified directory = %+v, %v", result, err)
			}
			requireOnlyAlpha(t, store, alpha)
		})
	}
}

func TestInterruptedDetachmentKeepsTheUnprovedDirectory(t *testing.T) {
	t.Parallel()
	store, alpha, beta := damagedPair(t)
	unproved := filepath.Join(store.options.Root, "contexts", beta.Name)
	stage := filepath.Join(unproved, "state", "pending-"+strings.Repeat("a", 32)+".json")
	writePrivate(t, stage, []byte("pending"))
	loosen(t, store, "contexts/beta/context.yaml", 0644)
	selection := &heldSelection{contexts.Selection{Version: 1, Name: beta.Name}}
	service := contexts.New(nil, nil, store, contextguard.Guard{}, nil, contexts.Options{Selection: selection})
	request := contexts.DeleteRequest{Name: beta.Name, Purge: true, AllowOrphans: true, SkipConfirmation: true}
	var writes int
	store.fail = func(point string) error {
		if point == string(checkpointBeforeRegistryRename) {
			writes++
			if writes == 2 {
				return errors.New("synthetic interruption")
			}
		}
		return nil
	}
	if result, err := service.Delete(t.Context(), request); err == nil || result != nil || writes != 2 {
		t.Fatalf("interrupted detachment = %+v, %v, %d registry writes", result, err, writes)
	}
	store.fail = nil
	registry, _, err := store.View(t.Context())
	index := slices.IndexFunc(registry.Contexts, func(record contexts.Record) bool { return record.Name == beta.Name })
	if err != nil || index < 0 || !registry.Contexts[index].DetachOnDelete || registry.Contexts[index].Mode != contexts.Deleting {
		t.Fatalf("detachment intent = %+v, %v", registry.Contexts, err)
	}
	request.AllowOrphans = false
	result, err := service.Delete(t.Context(), request)
	if err != nil || result == nil || result.Outcome != "detached" || !result.CurrentCleared {
		t.Fatalf("detachment retry = %+v, %v", result, err)
	}
	info, err := os.Stat(filepath.Join(unproved, "context.yaml"))
	if err != nil || info.Mode().Perm() != 0644 {
		t.Fatalf("detachment changed an unproved file: %v, %v", info, err)
	}
	if data, err := os.ReadFile(stage); err != nil || string(data) != "pending" {
		t.Fatalf("detachment changed a pending stage: %q, %v", data, err)
	}
	err = store.Transact(t.Context(), true, nil, func(tx contexts.Transaction) error {
		_, err := tx.Reserve(t.Context(), beta.Name, "", contexts.DefaultConfiguration(beta.Name).Canonical())
		return err
	})
	expectState(t, err)
	registry, _, err = store.View(t.Context())
	if err != nil || len(registry.Contexts) != 1 || registry.Contexts[0].Name != alpha.Name {
		t.Fatalf("the detached name remains registered: %+v, %v", registry.Contexts, err)
	}
}

func TestADetachmentPreservesForeignOperationEvidenceWithoutAReservation(t *testing.T) {
	t.Parallel()
	store, record := lifecycleFixture(t)
	useOperationStore(store)
	const operation = "op-0000000000000000000000000000002a"
	registerOperation(t, store, operation)
	entry := "contexts/example/state/operations/" + operation + "/operation.json"
	file := filepath.Join(store.options.Root, entry)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	foreign := "ctx-" + strings.Repeat("a", 32)
	if record.OwnershipID == foreign {
		foreign = "ctx-" + strings.Repeat("b", 32)
	}
	changed := strings.Replace(string(data), record.OwnershipID, foreign, 1)
	if changed == string(data) {
		t.Fatal("the operation carried no original ownership identity")
	}
	writePrivate(t, file, []byte(changed))
	damage(t, store, "contexts/example/state/reservation.json")
	service := contexts.New(nil, nil, store, contextguard.Guard{}, nil, contexts.Options{Selection: &heldSelection{}})
	result, err := service.Delete(t.Context(), contexts.DeleteRequest{Name: record.Name, Purge: true, AllowOrphans: true, SkipConfirmation: true})
	if err != nil || result == nil || result.Outcome != "detached" {
		t.Fatalf("foreign operation detachment = %+v, %v", result, err)
	}
	if actual, err := os.ReadFile(file); err != nil || string(actual) != changed {
		t.Fatalf("detachment modified the foreign operation: %v", err)
	}
}

func TestInterruptedPurgeStillRequiresTheDirectoryLease(t *testing.T) {
	t.Parallel()
	store, _, beta := damagedPair(t)
	store.fail = func(point string) error {
		if point == string(checkpointBeforeContextRmdir) {
			return errors.New("synthetic interruption")
		}
		return nil
	}
	expectState(t, deleteContext(t, store, beta))
	store.fail = nil
	dir, err := os.Open(filepath.Join(store.options.Root, "contexts", beta.Name))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	service := contexts.New(nil, nil, store, contextguard.Guard{}, nil, contexts.Options{Selection: &heldSelection{}})
	for _, allow := range []bool{false, true} {
		result, err := service.Delete(t.Context(), contexts.DeleteRequest{Name: beta.Name, Purge: true, AllowOrphans: allow, SkipConfirmation: true})
		if result != nil {
			t.Fatalf("purge with a held lease = %+v", result)
		}
		expectBusy(t, err)
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	result, err := service.Delete(t.Context(), contexts.DeleteRequest{Name: beta.Name, Purge: true, SkipConfirmation: true})
	if err != nil || result == nil || result.Outcome != "deleted" {
		t.Fatalf("purge after lease release = %+v, %v", result, err)
	}
}

func TestInterruptedPurgePreflightsTheRemainingTreeBeforeDetaching(t *testing.T) {
	t.Parallel()
	store, _, beta := damagedPair(t)
	store.fail = func(point string) error {
		if point == string(checkpointBeforeContextUnlink) {
			return errors.New("synthetic interruption")
		}
		return nil
	}
	expectState(t, deleteContext(t, store, beta))
	store.fail = nil
	damage(t, store, "contexts/beta/state/reservation.json")
	dir := filepath.Join(store.options.Root, "contexts", beta.Name)
	unsafe := filepath.Join(dir, "state", "unexpected")
	writePrivate(t, unsafe, []byte("unproved"))
	config := filepath.Join(dir, "context.yaml")
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	service := contexts.New(nil, nil, store, contextguard.Guard{}, nil, contexts.Options{Selection: &heldSelection{}})
	result, err := service.Delete(t.Context(), contexts.DeleteRequest{Name: beta.Name, Purge: true, AllowOrphans: true, SkipConfirmation: true})
	if err != nil || result == nil || result.Outcome != "detached" {
		t.Fatalf("retry over unproved state = %+v, %v", result, err)
	}
	if after, err := os.ReadFile(config); err != nil || string(after) != string(before) {
		t.Fatalf("retry removed or changed verified state before refusing the unsafe entry: %v", err)
	}
	if data, err := os.ReadFile(unsafe); err != nil || string(data) != "unproved" {
		t.Fatalf("retry modified the unproved entry: %v", err)
	}
}

func TestAValidPendingStageIsPurgedWithItsVerifiedContext(t *testing.T) {
	t.Parallel()
	store, alpha, beta := damagedPair(t)
	path := filepath.Join(store.options.Root, "contexts", beta.Name, "state", "pending-"+strings.Repeat("a", 32)+".json")
	writePrivate(t, path, []byte("pending"))
	service := contexts.New(nil, nil, store, contextguard.Guard{}, nil, contexts.Options{Selection: &heldSelection{}})
	result, err := service.Delete(t.Context(), contexts.DeleteRequest{Name: beta.Name, Purge: true, SkipConfirmation: true})
	if err != nil || result == nil || result.Outcome != "deleted" {
		t.Fatalf("purge of verified context and stage = %+v, %v", result, err)
	}
	requireOnlyAlpha(t, store, alpha)
}

func TestManifestBoundNamesTheSupportedRemedyForEachDamagedContext(t *testing.T) {
	t.Parallel()
	sizes := provenMappings{contexts.Record{Name: "healthy"}: maxAllManifests}
	err := manifestBound(sizes, map[string]contexts.Damage{
		"removable": {Exit: purgeRemediation("removable")},
		"unsafe":    {Exit: detachRemediation("unsafe")},
	})
	reported := diagnostics.Of(err)
	if len(reported) != 1 {
		t.Fatalf("the aggregate limit reported %+v", reported)
	}
	if remedy := reported[0].Remediation; !strings.Contains(remedy, "removable: "+purgeRemediation("removable")) ||
		!strings.Contains(remedy, "unsafe: "+detachRemediation("unsafe")) || strings.Contains(remedy, "delete each") {
		t.Fatalf("the aggregate limit gave the remedy %q", remedy)
	}
}
