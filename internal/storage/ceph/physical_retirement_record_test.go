package ceph

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestPhysicalRetirementHoldsNothingLive(t *testing.T) {
	capability, execution, _, _ := physicalRetirementFixture(t)
	applied, err := capability.Observe(context.Background(), execution)
	if err != nil || applied.Effect != reconciliation.EffectCompleted {
		t.Fatalf("the policy observation read %+v (%v)", applied, err)
	}
	record := lifecycle.BlockEvidence{Block: execution.Block, Operation: execution.ApplyOperation, Evidence: applied.Evidence}
	if !capability.RecordProves(record) {
		t.Fatal("the apply record of a physical retirement does not prove its policy")
	}
	removed, err := capability.ObserveRemoval(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	var recorded PhysicalRetirementEvidence
	if err := json.Unmarshal(applied.Evidence, &recorded); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*PhysicalRetirementEvidence){
		"another request": func(e *PhysicalRetirementEvidence) { e.Request = strings.Repeat("0", 64) },
		"a foreign FSID":  func(e *PhysicalRetirementEvidence) { e.FSID = foreignFSID },
		"another cluster": func(e *PhysicalRetirementEvidence) { e.Cluster = "other" },
		"an earlier apply": func(e *PhysicalRetirementEvidence) {
			e.Owner = "op-" + strings.Repeat("a", 32)
			e.FSID = FSIDFor(e.Owner, e.Cluster)
		},
	} {
		mismatched := recorded
		change(&mismatched)
		data, _ := json.Marshal(mismatched)
		record.Evidence = data
		if capability.RecordProves(record) {
			t.Errorf("a record of %s proves the policy", name)
		}
	}
	record.Evidence = removed.Evidence
	if capability.RecordProves(record) {
		t.Error("a retired policy's record proves the apply")
	}
}
