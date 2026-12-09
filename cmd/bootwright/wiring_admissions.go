package main

import (
	"context"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/containercluster/vipprobe"
	"github.com/crmarques/bootwright/internal/controller/firewall"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	environmentpreflight "github.com/crmarques/bootwright/internal/environment/preflight"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/preflightlocal"
	"github.com/crmarques/bootwright/internal/substrate/capacity"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

const (
	fipsAdmissionID          = "controller-fips"
	listenerAdmissionID      = "listener-firewall"
	capacityAdmissionID      = "capacity"
	blockFirewallAdmissionID = "block-firewall"
)

func lifecycleAdmissions(controller controllerDependencies, checker capacity.CapacityChecker, preview environmentpreflight.ControllerChecker, probe vipprobe.Probe) []lifecycle.Admission {
	return append([]lifecycle.Admission{
		{ID: fipsAdmissionID, Point: lifecycle.AdmitInvocation, Check: fipsAdmission{host: controller.Host}},
		{ID: listenerAdmissionID, Point: lifecycle.AdmitInvocation, Check: listenerAdmission{inspector: controller.Firewall}},
		{ID: hostPortCheck, Point: lifecycle.AdmitInvocation, Check: hostPortRow{requirements: hostPortRequirements}},
		{ID: publicOriginCheck, Point: lifecycle.AdmitInvocation, Check: publicOriginRow{}},
		{ID: capacityAdmissionID, Point: lifecycle.AdmitInvocation, Guard: startsLibvirtMachine, Check: capacityAdmission{checker: checker}},
		{ID: blockFirewallAdmissionID, Point: lifecycle.AdmitAttempt, Guard: publishesHostFirewallSockets, Check: blockFirewallAdmission{inspector: controller.Firewall},
			Deferred: "The listener sockets a managed host firewall admits are proved open just before each step that needs them"},
		{ID: vipprobe.CheckID, Point: lifecycle.AdmitInvocation, Guard: startsInstaller, Check: vipFreeAdmission{probe: probe}},
	}, previewAdmissions(preview)...)
}

type fipsAdmission struct{ host prerequisites.HostInspector }

func (a fipsAdmission) Admit(ctx context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	inspector, _ := a.host.(prerequisites.FIPSInspector)
	return nil, prerequisites.CheckClusterFIPS(ctx, inspector, request.Catalog)
}

type listenerAdmission struct{ inspector firewall.Inspector }

func (a listenerAdmission) Admit(ctx context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	sockets, required, err := plannedControllerSockets(request.Catalog, request.ContextName, request.Plan, request.Starting)
	if err != nil {
		return nil, err
	}
	checks, err := firewall.CheckSockets(ctx, a.inspector, sockets)
	if err != nil {
		return nil, err
	}
	rows := make([]lifecycle.PlanCheck, 0, len(checks))
	for _, check := range checks {
		remedy := ""
		if check.Observation.Status != "open" {
			remedy = listenerFirewallRemedy(request.Catalog, request.ContextName, check.Socket)
		}
		rows = append(rows, lifecycle.PlanCheck{ID: listenerAdmissionID, Status: check.Observation.Status, Summary: check.Summary(), Remedy: remedy})
	}
	return rows, firewall.AdmitRequired(checks, required)
}

type hostPortRow struct {
	requirements hostfirewall.HostPortRequirements
}

func (a hostPortRow) Admit(_ context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	return hostPortChecks(request.Catalog, a.requirements)
}

func startsLibvirtMachine(plan reconciliation.Plan, block reconciliation.Block) bool {
	return block.Kind == libvirt.MachineKind && slices.ContainsFunc(plan.Blocks, func(planned reconciliation.Block) bool {
		return planned.Implementation == libvirt.MachineImplementation && planned.Object == block.Object
	})
}

type capacityAdmission struct {
	checker capacity.CapacityChecker
	project capacity.Projector
}

func (a capacityAdmission) Admit(ctx context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	if err := requireCapacityLogin(request.ContextName, request.Catalog, request.Starting); err != nil {
		return nil, err
	}
	if request.DryRun {
		hosts, err := a.remoteHosts(request.Catalog, request.ContextName)
		if err != nil {
			return nil, err
		}
		if len(hosts) != 0 {
			return []lifecycle.PlanCheck{{ID: capacityAdmissionID, Status: lifecycle.CheckDeferred,
				Summary: "Machine/" + hosts[0] + " capacity is read under its managed login when apply starts; a dry run binds no credential"}}, nil
		}
	}
	checker := a.checker
	if checker == nil {
		checker = capacity.Budget{Observer: preflightlocal.Observer{}}
	}
	writes := installation.CapacityWrites(installation.FrozenSizes(request.Starting))
	var deferred string
	if request.DryRun {
		project := writes
		writes = func(ctx context.Context, catalog api.Catalog, name string, allocations []capacity.Allocation, pending capacity.Unfinished) ([]capacity.Write, error) {
			projected, err := project(ctx, catalog, name, allocations, pending)
			return slices.DeleteFunc(projected, func(write capacity.Write) bool {
				if !write.Local && deferred == "" {
					deferred = write.Host
				}
				return !write.Local
			}), err
		}
	}
	if err := libvirt.AdmitCapacity(ctx, request.ContextName, request.Catalog, request.Owned, request.Starting, checker, writes); err != nil {
		return nil, err
	}
	if deferred != "" {
		return []lifecycle.PlanCheck{{ID: capacityAdmissionID, Status: lifecycle.CheckDeferred,
			Summary: "Machine/" + deferred + " publication filesystem capacity is read under its managed login when apply starts; a dry run binds no credential"}}, nil
	}
	return []lifecycle.PlanCheck{{ID: capacityAdmissionID, Status: lifecycle.CheckPassed, Summary: "The libvirt provider hosts hold the capacity of the Machines this apply may start"}}, nil
}

func (a capacityAdmission) remoteHosts(catalog api.Catalog, contextName string) ([]string, error) {
	project := a.project
	if project == nil {
		project = libvirt.CapacityAllocations
	}
	allocations, err := project(catalog, contextName)
	if err != nil {
		return nil, err
	}
	var hosts []string
	for _, allocation := range allocations {
		if !allocation.Local && !slices.Contains(hosts, allocation.Host) {
			hosts = append(hosts, allocation.Host)
		}
	}
	return hosts, nil
}

func publishesHostFirewallSockets(plan reconciliation.Plan, block reconciliation.Block) bool {
	sockets, _ := blockSockets(plan, block)
	return len(sockets) != 0
}

type blockFirewallAdmission struct{ inspector firewall.Inspector }

func (a blockFirewallAdmission) Admit(ctx context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	sockets, required := blockSockets(request.Plan, request.Block)
	checks, err := firewall.CheckSockets(ctx, a.inspector, sockets)
	if err != nil {
		return nil, err
	}
	return nil, firewall.AdmitRequired(checks, required)
}
