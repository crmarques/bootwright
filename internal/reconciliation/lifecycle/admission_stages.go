package lifecycle

import (
	"context"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const DeferredStagesAdmissionID = "deferred-stages"

func DeferredStages() Admission {
	return Admission{ID: DeferredStagesAdmissionID, Point: AdmitInvocation, Check: deferredStages{}}
}

type deferredStages struct{}

func (deferredStages) Admit(_ context.Context, request AdmissionRequest) ([]PlanCheck, error) {
	if !request.DryRun {
		return nil, nil
	}
	var rows []PlanCheck
	ready, waiting := StartingClusters(request)
	for _, name := range waiting {
		if !slices.Contains(ready, name) {
			rows = append(rows, PlanCheck{ID: "clusters", Status: CheckDeferred, Summary: "Cluster " + name + " waits for prerequisites in the plan"})
		}
	}
	for _, stage := range []reconciliation.Stage{reconciliation.StageMachines, reconciliation.StageAddOns} {
		if StartsStage(request, stage) {
			rows = append(rows, PlanCheck{ID: string(stage), Status: CheckDeferred, Summary: "Prerequisites are proved during " + string(stage) + " execution"})
		}
	}
	return rows, nil
}

func StartsStage(request AdmissionRequest, stage reconciliation.Stage) bool {
	return slices.ContainsFunc(request.Starting, func(block reconciliation.Block) bool { return block.Stage == stage })
}

func StartingClusters(request AdmissionRequest) ([]string, []string) {
	var ready, waiting []string
	for _, block := range request.Starting {
		if block.Stage != reconciliation.StageClusters || !api.IsClusterKind(api.Kind(block.Kind)) {
			continue
		}
		if slices.ContainsFunc(block.Dependencies, func(dependency string) bool { return request.States.Of(dependency) != reconciliation.BlockDone }) {
			waiting = append(waiting, block.Object)
		} else {
			ready = append(ready, block.Object)
		}
	}
	slices.Sort(ready)
	slices.Sort(waiting)
	return slices.Compact(ready), slices.Compact(waiting)
}
