package operationstore

import (
	"context"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// RemovalOperations counts the removal of what the context owns or plans and one removal that replaces it.
const RemovalOperations = 2

// RemovalDirectories counts the directories of those removals: a staged
// destroy at each floor, the removal that widens them, and one that replaces it.
func RemovalDirectories() int { return 1 + len(reconciliation.Floors()) + 1 }

// Room is what the area keeps free for those removals; only they write into it.
type Room struct {
	Operations int
	Entries    int
	Bytes      int64
}

// RoomOf: two first passes and plans of plan bytes, and the reserves.
func RoomOf(blocks, plan int) Room {
	pass := removalPass(blocks, plan)
	return Room{Operations: RemovalDirectories(), Entries: RemovalOperations*(pass.entries-1) + ReservedEntries, Bytes: RemovalOperations*pass.bytes + ReservedBytes}
}

func RemovalBlocks(plan reconciliation.Plan) int {
	return len(plan.Blocks) + reconciliation.StopGateBound(plan)
}

func LargestAdmittedPlan() int {
	blocks := 0
	for worstCaseFits(blocks + 1) {
		blocks++
	}
	return blocks
}

func worstCaseFits(blocks int) bool {
	registration := MaxPlanBytes + MaxOperationBytes + MaxIndexBytes
	own, room := removalPass(blocks, registration), RoomOf(2*blocks, registration)
	return own.entries-1+room.Entries <= MaxEntries && own.bytes+room.Bytes <= MaxBytes
}

func removalPass(blocks, registration int) reservation {
	return reservation{entries: 5 + 3*blocks + 1, bytes: int64(registration) + int64(blocks)*FirstPassBlockBytes}
}

type Capacity struct {
	InvocationReceipts int
	InvocationBytes    int
	Operations         int
	Entries            int
	Bytes              int64
}

func (s *Store) CapacityUsage(ctx context.Context) (Capacity, error) {
	history, ledger, err := s.readInvocations(ctx)
	if err != nil {
		return Capacity{}, err
	}
	claimed, err := s.Claimed(ctx)
	if err != nil {
		return Capacity{}, err
	}
	entries, size, err := s.area.Usage(ctx)
	if err != nil {
		return Capacity{}, err
	}
	return Capacity{InvocationReceipts: len(history.Receipts), InvocationBytes: len(ledger),
		Operations: len(claimed), Entries: entries, Bytes: size}, nil
}

func (s *Store) RoomFor(ctx context.Context, verb reconciliation.Verb) (bool, error) {
	plan, err := reconciliation.NewPlan(verb, nil)
	if err != nil {
		return false, err
	}
	claimed, err := s.Claimed(ctx)
	if err != nil {
		return false, err
	}
	err = admitOperations(len(claimed), plan)
	if err == nil {
		var registration int
		registration, err = ClaimRegistrationBytes(plan)
		if err == nil {
			err = s.admit(ctx, Operation{}, plan, registration)
		}
	}
	if AtTheBound(err) {
		return false, nil
	}
	return err == nil, err
}

// ClaimRegistrationBytes is the first apply's own registration envelope,
// before secret bindings and the exact immutable registration are available.
// It is charged independently of the reserved removal bytes.
func ClaimRegistrationBytes(plan reconciliation.Plan) (int, error) {
	if plan.Verb != reconciliation.Apply {
		return 0, nil
	}
	frozen, err := encode(plan, MaxPlanBytes)
	if err != nil {
		return 0, boundError("lifecycle plan exceeds its encoded plan limit")
	}
	index, err := encode(Index{Version: IndexVersion, Current: "op-00000000000000000000000000000000"}, MaxIndexBytes)
	if err != nil {
		return 0, err
	}
	return len(frozen) + MaxOperationBytes + len(index), nil
}
