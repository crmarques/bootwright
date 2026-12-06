package power

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle/lifecycletest"
	"github.com/crmarques/bootwright/internal/substrate"
)

type standingProbe struct {
	held  machine.Standing
	reads int
}

var appliedStanding = machine.Standing{Held: true, Verb: machine.VerbApply, State: machine.BlockDone}

func (p *standingProbe) Standing(context.Context, string) (machine.Standing, error) {
	p.reads++
	return p.held, nil
}

func TestPowerRemediesFollowTheHeldOperation(t *testing.T) {
	for _, test := range []struct {
		name, verb, allows string
		standing           machine.Standing
		kind               diagnostics.ExitKind
	}{
		{name: "failed apply", standing: machine.Standing{Held: true, Verb: machine.VerbApply, State: machine.BlockFailed},
			kind: diagnostics.ExitRun, verb: machine.VerbApply, allows: "continues the apply"},
		{name: "staged destroy left Machine outside the scope", standing: machine.Standing{Held: true, Verb: machine.VerbDestroy, State: machine.BlockFailed, Staged: true},
			kind: diagnostics.ExitDestroy, verb: machine.VerbDestroy, allows: "finishes the staged removal first"},
	} {
		t.Run(test.name, func(t *testing.T) {
			proof := &standingProbe{held: test.standing}
			runtime := &boundary{}
			_, err := New(stateSource{}, evidenceSource{states: map[string]machine.OwnershipState{}}, &pins{}, runtime, &adapter{},
				nil, nil, nil, nil).WithStandings(proof).Start(t.Context(), PowerRequest{ContextName: "lab", Names: []string{"guest", "metal"}})
			got := diagnostics.Of(err)
			if len(got) != 1 || got[0].Code != "access.unavailable" || !strings.Contains(got[0].Remediation, test.allows) ||
				len(got[0].Exits) != 1 || got[0].Exits[0].Kind != test.kind || got[0].Exits[0].Verb != test.verb || proof.reads != 1 || runtime.entered != 0 {
				t.Fatalf("response = %+v, read standing %d times and entered %d runtimes", got, proof.reads, runtime.entered)
			}
		})
	}
}

func TestPowerIdentityRefusalAfterACompletedDestroyOnlyNamesApply(t *testing.T) {
	proof := &standingProbe{held: machine.Standing{Held: true, Verb: machine.VerbDestroy, State: machine.BlockDone}}
	pin := &pins{identity: machine.HardwareIdentity{UUID: "4C4C4544-0042-3510-8052-B4C04F4D4E31"}, found: true}
	runner := &adapter{machine: "metal", power: "off"}
	_, err := New(stateSource{}, evidenceSource{}, pin, &boundary{}, runner, nil, nil, nil, nil).
		WithStandings(proof).Stop(t.Context(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true})
	if err != nil {
		t.Fatalf("synthetic power: %+v", diagnostics.Of(err))
	}
	got := diagnostics.Of(runner.seen.Refusals[identityMismatch])
	if len(got) != 1 || len(got[0].Exits) != 1 || got[0].Exits[0].Kind != diagnostics.ExitRun ||
		!strings.Contains(got[0].Remediation, "bootwright apply --context lab") ||
		strings.Contains(got[0].Remediation, "bootwright destroy") || proof.reads != 1 {
		t.Fatalf("identity refusal = %+v, read standing %d times", got, proof.reads)
	}
}

func TestVSphereIdentityRefusalNamesTheVCenterSelection(t *testing.T) {
	request := Request{Arm: substrate.ArmVSphere, Identity: Identity{Context: "lab", Object: "node"}}
	reported := diagnostics.Of(identityRefusal(request, "", appliedStanding, ""))
	if len(reported) != 1 || !strings.Contains(reported[0].Remediation, "spec.vsphere.vcenters") ||
		strings.Contains(reported[0].Remediation, "hostClusterRef") {
		t.Fatalf("vSphere identity refusal = %+v", reported)
	}
}

func TestMachineStopIsAdmittedAfterARefusedHostBlockOfAReApply(t *testing.T) {
	guest := lifecycletest.Block("guest", "realize the virtual Machine", "Machine", reconciliation.StageMachines)
	host := lifecycletest.Block("host-refresh", "reconcile provider networking", "InfraProvider", reconciliation.StageClusters, guest.ID)
	fixture := lifecycletest.New([]reconciliation.BlockDefinition{guest, host},
		lifecycletest.Linking(guest.ID, lifecycle.HostLink{Machine: guest.Object, Relation: lifecycle.Realizes}))
	request := lifecycle.ApplyRequest{ContextName: lifecycletest.ContextName, SkipConfirmation: true, Stages: []string{"machines"}}
	ctx := t.Context()
	if _, err := fixture.Service.Apply(ctx, request); err != nil {
		t.Fatalf("initial realization: %+v", diagnostics.Of(err))
	}
	request.Stages = nil
	fixture.Fail(host.ID, errors.New("a still-running domain prevents reconfiguring the network"))
	if _, err := fixture.Service.Apply(ctx, request); err == nil {
		t.Fatal("provider networking completed while the synthetic guest was still attached")
	}
	reader := NewEvidenceRealization(fixture.Service, func(implementation string) bool { return implementation == guest.Implementation })
	runner := &adapter{machine: guest.Object, power: "off"}
	result, err := New(stateSource{}, reader, &pins{}, &boundary{}, runner, nil, nil, nil, nil).
		Stop(ctx, PowerRequest{ContextName: request.ContextName, Names: []string{guest.Object}, SkipConfirmation: true})
	if err != nil || result == nil || len(result.Machines) != 1 || result.Machines[0].Power != machine.PowerOff || runner.seen.Operation != Operation {
		t.Fatalf("stop = %+v, %+v", result, diagnostics.Of(err))
	}
}
