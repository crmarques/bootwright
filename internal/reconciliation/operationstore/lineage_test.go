package operationstore

import (
	"context"
	"fmt"
	"path"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type linkRecords struct {
	operations map[string]Operation
	reads      int
}

func (r *linkRecords) ReadOperation(_ context.Context, id string) (Operation, error) {
	r.reads++
	op, ok := r.operations[id]
	if !ok {
		return Operation{}, operationsRecordMissing.Fail("the named lifecycle operation has no durable record", "")
	}
	return op, nil
}

func (r *linkRecords) ReadPlan(_ context.Context, id string) (reconciliation.Plan, error) {
	return reconciliation.Plan{Verb: r.operations[id].Verb}, nil
}

func testLinkChain(verb reconciliation.Verb, count int) (*linkRecords, Operation) {
	reader := &linkRecords{operations: make(map[string]Operation, count)}
	var head Operation
	for i := range count {
		record := Operation{ID: fmt.Sprintf("op-%032x", i+1), Verb: verb}
		if verb == reconciliation.Destroy {
			record.Replaces, record.Source = head.ID, "op-source"
		} else {
			record.Predecessor = head.ID
		}
		reader.operations[record.ID] = record
		head = record
	}
	return reader, head
}

func TestEveryLineageWalkRefusesADamagedChainWithOneCode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
		t.Run(string(verb), func(t *testing.T) {
			walk := func(records *linkRecords, head Operation) ([]LineageMember, error) {
				if verb == reconciliation.Destroy {
					return WalkReplaced(ctx, records, head)
				}
				return WalkLineage(ctx, records, head, reconciliation.Plan{Verb: head.Verb})
			}
			link := func(op *Operation, id string) {
				if verb == reconciliation.Destroy {
					op.Replaces = id
				} else {
					op.Predecessor = id
				}
			}
			lengths := []struct {
				name string
				size int
				code string
			}{
				{"at the maximum", MaxOperations, ""},
				{"over the maximum", MaxOperations + 1, RecordsDamaged.Code},
			}
			for _, test := range lengths {
				t.Run(test.name, func(t *testing.T) {
					records, head := testLinkChain(verb, test.size)
					members, err := walk(records, head)
					if test.code == "" {
						want := MaxOperations
						if verb == reconciliation.Destroy {
							want--
						}
						if err != nil || len(members) != want {
							t.Fatalf("walk read %d members and reported %v, want %d", len(members), err, want)
						}
					} else {
						requireLinkStop(t, err, test.code)
					}
					if records.reads != MaxOperations-1 {
						t.Fatalf("walk read %d links, want %d", records.reads, MaxOperations-1)
					}
				})
			}
			for _, test := range []struct {
				name   string
				mutate func(*linkRecords, *Operation)
				code   string
			}{
				{"self", func(_ *linkRecords, head *Operation) { link(head, head.ID) }, RecordsDamaged.Code},
				{"cycle", func(records *linkRecords, head *Operation) {
					id := fmt.Sprintf("op-%032x", 1)
					first := records.operations[id]
					link(&first, head.ID)
					records.operations[id] = first
				}, RecordsDamaged.Code},
				{"missing", func(_ *linkRecords, head *Operation) { link(head, "op-missing") }, operationsRecordMissing.Code},
				{"wrong verb", func(records *linkRecords, _ *Operation) {
					id := fmt.Sprintf("op-%032x", 1)
					first := records.operations[id]
					first.Verb = ""
					records.operations[id] = first
				}, RecordsDamaged.Code},
			} {
				t.Run(test.name, func(t *testing.T) {
					records, head := testLinkChain(verb, 3)
					test.mutate(records, &head)
					_, err := walk(records, head)
					requireLinkStop(t, err, test.code)
				})
			}
		})
	}
	t.Run("restore of a different apply", func(t *testing.T) {
		records, head := testLinkChain(reconciliation.Apply, 2)
		head.Restores = "op-restored"
		records.operations[head.Restores] = Operation{ID: head.Restores, Verb: reconciliation.Destroy, State: reconciliation.OperationDone,
			Source: "op-other", Stage: &Stage{TakenBack: []string{"alpha"}}}
		_, err := WalkLineage(ctx, records, head, reconciliation.Plan{Verb: head.Verb})
		requireLinkStop(t, err, RecordsDamaged.Code)
	})
	t.Run("replacement of a different source", func(t *testing.T) {
		records, head := testLinkChain(reconciliation.Destroy, 2)
		head.Source = "op-other"
		_, err := WalkReplaced(ctx, records, head)
		requireLinkStop(t, err, RecordsDamaged.Code)
	})
}

func requireLinkStop(t *testing.T, err error, want string) {
	t.Helper()
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != want {
		t.Fatalf("walk reports %+v, want %s", reported, want)
	}
}

func TestRemovalRoomAndApplyAdmissionUseTheSharedLineageRefusal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, area := newStore(t)
	rootPlan := goldenPlan(t)
	root := testOperation(t, rootPlan)
	if err := registerFixture(store, ctx, root, rootPlan); err != nil {
		t.Fatal(err)
	}
	plan := additivePlan(t)
	latest := additiveOperation(t, plan, root.ID)
	if err := registerFixture(store, ctx, latest, plan); err != nil {
		t.Fatal(err)
	}

	// The records are independently valid, but their links do not form a lineage.
	root, err := store.ReadOperation(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	root.Predecessor = latest.ID
	broken, err := encode(root, MaxOperationBytes)
	if err != nil {
		t.Fatal(err)
	}
	area.files[path.Join(root.ID, "operation.json")] = broken
	store = New(area, area.logs, fixedClock())

	_, err = store.firstRemoval(ctx, latest, plan)
	requireLinkStop(t, err, RecordsDamaged.Code)

	candidate := "op-" + strings.Repeat("92", 16)
	err = store.ClaimAdding(ctx, candidate, plan, latest.ID, "")
	requireLinkStop(t, err, RecordsDamaged.Code)
	if area.directories[candidate] {
		t.Fatal("invalid lineage acquired an operation directory")
	}
}

func TestPersistedSelfLinksAreDamagedLineage(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(*Operation){
		"previous publication": func(op *Operation) { op.PreviousPublished = op.ID },
		"predecessor":          func(op *Operation) { op.Predecessor = op.ID },
		"restores":             func(op *Operation) { op.Restores = op.ID },
		"source":               func(op *Operation) { op.Source = op.ID },
		"replaces":             func(op *Operation) { op.Replaces = op.ID },
	} {
		t.Run(name, func(t *testing.T) {
			store, area := newStore(t)
			ctx := context.Background()
			plan := testPlan(t, "alpha")
			operation := testOperation(t, plan)
			if err := registerFixture(store, ctx, operation, plan); err != nil {
				t.Fatal(err)
			}
			mutate(&operation)
			data, err := encode(operation, MaxOperationBytes)
			if err != nil {
				t.Fatal(err)
			}
			area.files[path.Join(operation.ID, "operation.json")] = data
			_, err = store.ReadOperation(ctx, operation.ID)
			requireLinkStop(t, err, RecordsDamaged.Code)
		})
	}
}

func TestRemovalRoomRefusesAnIndexedDestroyOfAnotherDestroy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	applied := testOperation(t, plan)
	if err := registerFixture(store, ctx, applied, plan); err != nil {
		t.Fatal(err)
	}
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	removal := testOperation(t, inverse)
	removal.ID, removal.Source = "op-"+strings.Repeat("de", 16), applied.ID
	if err := registerFixture(store, ctx, removal, inverse); err != nil {
		t.Fatal(err)
	}

	current := removal
	current.ID, current.Source = "op-"+strings.Repeat("fa", 16), removal.ID
	data, err := encode(current, MaxOperationBytes)
	if err != nil {
		t.Fatal(err)
	}
	index, err := encode(Index{Version: IndexVersion, Current: current.ID}, MaxIndexBytes)
	if err != nil {
		t.Fatal(err)
	}
	area.directories[current.ID] = true
	area.files[path.Join(current.ID, "operation.json")] = data
	area.files[indexPath] = index

	store = New(area, area.logs, fixedClock())
	_, err = store.firstRemoval(ctx, applied, plan)
	requireLinkStop(t, err, RecordsDamaged.Code)
}
