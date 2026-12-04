package lifecycle

import "context"

type admissionFunc func(context.Context, AdmissionRequest) ([]PlanCheck, error)

func (f admissionFunc) Admit(ctx context.Context, request AdmissionRequest) ([]PlanCheck, error) {
	return f(ctx, request)
}

func plantedRow(check func(context.Context, AdmissionRequest) error) []Admission {
	return []Admission{{ID: "planted", Point: AdmitInvocation, Check: admissionFunc(func(ctx context.Context, request AdmissionRequest) ([]PlanCheck, error) {
		return nil, check(ctx, request)
	})}}
}
