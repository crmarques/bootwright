package cli

import "github.com/crmarques/bootwright/internal/reconciliation/lifecycle"

func owedStatus() *lifecycle.StatusResult {
	result := liveStatus(false)
	result.MutationActive = false
	result.NextSteps = []string{"bootwright apply --context lab"}
	result.Handoff = lifecycle.HandoffSummary{Reasons: []string{"the apply's finalization is owed at read time, or a later apply had not registered; bootwright apply --context lab finishes it without effects, and over a changed input then also plans the change"}}
	summary := result.Lifecycle
	summary.State, summary.Next, summary.Live, summary.Finalization = "done", "none", []lifecycle.LiveBlock{}, lifecycle.FinalizationOwed
	for i := range summary.Blocks {
		summary.Blocks[i].State = "done"
	}
	return result
}

func registrationStatus(active bool) *lifecycle.StatusResult {
	state := lifecycle.RegistrationInterrupted
	if active {
		state = lifecycle.RegistrationRegistering
	}
	return &lifecycle.StatusResult{
		Context:        lifecycle.ContextIdentity{Name: "lab", Revision: additiveRevision, Mode: "ready"},
		MutationActive: active,
		SetupChecks:    []lifecycle.SetupCheck{{ID: "controller-binding", Status: "ready"}},
		Desired:        lifecycle.DesiredSummary{Revision: additiveRevision, Environment: "lab", Files: 6, Objects: 6},
		Secrets:        lifecycle.SecretSummary{Declared: 1},
		Handoff:        lifecycle.HandoffSummary{Reasons: []string{"no apply is recorded"}},
		NextSteps:      []string{"bootwright apply --dry-run --context lab", "bootwright apply --context lab", "bootwright destroy --context lab"},
		Registration:   &lifecycle.RegistrationSummary{State: state, Reservations: 2},
		Contradictions: []string{},
	}
}
