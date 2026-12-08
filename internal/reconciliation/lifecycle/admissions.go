package lifecycle

import (
	"context"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type AdmissionPoint string

const (
	AdmitInvocation AdmissionPoint = "invocation"
	AdmitAttempt    AdmissionPoint = "attempt"
)

type Admission struct {
	ID       string
	Point    AdmissionPoint
	Guard    func(reconciliation.Plan, reconciliation.Block) bool
	Deferred string
	Check    AdmissionCheck
}

type AdmissionRequest struct {
	ContextName        string
	ContextOwnershipID string
	Catalog            api.Catalog
	Plan               reconciliation.Plan
	Starting           []reconciliation.Block
	Owned              map[string]ObjectOwnership
	States             reconciliation.BlockStates
	Block              reconciliation.Block
	DryRun             bool
}

const (
	CheckPassed   = "passed"
	CheckFailed   = "failed"
	CheckUnknown  = "unknown"
	CheckDeferred = "deferred"
)

func (a Admission) guards(plan reconciliation.Plan, blocks []reconciliation.Block) bool {
	if a.Guard == nil {
		return true
	}
	for _, block := range blocks {
		if a.Guard(plan, block) {
			return true
		}
	}
	return false
}

func invocationRows(ctx context.Context, admissions []Admission, request AdmissionRequest) ([]PlanCheck, error) {
	var rows []PlanCheck
	for _, admission := range admissions {
		if !admission.guards(request.Plan, request.Starting) {
			continue
		}
		if admission.Point == AdmitAttempt {
			if request.DryRun {
				rows = append(rows, PlanCheck{ID: admission.ID, Status: CheckDeferred, Summary: admission.Deferred})
			}
			continue
		}
		checks, err := admission.Check.Admit(ctx, request)
		rows = append(rows, checks...)
		if err == nil {
			err = refusingRow(checks)
		}
		if err != nil {
			return rows, err
		}
	}
	return rows, nil
}

func (s Service) attemptAdmissions(ctx context.Context, plan reconciliation.Plan, block reconciliation.Block) error {
	for _, admission := range s.options.Admissions {
		if admission.Point != AdmitAttempt || admission.Guard != nil && !admission.Guard(plan, block) {
			continue
		}
		checks, err := admission.Check.Admit(ctx, AdmissionRequest{Plan: plan, Block: block})
		if err == nil {
			err = refusingRow(checks)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s Service) admitsInvocations() bool {
	for _, admission := range s.options.Admissions {
		if admission.Point == AdmitInvocation {
			return true
		}
	}
	return false
}

func refusingRow(rows []PlanCheck) error {
	for _, status := range []string{CheckFailed, CheckUnknown} {
		for index := range rows {
			if err := rows[index].refusal(status); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c PlanCheck) refusal(status string) error {
	switch {
	case c.Status != status:
		return nil
	case status == CheckFailed:
		return engineAdmissionFailed.Fail(c.ID+": "+c.Summary, c.Remedy)
	default:
		return engineAdmissionUnknown.Fail(c.ID+": "+c.Summary, c.Remedy)
	}
}
