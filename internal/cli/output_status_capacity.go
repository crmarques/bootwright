package cli

import (
	"strconv"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type statusCapacity struct {
	Limits   []statusCapacityRow `json:"limits"`
	Warnings []string            `json:"warnings"`
}

type statusCapacityRow struct {
	Resource string `json:"resource"`
	Unit     string `json:"unit"`
	Used     int64  `json:"used"`
	Limit    int64  `json:"limit"`
}

var capacityHeadings = map[string]string{
	"applyInvocations":   "Apply invocations",
	"invocationReceipts": "Invocation receipts",
	"invocationBytes":    "Invocation history bytes",
	"selections":         "Desired selections",
	"revisions":          "Input revisions",
	"operations":         "Retained operations",
	"operationEntries":   "Operation area entries",
	"operationBytes":     "Operation area bytes",
}

func displayStatusCapacity(capacity *lifecycle.Capacity) *statusCapacity {
	if capacity == nil {
		return nil
	}
	out := &statusCapacity{Limits: make([]statusCapacityRow, 0, len(capacity.Rows)), Warnings: displayLines(capacity.Warnings)}
	for _, row := range capacity.Rows {
		out.Limits = append(out.Limits, statusCapacityRow{Resource: escapeDisplayLine(row.Resource), Unit: escapeDisplayLine(row.Unit), Used: row.Used, Limit: row.Limit})
	}
	return out
}

func writeStatusCapacity(text *display, capacity *lifecycle.Capacity) {
	if capacity == nil {
		return
	}
	text.section("Capacity")
	fields := make([]field, 0, len(capacity.Rows))
	for _, row := range capacity.Rows {
		fields = append(fields, field{Label: capacityHeadings[row.Resource], Value: strconv.FormatInt(row.Used, 10) + " of " + strconv.FormatInt(row.Limit, 10)})
	}
	text.fields(fields...)
	if len(capacity.Warnings) != 0 {
		text.lines(capacity.Warnings)
	}
}
