package lifecycle

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type hostedOn struct {
	*testCapability
	host string
}

func (h hostedOn) Facts(reconciliation.Block) (Facts, error) {
	if h.host == "" {
		return Facts{}, nil
	}
	return Facts{}.Of(RunsOn, h.host), nil
}

func TestThePendingCutHoldsWhatWaitsOnAPendingMachine(t *testing.T) {
	t.Parallel()
	service := NewForTest(TestConfig{Capabilities: keptResolver{
		{Kind: "Machine", Implementation: "machine-v1"}: hostedOn{testCapability: &testCapability{}},
		{Kind: "Machine", Implementation: "install-v1"}: hostedOn{testCapability: &testCapability{}},
		{Kind: "Probe", Implementation: "probe-on-a"}:   hostedOn{testCapability: &testCapability{}, host: "storage-a"},
		{Kind: "Probe", Implementation: "probe-on-b"}:   hostedOn{testCapability: &testCapability{}, host: "node-b"},
		{Kind: "Report", Implementation: "probe-on-b"}:  hostedOn{testCapability: &testCapability{}, host: "node-b"},
	}})
	shape := reconciliation.BlockDefinition{ID: "os-install-storage-a", Kind: "Machine", Object: "storage-a", Implementation: "install-v1", Dependencies: []string{"machine-storage-a"}}
	definitions := []reconciliation.BlockDefinition{
		{ID: "machine-storage-a", Kind: "Machine", Object: "storage-a", Implementation: "machine-v1"},
		shape,
		{ID: "probe-storage-a", Kind: "Probe", Object: "a", Implementation: "probe-on-a"},
		{ID: "report", Kind: "Report", Object: "report", Implementation: "probe-on-b", Dependencies: []string{"probe-storage-a", "probe-node-b"}},
		{ID: "machine-node-b", Kind: "Machine", Object: "node-b", Implementation: "machine-v1"},
		{ID: "probe-node-b", Kind: "Probe", Object: "b", Implementation: "probe-on-b", Dependencies: []string{"machine-node-b"}},
	}
	kept, err := service.pendingClosure(slices.Clone(definitions), []reconciliation.BlockDefinition{shape})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, definition := range kept {
		ids = append(ids, definition.ID)
	}
	if want := []string{"machine-node-b", "probe-node-b"}; !slices.Equal(ids, want) {
		t.Fatalf("the pending cut keeps %v, want %v", ids, want)
	}
	if unchanged, err := service.pendingClosure(slices.Clone(definitions), nil); err != nil || len(unchanged) != len(definitions) {
		t.Fatalf("with no pending shape the cut keeps %d of %d blocks: %v", len(unchanged), len(definitions), err)
	}
}
