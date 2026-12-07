package lifecycle

import (
	"cmp"
	"context"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (s engine) addonObjectInventory(ctx context.Context, store OperationStore, read inventoryRead) ([]AddonObjectSummary, error) {
	var objects []AddonObjectSummary
	lostRecords := map[int][]string{}
	for _, holding := range read.fold.Holdings() {
		if holding.Incarnation < 0 || holding.Life != reconciliation.LifeRealized {
			continue
		}
		block := holding.Created
		reader, ok := s.capabilityOf(block).(AddonObjectInventory)
		if !ok {
			continue
		}
		lost, err := read.lineage.lostPendingRemoval(ctx, store, holding, lostRecords)
		if err != nil {
			return nil, err
		}
		if lost {
			continue
		}
		owner := read.lineage[holding.Incarnation].operation.ID
		evidence, err := settledPreviousEvidence(ctx, store, owner, block.ID)
		if err != nil {
			return nil, err
		}
		if len(evidence) == 0 {
			continue
		}
		for _, object := range reader.OwnedClusterObjects(block, evidence) {
			objects = append(objects, AddonObjectSummary{Instance: block.Object, Step: block.ID, AddonClusterObject: object})
		}
	}
	slices.SortFunc(objects, func(a, b AddonObjectSummary) int {
		return cmp.Or(cmp.Compare(a.Instance, b.Instance), cmp.Compare(a.Group, b.Group),
			cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Namespace, b.Namespace),
			cmp.Compare(a.Name, b.Name), cmp.Compare(a.Step, b.Step))
	})
	return objects, nil
}
