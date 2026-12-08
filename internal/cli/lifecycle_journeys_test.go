package cli

import (
	"context"
	"errors"
	"fmt"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle/lifecycletest"
)

const (
	journeyArtifact = "artifact-server-lab-artifacts"
	journeyHost     = "substrate-host-lab-libvirt"
	journeyMachine  = "machine-rhel-01"
	journeyCluster  = "cluster-install-ocp-01"
	journeyGitops   = "addon-gitops-ocp-01"
	journeyLogging  = "addon-logging-ocp-01"
)

func journeyBlocks() []reconciliation.BlockDefinition {
	gitops := lifecycletest.Block(journeyGitops, "install the add-on gitops on ocp-01", "ClusterAddonBinding", reconciliation.StageAddOns, journeyCluster)
	gitops.Object = "lab.gitops"
	logging := lifecycletest.Block(journeyLogging, "install the add-on logging on ocp-01", "ClusterAddonBinding", reconciliation.StageAddOns, journeyGitops)
	logging.Object = "lab.logging"
	artifact := lifecycletest.Block(journeyArtifact, "serve artifacts for lab-artifacts on controller", "ArtifactServer", reconciliation.StageInfrastructureServices)
	host := lifecycletest.Block(journeyHost, "realize the libvirt host of lab-libvirt on controller", "InfraProvider", reconciliation.StageSubstrates, journeyArtifact)
	machine := lifecycletest.Block(journeyMachine, "realize the virtual machine rhel-01 and its emulated BMC", "Machine", reconciliation.StageMachines, journeyHost)
	cluster := lifecycletest.Block(journeyCluster, "install the cluster ocp-01", "OpenShiftCluster", reconciliation.StageClusters, journeyMachine)
	artifact.Object, host.Object, machine.Object, cluster.Object = "lab-artifacts", "lab-libvirt", "rhel-01", "ocp-01"
	return []reconciliation.BlockDefinition{artifact, host, machine, cluster, gitops, logging}
}

func journeyFixture(options ...lifecycletest.Option) *lifecycletest.Fixture {
	return lifecycletest.New(journeyBlocks(), options...)
}

func journeyContext() lifecycle.ApplyRequest {
	return lifecycle.ApplyRequest{ContextName: lifecycletest.ContextName, SkipConfirmation: true}
}

func journeyApply(f *lifecycletest.Fixture, request lifecycle.ApplyRequest) *lifecycle.OperationResult {
	result, err := f.Service.Apply(context.Background(), request)
	if result == nil {
		panic(fmt.Sprintf("the apply returned no result: %+v", diagnostics.Of(err)))
	}
	return result
}

func journeyAuthorized(f *lifecycletest.Fixture, request lifecycle.DestroyRequest) lifecycle.DestroyRequest {
	request.ContextName = lifecycletest.ContextName
	preview := lifecycle.PlanRequest{ContextName: request.ContextName, Verb: reconciliation.Destroy, Command: request.Command}
	if planned, err := f.Service.Plan(context.Background(), preview); err == nil {
		request.Authorizations = planned.Authorizations
	}
	return request
}

func journeyDestroy(f *lifecycletest.Fixture, request lifecycle.DestroyRequest) *lifecycle.OperationResult {
	request = journeyAuthorized(f, request)
	request.SkipConfirmation = true
	result, err := f.Service.Destroy(context.Background(), request)
	if result == nil {
		panic(fmt.Sprintf("the destroy returned no result: %+v", diagnostics.Of(err)))
	}
	return result
}

func journeyAsked(f *lifecycletest.Fixture, request lifecycle.DestroyRequest) confirm.Question {
	if _, err := f.Service.Destroy(context.Background(), journeyAuthorized(f, request)); err != nil {
		panic(fmt.Sprintf("the confirmed destroy failed: %+v", diagnostics.Of(err)))
	}
	asked := f.Confirmer.Questions()
	if len(asked) == 0 {
		panic("the destroy asked no question")
	}
	return asked[len(asked)-1]
}

func journeyPlan(f *lifecycletest.Fixture, request lifecycle.PlanRequest) *lifecycle.PlanResult {
	request.ContextName = lifecycletest.ContextName
	result, err := f.Service.Plan(context.Background(), request)
	if result == nil {
		panic(fmt.Sprintf("the plan returned no result: %+v", diagnostics.Of(err)))
	}
	return result
}

func journeyStatus(f *lifecycletest.Fixture) *lifecycle.StatusResult {
	result, err := f.Service.Status(context.Background(), lifecycle.StatusRequest{ContextName: lifecycletest.ContextName})
	if err != nil {
		panic(fmt.Sprintf("the status failed: %v", err))
	}
	return result
}

func journeyApplied() *lifecycletest.Fixture {
	f := journeyFixture(lifecycletest.Deleting(journeyMachine), lifecycletest.Consuming(reconciliation.AuthorizationDataLoss, journeyMachine),
		lifecycletest.Retaining(journeyMachine, "the installed system of rhel-01"))
	journeyApply(f, journeyContext())
	return f
}

func journeyRemaining() *lifecycletest.Fixture {
	blocks := journeyBlocks()
	for index := range blocks {
		if blocks[index].ID == journeyMachine {
			blocks[index].ClusterOwners = []string{"ocp-01"}
		}
	}
	f := lifecycletest.New(blocks,
		lifecycletest.Declaring(journeyMachine, reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.RootOf("rhel-01"), "the server and everything installed on it", reconciliation.RetainedReleasedMachine)),
		lifecycletest.Impacting(journeyMachine, "metadata-clear serial:LAB-RHEL-01-D01"),
		lifecycletest.Declaring(journeyCluster,
			reconciliation.RetainedEffect(reconciliation.EffectData, "cluster/ocp-01", "the installed cluster ocp-01 on its nodes' disks", reconciliation.RetainedReleasedMachine),
			reconciliation.RetainedEffect(reconciliation.EffectHostSetting, reconciliation.RootOf("arbiter-01"), "the chrony package and /etc/chrony.conf", reconciliation.RetainedOperatorHost)))
	journeyApply(f, journeyContext())
	return f
}

func journeyStaged() *lifecycletest.Fixture {
	f := journeyApplied()
	journeyDestroy(f, lifecycle.DestroyRequest{Command: lifecycle.Command{Floor: string(reconciliation.StageMachines)}})
	return f
}

func journeySettling() *lifecycletest.Fixture {
	f := journeyStaged()
	f.Drop(journeyMachine, journeyCluster, journeyGitops, journeyLogging)
	return f
}

func journeyUnfinishedStaged() *lifecycletest.Fixture {
	f := journeyApplied()
	f.Fail(journeyMachine, errors.New("the libvirt domain could not be removed"))
	journeyDestroy(f, lifecycle.DestroyRequest{Command: lifecycle.Command{Floor: string(reconciliation.StageMachines)}})
	f.Reset()
	return f
}

func journeyFailed() *lifecycletest.Fixture {
	f := journeyFixture()
	f.Fail(journeyMachine, &diagnostics.Failure{Diagnostics: []diagnostics.Diagnostic{{
		Severity: "error", Code: "libvirt.request-invalid",
		Message: "the libvirt domain could not be defined", Remediation: "review the Machine declaration",
	}}})
	journeyApply(f, journeyContext())
	return f
}

func journeyUnknown() *lifecycletest.Fixture {
	f := journeyFixture()
	f.Script(journeyMachine, lifecycle.Result{Outcome: reconciliation.OutcomeUnknown})
	journeyApply(f, journeyContext())
	return f
}

func journeyInterrupted() *lifecycle.OperationResult {
	f := journeyFixture()
	ctx, cancel := context.WithCancel(context.Background())
	f.OnApply(func(block string) {
		if block == journeyMachine {
			cancel()
		}
	})
	f.Fail(journeyMachine, context.Canceled)
	result, _ := f.Service.Apply(ctx, journeyContext())
	if result == nil {
		panic("the interrupted apply returned no result")
	}
	return result
}

func journeyKeptRunning() *lifecycletest.Fixture {
	f := journeyFixture(lifecycletest.Online("rhel-01", journeyGitops))
	journeyApply(f, journeyContext())
	f.Quiesce(journeyMachine, lifecycle.Quiescence{State: lifecycle.Live, Reason: "its domain is running", Stop: "bootwright machine stop --context lab --name machine-rhel-01"})
	return f
}

func journeyPartialCleanup() *lifecycle.OperationResult {
	f := journeyFixture()
	journeyApply(f, journeyContext())
	f.Fail(journeyCluster, errors.New("the cluster removal was refused"))
	return journeyDestroy(f, lifecycle.DestroyRequest{Command: lifecycle.Command{KeepGoing: true}})
}

type journey func() any

func lifecycleJourneys() map[string]journey {
	return map[string]journey{
		"cli-apply-done-journey":   func() any { return journeyApply(journeyFixture(), journeyContext()) },
		"cli-apply-failed-journey": func() any { return journeyApply(journeyFailed(), journeyContext()) },
		"cli-apply-failed-retry-journey": func() any {
			f := journeyFailed()
			f.Reset()
			return journeyApply(f, journeyContext())
		},
		"cli-apply-unknown-journey":     func() any { return journeyApply(journeyUnknown(), journeyContext()) },
		"cli-apply-interrupted-journey": func() any { return journeyInterrupted() },
		"cli-apply-paused-stage-journey": func() any {
			request := journeyContext()
			request.Stages = []string{string(reconciliation.StageInfrastructureServices), string(reconciliation.StageSubstrates)}
			return journeyApply(journeyFixture(), request)
		},
		"cli-apply-paused-until-journey": func() any {
			request := journeyContext()
			request.Until = "lab.gitops"
			return journeyApply(journeyFixture(), request)
		},
		"cli-destroy-done-journey":       func() any { return journeyDestroy(journeyApplied(), lifecycle.DestroyRequest{}) },
		"cli-destroy-keep-going-journey": func() any { return journeyPartialCleanup() },
		"cli-destroy-remains-plan": func() any {
			return journeyPlan(journeyRemaining(), lifecycle.PlanRequest{Verb: reconciliation.Destroy})
		},
		"cli-destroy-paused-for-stop-journey": func() any {
			return journeyDestroy(journeyKeptRunning(), lifecycle.DestroyRequest{})
		},
		"cli-destroy-staged-plan-journey": func() any {
			return journeyPlan(journeyApplied(), lifecycle.PlanRequest{Verb: reconciliation.Destroy, Command: lifecycle.Command{Floor: string(reconciliation.StageMachines)}})
		},
		"cli-destroy-staged-journey": func() any {
			return journeyDestroy(journeyApplied(), lifecycle.DestroyRequest{Command: lifecycle.Command{Floor: string(reconciliation.StageMachines)}})
		},
		"cli-destroy-widened-plan-journey": func() any {
			return journeyPlan(journeyUnfinishedStaged(), lifecycle.PlanRequest{Verb: reconciliation.Destroy, Command: lifecycle.Command{Floor: string(reconciliation.StageSubstrates)}})
		},
		"cli-destroy-widened-journey": func() any {
			return journeyDestroy(journeyUnfinishedStaged(), lifecycle.DestroyRequest{Command: lifecycle.Command{Floor: string(reconciliation.StageSubstrates)}})
		},
		"cli-status-trimmed-journey": func() any { return journeyStatus(journeyDeclaredInventory(journeyStaged())) },
		"cli-apply-restoring-plan-journey": func() any {
			return journeyPlan(journeyStaged(), lifecycle.PlanRequest{Verb: reconciliation.Apply})
		},
		"cli-apply-restoring-journey": func() any { return journeyApply(journeyStaged(), journeyContext()) },
		"cli-apply-settle-plan-journey": func() any {
			return journeyPlan(journeySettling(), lifecycle.PlanRequest{Verb: reconciliation.Apply})
		},
	}
}

func journeyDeclaredInventory(f *lifecycletest.Fixture) *lifecycletest.Fixture {
	f.Declare(
		api.NewObject(api.ArtifactServer, "lab-artifacts", api.Value{}, api.MapValue()),
		api.NewObject(api.InfraProvider, "lab-libvirt", api.Value{}, api.MapValue()),
		api.NewObject(api.Machine, "rhel-01", api.Value{}, api.MapValue()),
		api.NewObject(api.OpenShiftCluster, "ocp-01", api.Value{}, api.MapValue()),
	)
	return f
}

func journeyAbandoned() *lifecycletest.Fixture {
	f := journeyFixture(lifecycletest.Abandoning(journeyMachine))
	f.Script(journeyMachine, lifecycle.Result{Outcome: reconciliation.OutcomeUnknown})
	journeyApply(f, journeyContext())
	return f
}

func lifecycleQuestions() map[string]func() confirm.Question {
	return map[string]func() confirm.Question{
		"cli-confirm-destroy-whole": func() confirm.Question { return journeyAsked(journeyApplied(), lifecycle.DestroyRequest{}) },
		"cli-confirm-destroy-staged": func() confirm.Question {
			return journeyAsked(journeyApplied(), lifecycle.DestroyRequest{Command: lifecycle.Command{Floor: string(reconciliation.StageMachines)}})
		},
		"cli-confirm-destroy-widened": func() confirm.Question {
			return journeyAsked(journeyUnfinishedStaged(), lifecycle.DestroyRequest{Command: lifecycle.Command{Floor: string(reconciliation.StageSubstrates)}})
		},
		"cli-confirm-destroy-remains": func() confirm.Question { return journeyAsked(journeyRemaining(), lifecycle.DestroyRequest{}) },
		"cli-confirm-destroy-withdraws": func() confirm.Question {
			return confirm.Question{Kind: confirm.Destroy, Context: "lab", Plan: &confirm.PlanBinding{
				Digest: "e8a448ad1931e8a448ad1931e8a448ad1931e8a448ad1931e8a448ad1931e8a4", Steps: 4, Consuming: 1,
				Withdraws: []string{"cluster-install-bm/console-password", "cluster-install-bm/kubeconfig"},
				Exports:   []string{"bootwright cluster info --secrets --context lab --name bm", "bootwright cluster kubeconfig --context lab --name bm"},
			}}
		},
		"cli-confirm-context-delete-remains": func() confirm.Question {
			return confirm.Question{Kind: confirm.DeleteContext, Context: "lab", Detail: "delete, leaving on 2 Machines what its last destroy kept"}
		},
		"cli-confirm-apply-settle": func() confirm.Question {
			f := journeySettling()
			if _, err := f.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycletest.ContextName}); err != nil {
				panic(fmt.Sprintf("the confirmed settle failed: %+v", diagnostics.Of(err)))
			}
			asked := f.Confirmer.Questions()
			return asked[len(asked)-1]
		},
		"cli-confirm-destroy-abandon": func() confirm.Question {
			return journeyAsked(journeyAbandoned(), lifecycle.DestroyRequest{Command: lifecycle.Command{Relaxations: map[string]string{"rhel-01": lifecycle.Abandon}}})
		},
	}
}

func journeyOperation(name string) *lifecycle.OperationResult {
	return lifecycleJourneys()[name]().(*lifecycle.OperationResult)
}
