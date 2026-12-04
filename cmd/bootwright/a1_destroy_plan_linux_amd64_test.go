//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"os"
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

var a1Build = operationstore.Executable{Version: "a1", Commit: "68a0d2e84f3c1d09a52a4b4b1f1a0d8a5f0c0e11"}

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
		seeded.Source, seeded.PreviousPublished, seeded.ApplyInvocation, seeded.State = applied.ID, applied.ID, 0, reconciliation.OperationRunning
		seeded.Contracts = fixtureContracts(t, plan)
		if err := store.Register(ctx, seeded, plan); err != nil {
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

// The window's old-plan test. A destroy plan the A1 build froze holds no
// member this build deleted, so it decodes and rebuilds to its digest; it
// lacks the effects and basis this build freezes for its declared steps, so
// its preview, its continuation and its replacement each refuse
// destroy.inverse-moved before any effect, naming the step and the build that
// registered it, and run no adapter.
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
	for _, block := range plan.Blocks {
		if block.Inverse != nil && (len(block.Inverse.Effects) != 0 || block.Inverse.Basis != "") {
			t.Fatalf("the A1 fixture already freezes %s's effects or basis", block.ID)
		}
	}
	for name, state := range map[string]reconciliation.OperationState{"continuation": reconciliation.OperationRunning, "replacement": reconciliation.OperationFailed} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			engine := walkOf(t, "lab-rhel+provided-time")
			engine.applyWhole()
			seeded := seedA1Destroy(t, engine, plan, state)
			var stored []byte
			read := func() (operationstore.Operation, []byte) {
				var operation operationstore.Operation
				var bytes []byte
				err := engine.repository.MutateLifecycle(context.Background(), engine.name, func(tx lifecycle.Transaction) error {
					store := operationstore.New(tx.Operations(), tx.Logs(), exitStamp)
					var err error
					if _, err = store.ReadPlan(context.Background(), seeded.ID); err != nil {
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
			if string(stored) != string(data) {
				t.Fatal("the store holds other bytes than the A1 fixture")
			}
			_, previewErr := engine.service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: engine.name, Verb: reconciliation.Destroy})
			_, destroyErr := engine.service.Destroy(context.Background(), lifecycle.DestroyRequest{ContextName: engine.name, SkipConfirmation: true, Unattended: true})
			for verb, err := range map[string]error{"preview": previewErr, "destroy": destroyErr} {
				reported := diagnostics.Of(err)
				if !slices.Equal(refusalCodes(err), []string{"destroy.inverse-moved"}) {
					t.Fatalf("the %s of the A1 removal answers %+v", verb, reported)
				}
				if message := reported[0].Message; !strings.Contains(message, "no effects and no basis") || !strings.Contains(message, "this executable computes the effects") {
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
		})
	}
}
