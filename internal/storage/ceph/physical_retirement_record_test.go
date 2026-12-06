package ceph

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestPhysicalRetirementHoldsNothingLive(t *testing.T) {
	capability, execution, _, _ := physicalRetirementFixture(t)
	applied, err := capability.Observe(context.Background(), execution)
	if err != nil || applied.Effect != reconciliation.EffectCompleted {
		t.Fatalf("the policy observation read %+v (%v)", applied, err)
	}
	if !capability.RecordProves(execution.Block, applied.Evidence) {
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
	} {
		mismatched := recorded
		change(&mismatched)
		data, _ := json.Marshal(mismatched)
		if capability.RecordProves(execution.Block, data) {
			t.Errorf("a record of %s proves the policy", name)
		}
	}
	if capability.RecordProves(execution.Block, removed.Evidence) {
		t.Error("a retired policy's record proves the apply")
	}
}
