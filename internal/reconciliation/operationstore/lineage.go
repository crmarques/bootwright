package operationstore

import (
	"context"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// LineageReader reads the frozen identity and plan of an operation.
type LineageReader interface {
	ReadOperation(context.Context, string) (Operation, error)
	ReadPlan(context.Context, string) (reconciliation.Plan, error)
}

// LineageMember identifies an apply or removal and the part of its frozen plan
// that contributes to the lineage. A completed staged destroy contributes its
// take-back list without its executable removal plan.
type LineageMember struct {
	Operation Operation
	Plan      reconciliation.Plan
	TakenBack []string
}

// Lineage uses non-replacing reads when a store sizes a prospective removal.
func (s *Store) Lineage(ctx context.Context, head Operation, plan reconciliation.Plan) ([]LineageMember, error) {
	return WalkLineage(ctx, retainedLineageReads{s}, head, plan)
}

type retainedLineageReads struct{ *Store }

func (s retainedLineageReads) ReadOperation(ctx context.Context, id string) (Operation, error) {
	operation, _, err := s.readOperation(ctx, id)
	return operation, err
}

// WalkLineage reads an apply chain oldest first, with the supplied head last.
func WalkLineage(ctx context.Context, reader LineageReader, head Operation, plan reconciliation.Plan) ([]LineageMember, error) {
	if head.Verb != reconciliation.Apply {
		return nil, RecordsDamaged.Fail("the operation "+head.ID+" heads a lineage and is no apply", "")
	}
	chain := []LineageMember{{Operation: head, Plan: plan}}
	seen := map[string]bool{head.ID: true}
	const links = "the applies this operation adds to"
	for next := head; next.Predecessor != ""; {
		id := next.Predecessor
		if err := visitLineageLink(ctx, seen, id, links); err != nil {
			return nil, err
		}
		if next.Restores != "" {
			if err := visitLineageLink(ctx, seen, next.Restores, links); err != nil {
				return nil, err
			}
			restored, err := ReadRestored(ctx, reader, next.Restores, id)
			if err != nil {
				return nil, err
			}
			chain = append(chain, restored)
		}
		record, err := reader.ReadOperation(ctx, id)
		if err != nil {
			return nil, err
		}
		if record.Verb != reconciliation.Apply {
			return nil, RecordsDamaged.Fail("the operation this apply adds to is no apply", "")
		}
		plan, err := reader.ReadPlan(ctx, id)
		if err != nil {
			return nil, err
		}
		chain = append(chain, LineageMember{Operation: record, Plan: plan})
		next = record
	}
	slices.Reverse(chain)
	return chain, nil
}

// ReadRestored reads the staged removal that contributes its taken-back set.
func ReadRestored(ctx context.Context, reader LineageReader, id, predecessor string) (LineageMember, error) {
	restored, err := reader.ReadOperation(ctx, id)
	if err != nil {
		return LineageMember{}, err
	}
	if !RestoresApply(restored, predecessor) {
		return LineageMember{}, RecordsDamaged.Fail("the operation the apply after "+predecessor+" restores is no completed staged destroy of it", "")
	}
	return LineageMember{
		Operation: restored,
		Plan:      reconciliation.Plan{Verb: reconciliation.Destroy},
		TakenBack: slices.Clone(restored.Stage.TakenBack),
	}, nil
}

// RestoresApply is the completed staged removal a restoring apply can undo.
func RestoresApply(removal Operation, predecessor string) bool {
	return removal.Verb == reconciliation.Destroy && removal.Stage != nil && removal.State == reconciliation.OperationDone && removal.Source == predecessor
}

// WalkReplaced reads the removals of the same source from nearest to oldest.
// The bound includes the supplied removal, which is excluded from the result.
func WalkReplaced(ctx context.Context, reader LineageReader, head Operation) ([]LineageMember, error) {
	seen := map[string]bool{head.ID: true}
	var chain []LineageMember
	for id := head.Replaces; id != ""; {
		if err := visitLineageLink(ctx, seen, id, "the removals this operation replaces"); err != nil {
			return nil, err
		}
		record, err := reader.ReadOperation(ctx, id)
		if err != nil {
			return nil, err
		}
		if record.Verb != reconciliation.Destroy || record.Source != head.Source {
			return nil, RecordsDamaged.Fail("the operation this removal replaces is no removal of the same apply", "")
		}
		plan, err := reader.ReadPlan(ctx, id)
		if err != nil {
			return nil, err
		}
		chain = append(chain, LineageMember{Operation: record, Plan: plan})
		id = record.Replaces
	}
	return chain, nil
}

func visitLineageLink(ctx context.Context, seen map[string]bool, id, subject string) error {
	switch {
	case seen[id]:
		return RecordsDamaged.Fail(subject+" name one another in a cycle", "")
	case len(seen) >= MaxOperations:
		return RecordsDamaged.Fail(subject+" exceed the operations a context retains", "")
	}
	seen[id] = true
	return ctx.Err()
}
