package engine

import (
	"github.com/crmarques/bootwright/internal/plan"
	"testing"
)

// Proves: PLAN-27, CEPH-RESOURCES-44
func TestImmutableBacking(t *testing.T) {
	rec := Record{Request: "old", ImmutableMembers: map[string]string{"1": "original"}}
	if changedImmutable(plan.Step{ImmutableMembers: map[string]string{"2": "new"}}, rec) {
		t.Fatal("blocked addition")
	}
	if !changedImmutable(plan.Step{ImmutableMembers: map[string]string{"1": "replacement"}}, rec) {
		t.Fatal("accepted new backing")
	}
}
