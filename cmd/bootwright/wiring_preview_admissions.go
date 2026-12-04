package main

import (
	"context"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	containerpreflight "github.com/crmarques/bootwright/internal/containercluster/preflight"
	containerpreflightlocal "github.com/crmarques/bootwright/internal/containercluster/preflightlocal"
	"github.com/crmarques/bootwright/internal/controller/tooltable"
	environmentpreflight "github.com/crmarques/bootwright/internal/environment/preflight"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate/capacity"
)

const (
	controllerPreviewID = "controller-prerequisites"
	mirrorPreviewID     = "artifact-mirror"
	clusterPreviewID    = "cluster-readiness"
	mirrorCheckID       = "controller.artifact-mirror"
)

func previewAdmissions(checker environmentpreflight.ControllerChecker) []lifecycle.Admission {
	controller := environmentpreflight.Service{Controller: checker, Mirror: mirrorProbe{read: readMirror}}
	return []lifecycle.Admission{
		lifecycle.DeferredStages(),
		{ID: controllerPreviewID, Point: lifecycle.AdmitInvocation, Guard: startsController, Check: controllerPreview{service: controller}},
		{ID: mirrorPreviewID, Point: lifecycle.AdmitInvocation, Guard: startsController, Check: mirrorPreview{service: controller}},
		{ID: clusterPreviewID, Point: lifecycle.AdmitInvocation, Guard: startsCluster, Check: clusterPreview{resolver: containerpreflightlocal.Resolver{}}},
	}
}

func startsController(_ reconciliation.Plan, block reconciliation.Block) bool {
	return block.Stage == reconciliation.StageController
}

func startsCluster(_ reconciliation.Plan, block reconciliation.Block) bool {
	return block.Stage == reconciliation.StageClusters && api.IsClusterKind(api.Kind(block.Kind))
}

type controllerPreview struct{ service environmentpreflight.Service }

func (a controllerPreview) Admit(ctx context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	if !request.DryRun || a.service.Controller == nil {
		return nil, nil
	}
	report, err := a.service.ControllerRows(ctx, request.ContextName)
	return previewRows(request.ContextName, report, err)
}

type mirrorPreview struct{ service environmentpreflight.Service }

func (a mirrorPreview) Admit(ctx context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	location, trust := tooltable.ArtifactMirror(request.Catalog)
	if !request.DryRun || location == "" {
		return nil, nil
	}
	if trust != "" {
		return []lifecycle.PlanCheck{{ID: mirrorCheckID, Status: lifecycle.CheckDeferred,
			Summary: "controller: the artifact mirror is read under its trust bundle Secret when apply's controller steps run; a dry run binds no credential"}}, nil
	}
	report, err := a.service.MirrorRows(ctx, request.Catalog, request.ContextName)
	return previewRows(request.ContextName, report, err)
}

type clusterPreview struct{ resolver containerpreflight.Resolver }

func (a clusterPreview) Admit(ctx context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	if !request.DryRun {
		return nil, nil
	}
	ready, _ := lifecycle.StartingClusters(request)
	var container []string
	var rows []lifecycle.PlanCheck
	for _, name := range ready {
		switch {
		case slices.ContainsFunc(request.Catalog.OfKind(api.OpenShiftCluster), named(name)):
			container = append(container, name)
		case slices.ContainsFunc(request.Catalog.OfCategory(api.StorageClusterCategory), named(name)):
			rows = append(rows, lifecycle.PlanCheck{ID: "storage.guests", Status: lifecycle.CheckDeferred,
				Summary: name + ": the storage cluster's host checks read each host over SSH under its managed login when its steps run; a dry run binds no credential"})
		}
	}
	if len(container) == 0 {
		return rows, nil
	}
	service := containerpreflight.Service{Graph: previewCatalog{catalog: request.Catalog}, Project: noCapacityAllocations, Capacity: capacity.Budget{},
		Blocks: recordedBlocks(request.States).read, DNSBlock: dnsServerDefinition().BlockID, Resolver: a.resolver}
	report, err := service.Check(ctx, containerpreflight.PreflightRequest{ContextName: request.ContextName, Clusters: container})
	if report != nil {
		err = nil
	}
	checks, err := previewRows(request.ContextName, report, err)
	return append(checks, rows...), err
}

func named(name string) func(api.Object) bool {
	return func(object api.Object) bool { return object.Name() == name }
}

type previewCatalog struct{ catalog api.Catalog }

func (c previewCatalog) Effective(context.Context, string) (api.Catalog, error) {
	return c.catalog, nil
}

func noCapacityAllocations(api.Catalog, string) ([]capacity.Allocation, error) { return nil, nil }

type recordedBlocks map[string]reconciliation.BlockState

func (r recordedBlocks) read(context.Context, string) (map[string]string, error) {
	states := make(map[string]string, len(r))
	for id, state := range r {
		states[id] = string(state)
	}
	return states, nil
}

func previewRows(contextName string, report *environmentpreflight.Report, err error) ([]lifecycle.PlanCheck, error) {
	if report == nil {
		return nil, err
	}
	rows := make([]lifecycle.PlanCheck, 0, len(report.Checks))
	for _, check := range report.Checks {
		rows = append(rows, lifecycle.PlanCheck{ID: check.ID, Status: check.Status, Summary: check.Target + ": " + check.Reason, Remedy: check.Next})
	}
	return rows, environmentpreflight.PreviewRefusal(contextName, report.Checks)
}
