package operationstore

import (
	"context"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestARegistrationRefusesALinkThatContradictsThePreviousPublished(t *testing.T) {
	t.Parallel()
	other := "op-" + strings.Repeat("33", 16)
	removalID := "op-" + strings.Repeat("cd", 16)
	for _, row := range []struct {
		name    string
		current reconciliation.Verb
		verb    reconciliation.Verb
		links   func(*Operation, string)
	}{
		{"additive predecessor is not current", reconciliation.Apply, reconciliation.Apply, func(op *Operation, _ string) {
			op.Predecessor = other
		}},
		{"restore does not name the current destroy", reconciliation.Destroy, reconciliation.Apply, func(op *Operation, source string) {
			op.Restores, op.Predecessor = other, source
		}},
		{"restore has a different predecessor from the destroy's source", reconciliation.Destroy, reconciliation.Apply, func(op *Operation, _ string) {
			op.Restores, op.Predecessor = removalID, other
		}},
		{"restore names no predecessor", reconciliation.Destroy, reconciliation.Apply, func(op *Operation, _ string) {
			op.Restores = removalID
		}},
		{"destroy over a destroy has no replacement", reconciliation.Destroy, reconciliation.Destroy, func(op *Operation, source string) {
			op.Source = source
		}},
		{"destroy replaces a different destroy", reconciliation.Destroy, reconciliation.Destroy, func(op *Operation, source string) {
			op.Source, op.Replaces = source, other
		}},
		{"destroy replaces the current destroy of another source", reconciliation.Destroy, reconciliation.Destroy, func(op *Operation, _ string) {
			op.Source, op.Replaces = other, removalID
		}},
		{"destroy takes back an apply that is not current", reconciliation.Apply, reconciliation.Destroy, func(op *Operation, _ string) {
			op.Source = other
		}},
		{"apply names a source", reconciliation.Apply, reconciliation.Apply, func(op *Operation, source string) {
			op.Source = source
		}},
		{"apply names a replacement", reconciliation.Apply, reconciliation.Apply, func(op *Operation, source string) {
			op.Replaces = source
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			ctx := context.Background()
			store, area := newStore(t)
			appliedPlan := goldenPlan(t)
			applied := testOperation(t, appliedPlan)
			if err := registerFixture(store, ctx, applied, appliedPlan); err != nil {
				t.Fatal(err)
			}
			scoped, err := appliedPlan.Retain([]string{"install-node-01"})
			if err != nil {
				t.Fatal(err)
			}
			inverse, err := scoped.Inverse()
			if err != nil {
				t.Fatal(err)
			}
			if row.current == reconciliation.Destroy {
				removal := testOperation(t, inverse)
				removal.ID, removal.Source = removalID, applied.ID
				removal.Stage = &Stage{Floor: reconciliation.StageMachines, TakenBack: []string{"install-node-01"}}
				if err := registerFixture(store, ctx, removal, inverse); err != nil {
					t.Fatalf("registering the current destroy: %s", firstMessage(err))
				}
				removal, err = store.ReadOperation(ctx, removal.ID)
				if err != nil {
					t.Fatal(err)
				}
				removal.State = reconciliation.OperationDone
				if err := store.UpdateOperation(ctx, removal); err != nil {
					t.Fatal(err)
				}
			}
			plan := appliedPlan
			if row.verb == reconciliation.Destroy {
				plan = inverse
			}
			candidate := testOperation(t, plan)
			candidate.ID = "op-" + strings.Repeat("ac", 16)
			row.links(&candidate, applied.ID)
			files, directories := maps.Clone(area.files), maps.Clone(area.directories)
			area.landed = func(operation, target string) {
				t.Errorf("refused registration wrote %s %s", operation, target)
			}
			requireLinkStop(t, registerFixture(store, ctx, candidate, plan), operationsDefect.Code)
			if !reflect.DeepEqual(files, area.files) || !maps.Equal(directories, area.directories) {
				t.Fatal("refused registration changed the operation area")
			}
		})
	}
}

func TestUpdateOperationKeepsItsRegistration(t *testing.T) {
	t.Parallel()
	other := "op-" + strings.Repeat("33", 16)
	for name, mutate := range map[string]func(*Operation){
		"source":      func(op *Operation) { op.Source = other },
		"predecessor": func(op *Operation) { op.Predecessor = other },
		"restores": func(op *Operation) {
			op.Restores = ""
		},
		"replaces":               func(op *Operation) { op.Replaces = other },
		"registering executable": func(op *Operation) { op.Executable.SHA256 = strings.Repeat("a", 64) },
		"previous publication":   func(op *Operation) { op.PreviousPublished = other },
		"registering invocation": func(op *Operation) { op.ApplyInvocation++ },
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store, area := newStore(t)
			plan := testPlan(t, "alpha")
			stored := testOperation(t, plan)
			switch name {
			case "restores":
				stored.Predecessor = "op-" + strings.Repeat("11", 16)
				stored.Restores = "op-" + strings.Repeat("22", 16)
			case "replaces":
				plan, err := plan.Inverse()
				if err != nil {
					t.Fatal(err)
				}
				stored = testOperation(t, plan)
				stored.Source = "op-" + strings.Repeat("11", 16)
			}
			// Install a prior record directly so each mutation is independently
			// well formed and refusal requires comparison with the stored links.
			plantOperationRecords(t, area, stored)
			current, err := store.ReadOperation(ctx, stored.ID)
			if err != nil {
				t.Fatal(err)
			}
			mutate(&current)
			area.landed = func(operation, target string) {
				t.Errorf("refused update wrote %s %s", operation, target)
			}
			requireLinkStop(t, store.UpdateOperation(ctx, current), operationsDefect.Code)
		})
	}
}
