package lifecycle

import (
	"context"
	"fmt"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const capacityWarningPercent = 80

type CapacityRow struct {
	Resource string
	Label    string
	Unit     string
	Used     int64
	Limit    int64
}

type Capacity struct {
	Rows     []CapacityRow
	Warnings []string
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
	evidence, readable := reconciliation.ReadEvidence(view.Evidence())
	return newCapacity(used, input, readable && evidence == reconciliation.PristineEvidence())
}

func newCapacity(used operationstore.Capacity, input InputCapacity, pristine bool) *Capacity {
	fresh := reconciliation.Plan{Verb: reconciliation.Apply}
	result := &Capacity{Rows: []CapacityRow{
		{"applyInvocations", "Apply invocations", "count", int64(used.InvocationReceipts), operationstore.MaxApplyInvocations},
		{"invocationReceipts", "Invocation receipts", "count", int64(used.InvocationReceipts), operationstore.MaxInvocationReceipts},
		{"invocationBytes", "Invocation history bytes", "bytes", int64(used.InvocationBytes), operationstore.MaxInvocationHistoryBytes},
		{"selections", "Desired selections", "count", int64(input.Selections), int64(input.SelectionLimit)},
		{"revisions", "Input revisions", "count", int64(input.Revisions), int64(input.RevisionLimit)},
		{"operations", "Retained operations", "count", int64(used.Operations), operationstore.MaxOperations},
		{"operationEntries", "Operation area entries", "count", int64(used.Entries), int64(operationstore.MaxEntries - operationstore.AdmissionEntries(fresh))},
		{"operationBytes", "Operation area bytes", "bytes", used.Bytes, operationstore.MaxBytes - operationstore.AdmissionBytes(fresh, 0)},
	}, Warnings: []string{}}
	for _, row := range result.Rows {
		if row.Resource == "revisions" && pristine {
			continue
		}
		if row.Limit > 0 && row.Used*100 >= row.Limit*capacityWarningPercent {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s are at %d percent of their limit (%d of %d); the refusal at the limit names the exit",
				row.Label, row.Used*100/row.Limit, row.Used, row.Limit))
		}
	}
	return result
}
