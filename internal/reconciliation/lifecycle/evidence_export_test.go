package lifecycle

import (
	"errors"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func evidenceBlock(id string, dependencies, prerequisites []string) reconciliation.Block {
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: id, Dependencies: dependencies, Prerequisites: prerequisites}}
}

func evidencePlan() reconciliation.Plan {
	return reconciliation.Plan{Blocks: []reconciliation.Block{
		evidenceBlock("root", nil, nil),
		evidenceBlock("middle", []string{"root"}, nil),
		evidenceBlock("bystander", nil, nil),
		evidenceBlock("leaf", []string{"middle"}, []string{"earlier-b", "earlier-a"}),
	}}
}

func evidenceIDs(proved []BlockEvidence) []string {
	var ids []string
	for _, evidence := range proved {
		ids = append(ids, evidence.Block.ID)
	}
	return ids
}

func echoLookup() EvidenceLookup {
	return EvidenceLookup{
		Dependency:   func(block reconciliation.Block) (BlockEvidence, error) { return BlockEvidence{Block: block}, nil },
		Prerequisite: func(id string) (BlockEvidence, error) { return BlockEvidence{Block: evidenceBlock(id, nil, nil)}, nil },
	}
}

func TestProvedEvidenceIsDirectDependenciesThenPrerequisites(t *testing.T) {
	t.Parallel()
	plan := evidencePlan()
	leaf := plan.Blocks[3]
	proved, err := ProvedEvidence(reconciliation.Apply, plan, leaf, echoLookup())
	if err != nil || !slices.Equal(evidenceIDs(proved), []string{"middle", "earlier-b", "earlier-a"}) {
		t.Fatalf("proved %v (%v), want the direct dependency then the prerequisites in the order the block names them", evidenceIDs(proved), err)
	}
	if removal, err := ProvedEvidence(reconciliation.Destroy, plan, leaf, echoLookup()); err != nil || removal != nil {
		t.Fatalf("a removal was handed %v (%v), want nothing", evidenceIDs(removal), err)
	}
	for _, dropped := range []string{"middle", "earlier-a"} {
		lookup := echoLookup()
		refusal := errors.New("no evidence for " + dropped)
		lookup.Dependency = func(block reconciliation.Block) (BlockEvidence, error) {
			if block.ID == dropped {
				return BlockEvidence{}, refusal
			}
			return BlockEvidence{Block: block}, nil
		}
		lookup.Prerequisite = func(id string) (BlockEvidence, error) {
			if id == dropped {
				return BlockEvidence{}, refusal
			}
			return BlockEvidence{Block: evidenceBlock(id, nil, nil)}, nil
		}
		if _, err := ProvedEvidence(reconciliation.Apply, plan, leaf, lookup); !errors.Is(err, refusal) {
			t.Fatalf("dropping %s composed evidence anyway (%v)", dropped, err)
		}
	}
}

func TestApplyEvidenceIsTheWholeDependencyChainInPlanOrder(t *testing.T) {
	t.Parallel()
	plan := evidencePlan()
	proved, err := ApplyEvidence(plan, "leaf", func(block reconciliation.Block) (BlockEvidence, error) { return BlockEvidence{Block: block}, nil })
	if err != nil || !slices.Equal(evidenceIDs(proved), []string{"root", "middle"}) {
		t.Fatalf("applied %v (%v), want the transitive chain without the bystander or the block", evidenceIDs(proved), err)
	}
	refusal := errors.New("no evidence for root")
	if _, err := ApplyEvidence(plan, "leaf", func(block reconciliation.Block) (BlockEvidence, error) {
		if block.ID == "root" {
			return BlockEvidence{}, refusal
		}
		return BlockEvidence{Block: block}, nil
	}); !errors.Is(err, refusal) {
		t.Fatalf("dropping a distant dependency composed evidence anyway (%v)", err)
	}
	if _, err := ApplyEvidence(plan, "absent", nil); len(diagnostics.Of(err)) == 0 {
		t.Fatalf("a block the plan does not freeze composed evidence (%v)", err)
	}
}
