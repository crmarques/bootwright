package power

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

func TestEveryCapabilityDeadlineCoversItsFrozenBudgets(t *testing.T) {
	e := lifecycle.Execution{Context: "lab", Operation: "destroy", Attempt: 1, Block: reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "install"}}}
	for _, arm := range substrate.Realized() {
		bounds, _ := substrate.MachineBoundsFor(arm)
		for _, verb := range []Verb{Start, Stop} {
			runner := &adapter{power: expected(verb)}
			r := Request{Arm: arm, Identity: Identity{Context: "lab", Object: "guest"}, Version: RequestVersion, Verb: verb}
			if err := DriveRegistered(context.Background(), runner, nil, e, r, machine.HardwareIdentity{UUID: "guest"}, HostIdentity{UUID: "controller"}); err != nil {
				t.Fatal(err)
			}
			if runner.seen.Deadline < bounds.StateRead*2+bounds.Power+bounds.PreBoot+runOverhead {
				t.Errorf("%s %s deadline %s omits media, identity, convergence or settlement", arm, verb, runner.seen.Deadline)
			}
		}
	}
}

func TestRegisteredPowerRefusesWithoutAnEffectfulAttemptAndOriginalTarget(t *testing.T) {
	e := lifecycle.Execution{Context: "lab", Operation: "destroy", Attempt: 1, Block: reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "install"}}}
	r := Request{Arm: substrate.ArmBaremetal, Identity: Identity{Context: "lab", Object: "guest"}, Version: RequestVersion, Verb: Start}
	for _, invalid := range []func(*lifecycle.Execution, *Request, *machine.HardwareIdentity, *HostIdentity){
		func(e *lifecycle.Execution, _ *Request, _ *machine.HardwareIdentity, _ *HostIdentity) { e.Attempt = 0 },
		func(e *lifecycle.Execution, _ *Request, _ *machine.HardwareIdentity, _ *HostIdentity) {
			e.Resolution = 1
		},
		func(_ *lifecycle.Execution, r *Request, _ *machine.HardwareIdentity, _ *HostIdentity) { r.Force = true },
		func(_ *lifecycle.Execution, _ *Request, p *machine.HardwareIdentity, _ *HostIdentity) { p.UUID = "" },
		func(_ *lifecycle.Execution, _ *Request, _ *machine.HardwareIdentity, h *HostIdentity) { h.UUID = "" },
	} {
		target, request, pin, host := e, r, machine.HardwareIdentity{UUID: "guest"}, HostIdentity{UUID: "controller"}
		invalid(&target, &request, &pin, &host)
		runner := &adapter{}
		if err := DriveRegistered(context.Background(), runner, nil, target, request, pin, host); err == nil || runner.seen.Operation != "" {
			t.Fatalf("unqualified request reached the adapter: %+v (%v)", runner.seen, err)
		}
	}
}

// A registered power transition returns the adapter's own failure, refuses an
// unbound adapter, and completes only on evidence naming the Machine and
// request it drove, whichever verb it carries.
func TestRegisteredPowerCompletesOnlyOnItsOwnEvidence(t *testing.T) {
	e := lifecycle.Execution{Context: "lab", Operation: "destroy", Attempt: 1, Block: reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "install"}}}
	r := Request{Arm: substrate.ArmBaremetal, Identity: Identity{Context: "lab", Object: "guest"}, Version: RequestVersion, Verb: Stop}
	pin, host := machine.HardwareIdentity{UUID: "guest"}, HostIdentity{UUID: "controller"}
	if err := DriveRegistered(context.Background(), nil, nil, e, r, pin, host); code(t, err) != powerRequestInvalid.Code {
		t.Fatalf("an unbound runner = %v", err)
	}
	failure := errors.New("unreachable")
	runner := &adapter{err: failure}
	if err := DriveRegistered(context.Background(), runner, nil, e, r, pin, host); !errors.Is(err, failure) || runner.seen.Operation != Operation {
		t.Fatalf("a failing adapter = %v, ran %q", err, runner.seen.Operation)
	}
	runner = &adapter{power: expected(Stop), machine: "another"}
	if err := DriveRegistered(context.Background(), runner, nil, e, r, pin, host); code(t, err) != powerEvidenceMismatch.Code {
		t.Fatalf("another Machine's evidence = %v", err)
	}
	runner = &adapter{power: expected(Stop)}
	if err := DriveRegistered(context.Background(), runner, nil, e, r, pin, host); err != nil || runner.seen.MaterialValues["lifecyclePower"] != "true" || runner.seen.Digest == "" {
		t.Fatalf("a stop = %v, ran %+v", err, runner.seen)
	}
}

// An unproved registered machine refuses as a changed identity, and the
// declared stops are a copy a caller cannot edit.
func TestTheRegisteredMachineRefusalAndTheDeclaredStopsAreFixed(t *testing.T) {
	if got := code(t, UnprovedRegisteredMachine()); got != powerIdentityChanged.Code {
		t.Fatalf("refusal = %s", got)
	}
	first := Stops()
	if !reflect.DeepEqual(first, stops) {
		t.Fatalf("stops = %+v", first)
	}
	first[0].Code = "edited"
	if Stops()[0].Code != powerRequestInvalid.Code {
		t.Fatal("editing the returned stops changed the declared ones")
	}
}

type registeredLend struct {
	execution lifecycle.Execution
	cluster   string
	deadline  time.Duration
	revoked   bool
}

func (l *registeredLend) LendHostAccess(_ context.Context, execution lifecycle.Execution, cluster, _ string, _ machine.Placement, deadline time.Duration) (secrets.Material, func(), error) {
	l.execution, l.cluster, l.deadline = execution, cluster, deadline
	return secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("lent")}), func() { l.revoked = true }, nil
}

// B1622: a registered stop of a hosted KubeVirt Machine reaches its host only
// through access minted from what its own attempt is lent, revoked once the
// run returns, and refuses with no lender, no operation lend, or as a start.
func TestARegisteredHostedStopRunsOnlyOnAccessItsAttemptLends(t *testing.T) {
	e := lifecycle.Execution{Context: "lab", Operation: "destroy", Attempt: 1, Block: reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "machine-vm"}}}
	r := Request{Arm: substrate.ArmKubeVirt, Identity: Identity{Context: "lab", Object: "guest"}, Version: RequestVersion, Verb: Stop,
		Controller: Access{Endpoint: substrate.KubeVirtEndpoint("nested", "guest"), HostCluster: "host", TLSVerify: true}}
	r.MachinePort = substrate.NewMachinePort(r.Arm, substrate.Controller{Endpoint: r.Controller.Endpoint, HostCluster: "host", TLSVerify: true}, "")
	pin := machine.HardwareIdentity{UUID: "cluster", Serial: "vm"}
	lender := &registeredLend{}
	runner := &adapter{power: expected(Stop)}
	if err := DriveRegistered(context.Background(), runner, nil, e, r, pin, HostIdentity{}); code(t, err) != powerRequestInvalid.Code || runner.seen.Operation != "" {
		t.Fatalf("a hosted stop with no lender = %v", err)
	}
	if err := DriveRegistered(context.Background(), runner, lender, e, r, pin, HostIdentity{}); code(t, err) != powerRequestInvalid.Code || lender.cluster != "" {
		t.Fatalf("a hosted stop outside an operation's lend = %v", err)
	}
	e.LendProduced = func(context.Context, lifecycle.ProducedInput) (secrets.Material, error) {
		return secrets.Material{}, nil
	}
	start := r
	start.Verb = Start
	if err := DriveRegistered(context.Background(), runner, lender, e, start, pin, HostIdentity{}); code(t, err) != powerRequestInvalid.Code || lender.cluster != "" {
		t.Fatalf("a registered start of a hosted Machine = %v", err)
	}
	if err := DriveRegistered(context.Background(), runner, lender, e, r, pin, HostIdentity{}); err != nil {
		t.Fatal(err)
	}
	if lender.cluster != "host" || lender.execution.Block.ID != "machine-vm" || lender.deadline != runner.seen.Deadline || !lender.revoked {
		t.Fatalf("the lend = %+v", lender)
	}
	if _, lent := runner.seen.Material[lentKubeconfig]; !lent || !slices.ContainsFunc(runner.seen.Materials, func(file lifecycle.MaterialFile) bool { return file.Secret == lentKubeconfig }) {
		t.Fatalf("the stop ran without the lent access: %+v", runner.seen.Materials)
	}
}

func TestRegisteredPowerIdentityRefusalRepeatsTheBoundCommand(t *testing.T) {
	execution := lifecycle.Execution{
		Context: "lab", Operation: "apply", Attempt: 1,
		Block:        reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "install"}},
		Continuation: "bootwright apply --context lab --stage machines --authorize example=proof",
	}
	request := Request{Arm: substrate.ArmBaremetal, Identity: Identity{Context: "lab", Object: "guest"}, Version: RequestVersion, Verb: Start}
	runner := &adapter{power: expected(Start)}
	err := DriveRegistered(t.Context(), runner, nil, execution, request, machine.HardwareIdentity{UUID: "guest"}, HostIdentity{UUID: "controller"})
	got := diagnostics.Of(runner.seen.Refusals[identityMismatch])
	if err != nil || len(got) != 1 || len(got[0].Exits) != 1 || got[0].Exits[0].Kind != diagnostics.ExitRepeat ||
		!strings.Contains(got[0].Remediation, execution.Continuation) {
		t.Fatalf("registered refusal = %+v, power returned %+v", got, diagnostics.Of(err))
	}
}
