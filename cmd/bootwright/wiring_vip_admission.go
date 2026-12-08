package main

import (
	"context"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/containercluster/openshift"
	"github.com/crmarques/bootwright/internal/containercluster/vipprobe"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

type vipFreeAdmission struct{ probe vipprobe.Probe }

func startsInstaller(plan reconciliation.Plan, block reconciliation.Block) bool {
	return plan.Verb == reconciliation.Apply && block.Implementation == agentinstall.InstallImplementation
}

func (a vipFreeAdmission) Admit(ctx context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	var checks []lifecycle.PlanCheck
	var refusal error
	for _, block := range request.Starting {
		if !startsInstaller(request.Plan, block) || request.States.Of(block.ID) == reconciliation.BlockDone {
			continue
		}
		cluster, found := request.Catalog.Find(api.OpenShiftCluster, block.Object)
		if !found {
			continue
		}
		vips := openshift.InstallerVIPs(cluster)
		if len(vips) == 0 {
			continue
		}
		identity := substrate.LibvirtIdentity{Context: request.ContextName, OwnershipID: request.ContextOwnershipID}
		nodes := vipprobe.DeclaredNodeMACsForContext(request.Catalog, identity, cluster)
		for _, row := range vipprobe.Rows(ctx, a.probe, cluster.Name(), vips, nodes) {
			checks = append(checks, lifecycle.PlanCheck{ID: vipprobe.CheckID, Status: row.Status, Summary: row.Summary, Remedy: row.Remedy})
			if refusal == nil && row.Status == lifecycle.CheckFailed {
				refusal = agentinstall.RefuseAnsweredVIP(row.Summary, row.Remedy)
			}
		}
		if err := ctx.Err(); err != nil {
			return checks, err
		}
	}
	return checks, refusal
}
