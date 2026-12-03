package cli

import "github.com/crmarques/bootwright/internal/reconciliation/lifecycle"

func capacityStatus(rows []lifecycle.CapacityRow, warnings []string) *lifecycle.StatusResult {
	return &lifecycle.StatusResult{
		Context:        lifecycle.ContextIdentity{Name: "lab", Revision: additiveRevision, Mode: "ready"},
		SetupChecks:    []lifecycle.SetupCheck{{ID: "controller-binding", Status: "pending"}},
		Desired:        lifecycle.DesiredSummary{Revision: additiveRevision, Environment: "lab", Files: 6, Objects: 6},
		Handoff:        lifecycle.HandoffSummary{Reasons: []string{"no apply has run"}},
		NextSteps:      []string{"bootwright apply --dry-run --context lab", "bootwright apply --context lab"},
		Contradictions: []string{},
		Capacity:       &lifecycle.Capacity{Rows: rows, Warnings: warnings},
	}
}

func capacityRows(applyInvocations, selections, operations int64) []lifecycle.CapacityRow {
	return []lifecycle.CapacityRow{
		{Resource: "applyInvocations", Unit: "count", Used: applyInvocations, Limit: 256},
		{Resource: "invocationReceipts", Unit: "count", Used: applyInvocations, Limit: 4096},
		{Resource: "invocationBytes", Unit: "bytes", Used: applyInvocations * 400, Limit: 2 << 20},
		{Resource: "selections", Unit: "count", Used: selections, Limit: 4096},
		{Resource: "revisions", Unit: "count", Used: 2, Limit: 4096},
		{Resource: "operations", Unit: "count", Used: operations, Limit: 1024},
		{Resource: "operationEntries", Unit: "count", Used: operations * 9, Limit: 8192},
		{Resource: "operationBytes", Unit: "bytes", Used: operations * 20000, Limit: 64 << 20},
	}
}

func capacityGoldens() []cliGolden {
	roomy := func(r *dispatchRecord) { r.result.lifecycleStatus = capacityStatus(capacityRows(3, 2, 4), []string{}) }
	full := func(r *dispatchRecord) {
		r.result.lifecycleStatus = capacityStatus(capacityRows(210, 4000, 4), []string{
			"Apply invocations are at 82 percent of their limit (210 of 256); the refusal at the limit names the exit",
			"Desired selections are at 97 percent of their limit (4000 of 4096); the refusal at the limit names the exit",
		})
	}
	return []cliGolden{
		{golden: "cli-status-capacity", args: "status", record: roomy},
		{golden: "cli-status-capacity-json", args: "status --output json", record: roomy},
		{golden: "cli-status-capacity-warning", args: "status", record: full},
		{golden: "cli-status-capacity-warning-json", args: "status --output json", record: full},
	}
}
