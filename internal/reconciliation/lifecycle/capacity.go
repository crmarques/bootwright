package lifecycle

import (
	"context"
	"fmt"

	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const capacityWarningPercent = 80

type CapacityRow struct {
	Resource string
	Unit     string
	Used     int64
	Limit    int64
}

type Capacity struct {
	Rows     []CapacityRow
	Warnings []string
}

var capacityLabels = map[string]string{
	"applyInvocations":   "Apply invocations",
	"invocationReceipts": "Invocation receipts",
	"invocationBytes":    "Invocation history bytes",
	"selections":         "Desired selections",
	"revisions":          "Input revisions",
	"operations":         "Retained operations",
	"operationEntries":   "Operation area entries",
	"operationBytes":     "Operation area bytes",
}

func capacity(ctx context.Context, view View, store OperationStore) *Capacity {
	used, err := store.CapacityUsage(ctx)
	if err != nil {
		return nil
	}
	input, err := view.InputCapacity(ctx)
	if err != nil {
		return nil
	}
	return newCapacity(used, input)
}

func newCapacity(used operationstore.Capacity, input InputCapacity) *Capacity {
	result := &Capacity{Rows: []CapacityRow{
		{"applyInvocations", "count", int64(used.InvocationReceipts), operationstore.MaxApplyInvocations},
		{"invocationReceipts", "count", int64(used.InvocationReceipts), operationstore.MaxInvocationReceipts},
		{"invocationBytes", "bytes", int64(used.InvocationBytes), operationstore.MaxInvocationHistoryBytes},
		{"selections", "count", int64(input.Selections), int64(input.SelectionLimit)},
		{"revisions", "count", int64(input.Revisions), int64(input.RevisionLimit)},
		{"operations", "count", int64(used.Operations), operationstore.MaxOperations},
		{"operationEntries", "count", int64(used.Entries), operationstore.MaxEntries},
		{"operationBytes", "bytes", used.Bytes, operationstore.MaxBytes},
	}, Warnings: []string{}}
	for _, row := range result.Rows {
		if row.Limit > 0 && row.Used*100 >= row.Limit*capacityWarningPercent {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s are at %d percent of their limit (%d of %d); the refusal at the limit names the exit",
				capacityLabels[row.Resource], row.Used*100/row.Limit, row.Used, row.Limit))
		}
	}
	return result
}
