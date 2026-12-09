//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// a1DestroyPlan is the exact plan.json the phase 5 build (68a0d2e84), which
// froze window A1's members, writes for the whole destroy of corpus input
// lab-rhel+provided-time.
const a1DestroyPlan = "testdata/a1-destroy-plan-lab-rhel+provided-time.json"

var a1Build = operationstore.Executable{Version: "a1", Commit: "68a0d2e84f7005c4a576d3f71b09f86685115028", SHA256: strings.Repeat("c", 64)}

// seedA1Destroy registers, beside the context's applied operation, a whole
// destroy the A1 build registered with its frozen plan, whose hardware release
// holds one attempt of unproved effect: cut short while the removal runs, or
// recorded unknown once it failed.
func seedA1Destroy(t *testing.T, e *walkEngine, plan reconciliation.Plan, state reconciliation.OperationState) operationstore.Operation {
	t.Helper()
	var seeded operationstore.Operation
	ctx := context.Background()
	err := e.repository.MutateLifecycle(ctx, e.name, func(tx lifecycle.Transaction) error {
		store := operationstore.New(tx.Operations(), tx.Logs(), exitStamp)
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		applied, err := store.ReadOperation(ctx, index.Current)
		if err != nil {
			return err
		}
		digest, err := plan.Digest()
		if err != nil {
			return err
		}
		seeded = applied
		seeded.ID, seeded.Verb, seeded.PlanDigest, seeded.Executable = "op-"+strings.Repeat("a1", 16), reconciliation.Destroy, digest, a1Build
		seeded.Source, seeded.PreviousPublished, seeded.Invocation, seeded.State = applied.ID, applied.ID, 0, reconciliation.OperationRunning
		seeded.Contracts = fixtureContracts(t, plan)
		if _, err := store.Register(ctx, seeded, plan); err != nil {
			return err
		}
		number, err := store.StartAttempt(ctx, seeded.ID, "machine-hardware-witness", exitBuild())
		if err != nil {
			return err
		}
		if state == reconciliation.OperationRunning {
			return nil
		}
		if err := store.CompleteAttempt(ctx, seeded.ID, "machine-hardware-witness", number, reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, reconciliation.BlockUnknown, nil); err != nil {
			return err
		}
		seeded.State = state
		return store.UpdateOperation(ctx, seeded)
	})
	if err != nil {
		t.Fatalf("seeding the A1 removal: %+v", diagnostics.Of(err))
	}
	return seeded
}

// The window's old-plan test. A destroy plan the A1 build froze holds the
// free retains text this build deleted, so its exact bytes refuse at the
// closed decode with operations.record-unsupported, naming the build that
// registered it. Without the deleted members it decodes, and lacks the
// effects and basis this build freezes for its declared steps, so its preview,
// its continuation and its replacement each refuse destroy.inverse-moved
// before any effect, naming the step and the build that registered it. No
// case runs an adapter or writes under the store. Where the first step the
// proof finds moved is one this build settles by declaration, the refusal
// says so.
func TestADestroyPlanTheA1BuildFrozeRefusesWithItsRegisteringBuild(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(a1DestroyPlan)
	if err != nil {
		t.Fatal(err)
	}
	var plan reconciliation.Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"retains":`) {
		t.Fatal("the A1 fixture holds no member this build deleted")
	}
	for index, block := range plan.Blocks {
		if block.Inverse != nil && (len(block.Inverse.Effects) != 0 || block.Inverse.Basis != "") {
			t.Fatalf("the A1 fixture already freezes %s's effects or basis", block.ID)
		}
		if !block.Inverse.Stated() {
			plan.Blocks[index].Inverse = nil
		}
		// The synthetic cases isolate the missing inverse. The exact case
		// below still writes the original bytes, including the old claims.
		for i, key := range block.Exclusive {
			if host, found := strings.CutPrefix(key, "provided-os/"); found {
				plan.Blocks[index].Exclusive[i] = reconciliation.HostConfigKey(host)
			}
		}
	}
	for _, tc := range []struct {
		name     string
		state    reconciliation.OperationState
		declared bool
		exact    bool
	}{
		{name: "the exact A1 bytes", state: reconciliation.OperationRunning, exact: true},
		{name: "continuation", state: reconciliation.OperationRunning},
		{name: "replacement", state: reconciliation.OperationFailed},
		{name: "a declared step first", state: reconciliation.OperationRunning, declared: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			engine := walkOf(t, "lab-rhel+provided-time")
			engine.applyWhole()
			seededPlan := withThisBuildsOrder(t, engine, plan)
			if tc.declared {
				seededPlan = declaredStepFirst(t, engine, seededPlan)
			}
			seeded := seedA1Destroy(t, engine, seededPlan, tc.state)
			if tc.exact {
				writeA1Bytes(t, engine, seeded.ID, data)
			}
			var stored []byte
			read := func() (operationstore.Operation, []byte) {
				var operation operationstore.Operation
				var bytes []byte
				err := engine.repository.MutateLifecycle(context.Background(), engine.name, func(tx lifecycle.Transaction) error {
					store := operationstore.New(tx.Operations(), tx.Logs(), exitStamp)
					var err error
					if _, err = store.ReadPlan(context.Background(), seeded.ID); err != nil && !tc.exact {
						return err
					}
					if operation, err = store.ReadOperation(context.Background(), seeded.ID); err != nil {
						return err
					}
					bytes, _, err = tx.Operations().Read(context.Background(), seeded.ID+"/plan.json", operationstore.MaxPlanBytes)
					return err
				})
				if err != nil {
					t.Fatalf("this build reads the A1 plan as %+v", diagnostics.Of(err))
				}
				return operation, bytes
			}
			before, stored := read()
			if tc.exact && string(stored) != string(data) {
				t.Fatal("the store holds other bytes than the A1 fixture")
			}
			tree := storeTree(t, engine.root)
			if !slices.ContainsFunc(slices.Collect(maps.Keys(tree)), func(name string) bool { return strings.HasSuffix(name, seeded.ID+"/plan.json") }) {
				t.Fatalf("the store tree under %s holds no plan of %s", engine.root, seeded.ID)
			}
			_, previewErr := engine.service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: engine.name, Verb: reconciliation.Destroy})
			_, destroyErr := engine.service.Destroy(context.Background(), lifecycle.DestroyRequest{ContextName: engine.name, SkipConfirmation: true, Unattended: true})
			for verb, err := range map[string]error{"preview": previewErr, "destroy": destroyErr} {
				reported := diagnostics.Of(err)
				if tc.exact {
					if !slices.Equal(refusalCodes(err), []string{"operations.record-unsupported"}) || !strings.Contains(reported[0].Message+" "+reported[0].Remediation, a1Build.Commit[:12]) {
						t.Fatalf("the %s of the exact A1 plan answers %+v", verb, reported)
					}
					continue
				}
				if !slices.Equal(refusalCodes(err), []string{"destroy.inverse-moved"}) {
					t.Fatalf("the %s of the A1 removal answers %+v", verb, reported)
				}
				computes := "this executable computes the effects"
				if tc.declared {
					computes = "settles it by declaration"
				}
				if message := reported[0].Message; !strings.Contains(message, "no effects and no basis") || !strings.Contains(message, computes) {
					t.Errorf("the %s names %q", verb, message)
				}
				if remedy := reported[0].Remediation; !strings.Contains(remedy, seeded.ID) || !strings.Contains(remedy, a1Build.Commit) {
					t.Errorf("the %s remedy %q names neither the removal nor its build", verb, remedy)
				}
			}
			if ran := slices.ContainsFunc(engine.runner.drained(), func(entry walkEntry) bool { return entry.sent != nil }); ran {
				t.Fatal("a refused A1 removal ran an adapter")
			}
			after, unchanged := read()
			if after.State != before.State || after.Updated != before.Updated || string(unchanged) != string(stored) {
				t.Fatalf("the refusal changed the A1 removal from %+v to %+v", before, after)
			}
			moved := storeTree(t, engine.root)
			for name, data := range moved {
				if old, held := tree[name]; !held || old != data {
					t.Errorf("the refusal wrote %s", name)
				}
			}
			for name := range tree {
				if _, kept := moved[name]; !kept {
					t.Errorf("the refusal removed %s", name)
				}
			}
		})
	}
}

// writeA1Bytes puts the fixture's exact bytes where the seeded removal's plan is.
func writeA1Bytes(t *testing.T, e *walkEngine, operation string, data []byte) {
	t.Helper()
	err := e.repository.MutateLifecycle(context.Background(), e.name, func(tx lifecycle.Transaction) error {
		path := operation + "/plan.json"
		seeded, _, err := tx.Operations().Read(context.Background(), path, operationstore.MaxPlanBytes)
		if err != nil {
			return err
		}
		return tx.Operations().Replace(context.Background(), path, data, seeded)
	})
	if err != nil {
		t.Fatalf("writing the A1 bytes: %+v", diagnostics.Of(err))
	}
}

// storeTree reads every file under the context store, byte for byte.
func storeTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(name)
		tree[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// declaredStepFirst is the A1 plan with this build's effects and basis on
// every step before the first one this build settles by declaration, so that
// step is the first the proof finds moved.
func declaredStepFirst(t *testing.T, engine *walkEngine, plan reconciliation.Plan) reconciliation.Plan {
	t.Helper()
	preview := thisBuildsRemoval(t, engine)
	definitions := make([]reconciliation.BlockDefinition, 0, len(plan.Blocks))
	declared := ""
	for _, block := range plan.Blocks {
		definition := block.BlockDefinition
		computed, _ := preview.Plan.Block(block.ID)
		switch {
		case computed.Inverse != nil && computed.Inverse.Basis == reconciliation.BasisDeclared && declared == "":
			declared = block.ID
		case declared == "" && computed.Inverse != nil:
			inverse := reconciliation.Inverse{}
			if definition.Inverse != nil {
				inverse = *definition.Inverse
			}
			inverse.Effects, inverse.Basis = reconciliation.CloneEffects(computed.Inverse.Effects), computed.Inverse.Basis
			definition.Inverse = &inverse
			definition.Consumes = reconciliation.ConsumedBy(inverse.Effects)
		}
		definitions = append(definitions, definition)
	}
	moved, err := reconciliation.NewPlan(reconciliation.Destroy, definitions)
	if err != nil || declared == "" {
		t.Fatalf("no A1 plan with a declared step first (%q): %v", declared, diagnostics.Of(err))
	}
	return moved
}

// withThisBuildsOrder gives the decoded fixture current requests, contract
// pins and ordering so the proof reaches the A1 effects and basis gap.
func withThisBuildsOrder(t *testing.T, engine *walkEngine, plan reconciliation.Plan) reconciliation.Plan {
	t.Helper()
	preview := thisBuildsRemoval(t, engine)
	definitions := make([]reconciliation.BlockDefinition, 0, len(preview.Plan.Blocks))
	for _, block := range plan.Blocks {
		definition := block.BlockDefinition
		computed, _ := preview.Plan.Block(block.ID)
		definition.Dependencies = slices.Clone(computed.Dependencies)
		definition.ContentDigest, definition.Request = computed.ContentDigest, slices.Clone(computed.Request)
		inverse := reconciliation.Inverse{}
		if definition.Inverse != nil {
			inverse = *definition.Inverse
		}
		if computed.Inverse != nil {
			inverse.Phase, inverse.Inverted, inverse.ReplaySafe = computed.Inverse.Phase, computed.Inverse.Inverted, computed.Inverse.ReplaySafe
			inverse.OnKept, inverse.OnReleased, inverse.KeptReason = computed.Inverse.OnKept, computed.Inverse.OnReleased, computed.Inverse.KeptReason
		}
		definition.Inverse = nil
		if inverse.Stated() {
			definition.Inverse = &inverse
		}
		definition.Consumes = reconciliation.ConsumedBy(inverse.Effects)
		definitions = append(definitions, definition)
	}
	for _, block := range preview.Plan.Blocks {
		if reconciliation.IsStopGate(block.BlockDefinition) {
			definitions = append(definitions, block.BlockDefinition)
		}
	}
	ordered, err := reconciliation.NewPlan(reconciliation.Destroy, definitions)
	if err != nil {
		t.Fatalf("the A1 plan with this build's order: %v", diagnostics.Of(err))
	}
	return ordered
}

func thisBuildsRemoval(t *testing.T, engine *walkEngine) lifecycle.PreviewedRemoval {
	t.Helper()
	var applied reconciliation.Plan
	err := engine.repository.MutateLifecycle(context.Background(), engine.name, func(tx lifecycle.Transaction) error {
		store := operationstore.New(tx.Operations(), tx.Logs(), exitStamp)
		index, err := store.Index(context.Background())
		if err == nil {
			applied, err = store.ReadPlan(context.Background(), index.Current)
		}
		return err
	})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	preview, err := lifecycle.RemovalPreview(context.Background(), engine.capabilities, applied, nil)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return preview
}
