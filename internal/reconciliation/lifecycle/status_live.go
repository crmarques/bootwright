package lifecycle

import (
	"context"
	"path"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// liveBlocks lists each running block in plan order with its newest attempt's
// output and latest file modification. A block an interrupted invocation
// left running counts, and an unreadable log area reads as not yet written.
func liveBlocks(ctx context.Context, store OperationStore, reference, id string, plan reconciliation.Plan, states reconciliation.BlockStates, attempts map[string]int) ([]LiveBlock, error) {
	live := []LiveBlock{}
	for _, block := range plan.Blocks {
		if states.Of(block.ID) != reconciliation.BlockRunning || attempts[block.ID] < 1 {
			continue
		}
		entry := LiveBlock{Block: block.ID, Attempt: attempts[block.ID]}
		activity, err := store.AttemptActivity(ctx, id, block.ID, entry.Attempt)
		if err == nil {
			entry.LastUpdate = activity.LastUpdate
		}
		if output := activity.Output; err == nil && output.Path != "" {
			entry.Resolution, entry.Output, entry.Present, entry.Bytes = output.Resolution, path.Join(reference, output.Path), true, output.Size
		} else if entry.Output, err = pendingOutput(reference, id, block.ID, entry.Attempt); err != nil {
			return nil, err
		}
		live = append(live, entry)
	}
	return live, nil
}

func pendingOutput(reference, id, block string, attempt int) (string, error) {
	named, err := (operationstore.OutputRef{Kind: operationstore.OutputAttempt, Operation: id, Block: block, Attempt: attempt}).Path()
	if err != nil {
		return "", err
	}
	return path.Join(reference, named), nil
}
