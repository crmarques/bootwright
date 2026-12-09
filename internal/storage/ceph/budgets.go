package ceph

import (
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type Budgets struct {
	BootstrapCallSeconds   int `json:"bootstrapCallSeconds"`
	DashboardLoginSeconds  int `json:"dashboardLoginSeconds"`
	GrafanaLoginSeconds    int `json:"grafanaLoginSeconds"`
	GuestBootSeconds       int `json:"guestBootSeconds"`
	HostPackagesSeconds    int `json:"hostPackagesSeconds"`
	HostPhaseSeconds       int `json:"hostPhaseSeconds"`
	HostRoleStepSeconds    int `json:"hostRoleStepSeconds"`
	MarginSeconds          int `json:"marginSeconds"`
	MonitoringLoginSeconds int `json:"monitoringLoginSeconds"`
	NativeCallSeconds      int `json:"nativeCallSeconds"`
	ReadinessWaitSeconds   int `json:"readinessWaitSeconds"`
}

type CallBudgets struct {
	BootstrapCallSeconds int `json:"bootstrapCallSeconds"`
	MarginSeconds        int `json:"marginSeconds"`
	NativeCallSeconds    int `json:"nativeCallSeconds"`
	ReadinessWaitSeconds int `json:"readinessWaitSeconds"`
}

type ConsumerBudgets struct {
	ApplySeconds int `json:"applySeconds"`
	RunSeconds   int `json:"runSeconds"`
}

type ImageBudgets struct {
	RunSeconds int `json:"runSeconds"`
}

var (
	coreBudgets = Budgets{BootstrapCallSeconds: 1860, DashboardLoginSeconds: 180, GrafanaLoginSeconds: 300, GuestBootSeconds: 125, HostPackagesSeconds: 1980,
		HostPhaseSeconds: 120, HostRoleStepSeconds: 10, MarginSeconds: 60, MonitoringLoginSeconds: 360, NativeCallSeconds: 660, ReadinessWaitSeconds: 900}
	consumerBudgets = ConsumerBudgets{ApplySeconds: 1200, RunSeconds: 600}
	imageBudgets    = ImageBudgets{RunSeconds: 240}
)

const nativeCallUnit = "native calls"

func seconds(n int) time.Duration { return time.Duration(n) * time.Second }

func (b Budgets) valid() bool {
	return b.calls().valid() && b.DashboardLoginSeconds > 0 && b.GrafanaLoginSeconds > 0 && b.GuestBootSeconds > 0 && b.HostPackagesSeconds > 0 &&
		b.HostPhaseSeconds > 0 && b.HostRoleStepSeconds > 0 && b.MonitoringLoginSeconds > 0
}

func (b Budgets) calls() CallBudgets {
	return CallBudgets{BootstrapCallSeconds: b.BootstrapCallSeconds, MarginSeconds: b.MarginSeconds, NativeCallSeconds: b.NativeCallSeconds, ReadinessWaitSeconds: b.ReadinessWaitSeconds}
}

func (b CallBudgets) valid() bool {
	return b.BootstrapCallSeconds > 0 && b.MarginSeconds > 0 && b.NativeCallSeconds > 0 && b.ReadinessWaitSeconds > 0
}

func (b CallBudgets) bound(calls, waits int) lifecycle.Bound {
	return b.boundWith(calls, waits, 0)
}

func (b CallBudgets) boundWith(calls, waits, extra int) lifecycle.Bound {
	return lifecycle.Bound{Work: seconds(calls*b.NativeCallSeconds + waits*b.ReadinessWaitSeconds + extra + b.MarginSeconds), Ceiling: lifecycle.MaxDeadline,
		Count: calls, Unit: nativeCallUnit, Each: seconds(b.NativeCallSeconds)}
}

func (b CallBudgets) units(budget unitBudget) lifecycle.Bound {
	return b.bound(budget.calls, budget.waits)
}

func budgetsInvalid(subject string) error {
	return cephRequestInvalid.Fail(subject+" froze no positive run budgets", "")
}

func largestBound(of func(string) (lifecycle.Bound, error), operations ...string) (lifecycle.Bound, error) {
	var largest lifecycle.Bound
	for _, operation := range operations {
		bound, err := of(operation)
		if err != nil {
			return lifecycle.Bound{}, err
		}
		if bound.Deadline() > largest.Deadline() {
			largest = bound
		}
	}
	return largest, nil
}

func (Capability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	r, err := DecodeRequest(definition.Request)
	if err != nil {
		return lifecycle.Bound{}, err
	}
	operations := []string{"apply", "observe", "destroy"}
	if len(updatedLeaves(r)) != 0 {
		operations = append(operations, updateOperation, observeUpdateOperation)
	}
	return largestBound(func(operation string) (lifecycle.Bound, error) { return coreBound(r, operation) }, operations...)
}
