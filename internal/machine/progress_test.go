package machine

import "testing"

func TestMachineProgressKeepsRetainedAndAbandonedResidueInEitherOrder(t *testing.T) {
	applied := HeldBlock{Relation: Prepares, OwnershipState: OwnershipState{Verb: VerbApply, State: BlockDone, Life: LifeRealized}}
	retained := HeldBlock{Relation: Claims, OwnershipState: OwnershipState{Verb: VerbDestroy, State: BlockDone, Life: LifeRetained}}
	abandoned := HeldBlock{Relation: Prepares, OwnershipState: OwnershipState{Verb: VerbDestroy, State: BlockDone, Life: LifeAbandoned}}
	for _, test := range []struct {
		steps []HeldBlock
		want  HeldBlock
	}{
		{[]HeldBlock{applied, retained}, retained},
		{[]HeldBlock{retained, applied}, retained},
		{[]HeldBlock{retained, abandoned}, abandoned},
		{[]HeldBlock{abandoned, retained}, abandoned},
	} {
		if got := Progress(test.steps); got != test.want.OwnershipState {
			t.Fatalf("progress = %+v, want %+v", got, test.want.OwnershipState)
		}
	}
}

func TestPendingMachineRemainsVisibleOnlyWhenDeclared(t *testing.T) {
	block := HeldBlock{Relation: Realizes, OwnershipState: OwnershipState{Verb: VerbApply, State: BlockPending, Life: LifeAbsent}}
	if block.HoldsMachine() || Progress([]HeldBlock{block}).State != BlockPending {
		t.Fatalf("a pending Machine: held %t, progress %+v", block.HoldsMachine(), Progress([]HeldBlock{block}))
	}
}
