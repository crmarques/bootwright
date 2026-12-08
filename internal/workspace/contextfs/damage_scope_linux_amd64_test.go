//go:build linux && amd64

package contextfs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/workspace/catalogpurge"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// Damage to the registry, a root entry, the controller record or the contexts
// container stops the whole store, so every command refuses; damage to one
// context stops only the commands naming it.
func TestEachDamageSourceHasItsScopeAndExit(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name   string
		scope  contexts.DamageScope
		damage func(*testing.T, *Store)
		exit   string
	}{
		{"registry", contexts.StoreDamage, func(t *testing.T, store *Store) {
			writePrivate(t, filepath.Join(store.options.Root, "registry.json"), []byte("{}\n"))
		}, ""},
		{"root entry", contexts.StoreDamage, func(t *testing.T, store *Store) {
			writePrivate(t, filepath.Join(store.options.Root, "stray"), []byte("stray\n"))
		}, storeRecoveryRemediation},
		{"controller record", contexts.StoreDamage, func(t *testing.T, store *Store) { damage(t, store, controllerContainer) }, ""},
		{"contexts container", contexts.StoreDamage, func(t *testing.T, store *Store) { damage(t, store, "contexts") }, restoreStoreRemediation},
		{"one context", contexts.ContextDamage, func(t *testing.T, store *Store) { damage(t, store, "contexts/beta/context.yaml") }, purgeRemediation("beta")},
	} {
		t.Run(row.name, func(t *testing.T) {
			store, alpha, beta := damagedPair(t)
			publishControllerState(t, store, syntheticControllerState(t))
			row.damage(t, store)
			ctx := context.Background()
			_, damaged, view := store.View(ctx)
			_, alphaInputs := store.ReadInputs(ctx, alpha.Name)
			_, betaInputs := store.ReadInputs(ctx, beta.Name)
			if row.scope == contexts.StoreDamage {
				for name, err := range map[string]error{"view": view, "alpha": alphaInputs, "beta": betaInputs} {
					reported := diagnostics.Of(err)
					if len(reported) != 1 || !strings.Contains(reported[0].Remediation, row.exit) {
						t.Fatalf("%s beside store damage = %v %#v, want a refusal naming %q", name, err, reported, row.exit)
					}
				}
				return
			}
			if view != nil || alphaInputs != nil || len(damaged) != 1 || damaged[0].Scope != row.scope || damaged[0].Exit != row.exit {
				t.Fatalf("beside beta's damage: view %#v, alpha %#v, damage %+v", diagnostics.Of(view), diagnostics.Of(alphaInputs), damaged)
			}
			if reported := diagnostics.Of(betaInputs); len(reported) != 1 || reported[0].Code != "context.state" || reported[0].Remediation != row.exit {
				t.Fatalf("beta's inputs = %#v, want its damage", reported)
			}
		})
	}
}

// A registry transaction proves in full every entry its commit rewrites: one
// rewriting a damaged context's record refuses with that context's damage, and
// one rewriting only a healthy context commits beside it.
func TestCommitProvesEveryEntryItRewrites(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, alpha, beta := damagedPair(t)
	alpha = publish(t, store, alpha.Name, checkpointSources(store.options.Root, "version: alpha\n"))
	damage(t, store, "contexts/beta/context.yaml")
	err := store.Transact(ctx, false, nil, func(tx contexts.Transaction) error {
		registry := tx.Registry()
		for i := range registry.Contexts {
			if registry.Contexts[i].Name == beta.Name {
				registry.Contexts[i].Revision = alpha.Revision
			}
		}
		return tx.Commit(ctx, registry)
	})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Message != "context beta cannot be verified: contexts/beta/context.yaml: no such file or directory" {
		t.Fatalf("the commit rewriting a damaged beta = %v %#v", err, reported)
	}
	sources := checkpointSources(store.options.Root, "version: next\n")
	if _, err := tryPublish(store, alpha.Name, sources); err != nil {
		t.Fatalf("the commit rewriting only alpha refused: %#v", diagnostics.Of(err))
	}
}

// An unproved context counts at the per-manifest bound toward the total of
// referenced manifest bytes, so damage never lets the store grow past its
// limit unseen; the refusal names each context so counted, in name order,
// with its own exit, and the purge of one of them admits the store again.
func TestTheManifestTotalCountsAnUnprovedContextAtItsBound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("one", func(t *testing.T) {
		store, alpha, _ := damagedPair(t)
		damage(t, store, "contexts/beta/context.yaml")
		if err := store.withRead(ctx, syscall.LOCK_SH, readScope{unverified: true}, func(root *directory, registry contexts.Registry) error {
			sizes, damaged, err := proveMappings(ctx, root, registry, "", nil, nil)
			if err != nil {
				return err
			}
			if len(sizes) != 1 || sizes[alpha] <= 0 || len(damaged) != 1 || damaged["beta"].Subject != "beta" {
				t.Fatalf("proved %v with damage %+v", sizes, damaged)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("eight", func(t *testing.T) {
		store, sources := fixture(t)
		publish(t, store, "alpha", sources)
		records := []contexts.Record{}
		names, exits := []string{}, []string{}
		for index := range 8 {
			name := fmt.Sprintf("d%d", index+1)
			records = append(records, publish(t, store, name, sources))
			names = append(names, name)
			exits = append(exits, name+": "+purgeRemediation(name))
		}
		for _, name := range names {
			damage(t, store, "contexts/"+name+"/context.yaml")
		}
		_, err := tryPublish(store, "gamma", sources)
		want := "aggregate referenced manifest bytes exceed their limit: contexts " + strings.Join(names, ", ") + " cannot be verified and count at their 4 MiB bound"
		if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "context.state" || reported[0].Message != want || reported[0].Remediation != "follow the remedy for each affected context: "+strings.Join(exits, "; ") {
			t.Fatalf("the init beside eight damaged contexts = %v %#v", err, reported)
		}
		if _, state, err := purge(ctx, store, records[0]); state != nil || err != nil {
			t.Fatalf("the purge of d1 refused: %#v %#v", diagnostics.Of(state), diagnostics.Of(err))
		}
		if _, err := tryPublish(store, "gamma", sources); err != nil {
			t.Fatalf("the init after the purge refused: %#v", diagnostics.Of(err))
		}
	})
}

// The catalog purge reads every context's references, so it never purges
// beside a damaged context that may hold an entry; it refuses with each
// damage, named.
func TestTheCatalogPurgeRefusesBesideADamagedContext(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, sources := fixture(t)
	publish(t, store, "example", sources)
	publish(t, store, "beta", sources)
	purgeArtifact(t, store, "archive")
	damage(t, store, "contexts/beta/context.yaml")
	for _, force := range []bool{false, true} {
		_, err := store.PlanCatalogPurge(ctx, catalogpurge.Artifact, force, purgeNoReferences)
		if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "context.state" || !strings.HasPrefix(reported[0].Message, "context beta cannot be verified") {
			t.Fatalf("the catalog purge beside a damaged beta = %v %#v", err, reported)
		}
	}
	if rows, err := store.ListArtifacts(ctx); err != nil || len(rows) != 1 {
		t.Fatalf("the refusal disturbed the catalog: %v %v", rows, err)
	}
	if _, err := os.Stat(filepath.Join(store.options.Root, "contexts", "beta")); err != nil {
		t.Fatal(err)
	}
}
