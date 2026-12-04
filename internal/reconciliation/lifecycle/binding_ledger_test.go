package lifecycle

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

// ledgerBinder issues one binding and reopens every other, except a binding
// named l-*, whose reopen fails as a lenient one's may.
type ledgerBinder struct {
	SecretBinder
	reopened []string
}

func (b *ledgerBinder) Bind(context.Context, custody.BindRequest) (secretstore.Binding, error) {
	return secretstore.Binding{ID: "created"}, nil
}

func (b *ledgerBinder) Reopen(_ context.Context, request custody.BindingRequest) ([]secretstore.BoundMaterial, error) {
	if strings.HasPrefix(request.BindingID, "l-") {
		return nil, errors.New("unreadable")
	}
	b.reopened = append(b.reopened, request.BindingID)
	return nil, nil
}

type ledgerSets struct {
	Reopen, Strict, Lenient, Recorded, Collect []string
	Base                                       string
	Steps                                      map[string]string
}

func ledgerBlock(id string, kind api.Kind) reconciliation.Block {
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: id, Kind: string(kind), Object: id}}
}

// bindingLedgerCases are the transitions whose binding sets the ledger
// derives: what each reopens and must reopen, reopens leniently, records,
// and gives back once it completes.
func bindingLedgerCases() map[string]struct {
	decided operationPlan
	want    ledgerSets
} {
	cluster, second, machine, kept := ledgerBlock("c1", api.OpenShiftCluster), ledgerBlock("c2", api.OpenShiftCluster), ledgerBlock("m1", api.Machine), ledgerBlock("c3", api.OpenShiftCluster)
	only, both := ledgerBlock("a1", api.OpenShiftCluster), ledgerBlock("a2", api.OpenShiftCluster)
	lineagePlan := reconciliation.Plan{Verb: reconciliation.Apply, Blocks: []reconciliation.Block{cluster, machine, second}}
	return map[string]struct {
		decided operationPlan
		want    ledgerSets
	}{
		"fresh apply": {
			decided: operationPlan{fresh: true, verb: reconciliation.Apply, binding: capabilityBinding{secrets: []string{"s1"}}, plan: reconciliation.Plan{Blocks: []reconciliation.Block{cluster}}},
			want:    ledgerSets{Reopen: []string{"created"}, Recorded: []string{"created"}, Collect: []string{"created"}, Base: "created"},
		},
		"fresh additive apply": {
			decided: operationPlan{fresh: true, verb: reconciliation.Apply, plan: reconciliation.Plan{Blocks: []reconciliation.Block{cluster}}},
			want:    ledgerSets{Recorded: []string{}},
		},
		"apply continuation": {
			decided: operationPlan{verb: reconciliation.Apply, operation: operationstore.Operation{ID: "op2", Verb: reconciliation.Apply, Bindings: []string{"b1"}}, plan: reconciliation.Plan{Blocks: []reconciliation.Block{cluster}}},
			want:    ledgerSets{Reopen: []string{"b1"}, Strict: []string{"b1"}, Recorded: []string{"b1"}, Collect: []string{"b1"}, Base: "b1"},
		},
		"restoring fresh apply": {
			decided: operationPlan{fresh: true, verb: reconciliation.Apply, restores: "op1", binding: capabilityBinding{secrets: []string{"s1"}},
				plan: reconciliation.Plan{Blocks: []reconciliation.Block{second}}, lineagePlan: lineagePlan, presents: presenting{lineage: "b1", steps: map[string]string{"m1": "b2"}}},
			want: ledgerSets{Reopen: []string{"b1", "b2", "created"}, Strict: []string{"b1", "b2"}, Recorded: []string{"created"}, Collect: []string{"created"},
				Base: "created", Steps: map[string]string{"c1": "b1", "m1": "b2"}},
		},
		"restoring apply continuation": {
			decided: operationPlan{verb: reconciliation.Apply, operation: operationstore.Operation{ID: "op2", Verb: reconciliation.Apply, Restores: "op1", Bindings: []string{"b3"}},
				plan: reconciliation.Plan{Blocks: []reconciliation.Block{second}}, lineagePlan: lineagePlan, presents: presenting{lineage: "b1", steps: map[string]string{"m1": "b2"}}},
			want: ledgerSets{Reopen: []string{"b1", "b2", "b3"}, Strict: []string{"b1", "b2", "b3"}, Recorded: []string{},
				Base: "b3", Steps: map[string]string{"c1": "b1", "m1": "b2"}},
		},
		"fresh destroy presenting several bindings": {
			decided: operationPlan{fresh: true, verb: reconciliation.Destroy, plan: reconciliation.Plan{Blocks: []reconciliation.Block{cluster, second, only, both}},
				presents: presenting{lineage: "b1", steps: map[string]string{"c2": "b2", "a1": "l-b4", "a2": "b2"}}, applyOnly: map[string]bool{"a1": true, "a2": true},
				release: []string{"b1", "b2", "l-b4"}},
			want: ledgerSets{Reopen: []string{"b1", "b2"}, Strict: []string{"b1", "b2"}, Lenient: []string{"l-b4"}, Recorded: []string{"b1", "b2"}, Collect: []string{"b1", "b2", "l-b4"},
				Base: "b1", Steps: map[string]string{"c2": "b2", "a1": "l-b4", "a2": "b2"}},
		},
		"replacing destroy": {
			decided: operationPlan{fresh: true, verb: reconciliation.Destroy, plan: reconciliation.Plan{Blocks: []reconciliation.Block{cluster}},
				presents: presenting{lineage: "b5"}, replacements: map[string]string{"b0": "b5", "b2": "b7"}, release: []string{"b0", "b5", "r1"}},
			want: ledgerSets{Reopen: []string{"b5"}, Strict: []string{"b5"}, Recorded: []string{"b5", "b7"}, Collect: []string{"b0", "b5", "r1", "b7"}, Base: "b5"},
		},
		"staged destroy": {
			decided: operationPlan{fresh: true, verb: reconciliation.Destroy, plan: reconciliation.Plan{Blocks: []reconciliation.Block{cluster}},
				keptBlocks: []reconciliation.Block{machine, kept}, presents: presenting{lineage: "b1", steps: map[string]string{"m1": "b2", "c3": "b3"}}},
			want: ledgerSets{Reopen: []string{"b1", "b2"}, Strict: []string{"b1", "b2"}, Recorded: []string{"b1", "b2"}, Collect: []string{"b1", "b2"},
				Base: "b1", Steps: map[string]string{"m1": "b2", "c3": "b3"}},
		},
		"rebound destroy continuation": {
			decided: operationPlan{verb: reconciliation.Destroy, operation: operationstore.Operation{ID: "op3", Verb: reconciliation.Destroy, Bindings: []string{"b1", "b9"}, Rebound: map[string]string{"b8": "b9"}},
				plan: reconciliation.Plan{Blocks: []reconciliation.Block{cluster}}, presents: presenting{lineage: "b1"}, replacements: map[string]string{"b8": "b9"}, release: []string{"b1", "s1"}},
			want: ledgerSets{Reopen: []string{"b1"}, Strict: []string{"b1"}, Recorded: []string{"b1", "b9"}, Collect: []string{"b1", "s1", "b9"}, Base: "b1"},
		},
		"finalizing destroy": {
			decided: operationPlan{fresh: true, finalize: true, verb: reconciliation.Destroy, plan: reconciliation.Plan{Blocks: []reconciliation.Block{cluster}}, presents: presenting{lineage: "b1"}},
			want:    ledgerSets{Reopen: []string{"b1"}, Recorded: []string{"b1"}, Collect: []string{"b1"}, Base: "b1"},
		},
		"noop apply continuation": {
			decided: operationPlan{noop: true, verb: reconciliation.Apply, operation: operationstore.Operation{ID: "op2", Verb: reconciliation.Apply, Bindings: []string{"b1"}}, plan: reconciliation.Plan{Blocks: []reconciliation.Block{cluster}}},
			want:    ledgerSets{Reopen: []string{"b1"}, Recorded: []string{"b1"}, Collect: []string{"b1"}, Base: "b1"},
		},
		"unclaimed destroy": {
			decided: operationPlan{fresh: true, unclaimed: true, verb: reconciliation.Destroy, presents: presenting{lineage: "b1"}},
			want:    ledgerSets{Reopen: []string{"b1"}, Recorded: []string{"b1"}, Collect: []string{"b1"}, Base: "b1"},
		},
	}
}

// TestBindingLedgerDerivesEveryBindingSetOnce pins the sets every transition
// reopens, reopens leniently, records and gives back, as the one derivation
// the executor, the lost-binding refusals and the rebind read.
func TestBindingLedgerDerivesEveryBindingSetOnce(t *testing.T) {
	t.Parallel()
	for name, test := range bindingLedgerCases() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			binder := &ledgerBinder{}
			service := NewForTest(TestConfig{Binder: binder, Capabilities: claimResolver{{Kind: string(api.Machine)}: ledgerMachine{}}})
			opened, err := service.serving(command{}).bind(context.Background(), testContextName, test.decided)
			if err != nil {
				t.Fatalf("bind: %v", err)
			}
			got := ledgerSets{
				Reopen: binder.reopened, Strict: opened.ledger.Strict, Lenient: opened.unreopened, Recorded: opened.ledger.Recorded,
				Collect: opened.ledger.released(),
				Base:    opened.material.base, Steps: opened.material.steps,
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("binding sets\n got %#v\nwant %#v", got, test.want)
			}
		})
	}
}

// ledgerMachine answers only the facts of a kept Machine's own step.
type ledgerMachine struct{ Capability }

func (c ledgerMachine) Facts(block reconciliation.Block) (Facts, error) {
	return ownFacts(c, block), nil
}
