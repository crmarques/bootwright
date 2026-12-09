package power

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/substrate"
)

func restartRequest(names ...string) PowerRequest {
	return PowerRequest{ContextName: "lab", Names: names}
}

// A controller restart freezes its own verb whatever --force says, asks the
// ordinary confirmation once, repeats as the command that names it and settles
// with the power it left alone.
func TestARestartBMCFreezesItsVerbAndLeavesThePowerAsItWas(t *testing.T) {
	runner, confirmer := &adapter{machine: "metal", power: "on", changed: true}, &answer{}
	request := restartRequest("metal")
	request.Force = true
	result, err := service(&boundary{}, runner, confirmer).RestartBMC(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	var frozen Request
	if err := json.Unmarshal(runner.seen.Canonical, &frozen); err != nil {
		t.Fatal(err)
	}
	if frozen.Verb != RestartBMC || frozen.Force || frozen.Version != RequestVersion {
		t.Fatalf("frozen = %+v", frozen)
	}
	if runner.seen.Repeat != "bootwright machine bmc restart --context lab --name metal" {
		t.Fatalf("repeat = %q", runner.seen.Repeat)
	}
	row := result.Machines[0]
	if result.Verb != RestartBMC || row.Power != machine.PowerOn || row.Previous != machine.PowerOn || !row.Changed {
		t.Fatalf("result = %+v", result)
	}
	if len(confirmer.asked) != 1 || confirmer.asked[0] != "restart-bmc machine metal in lab" {
		t.Fatalf("confirmation = %+v", confirmer.asked)
	}
}

// A controller restart is a journalled day-two command, attributed as
// bmc-restart with the Machines it names and its confirmation mode.
func TestARestartBMCIsJournalledAsItsOwnVerb(t *testing.T) {
	runner, confirmer := &adapter{machine: "metal", power: "on", changed: true}, &answer{}
	var admitted []operationstore.JournalAdmission
	journalled := service(&boundary{}, runner, confirmer).WithJournal(func(admission operationstore.JournalAdmission) *lifecycle.BoundedJournal {
		admitted = append(admitted, admission)
		return nil
	})
	if _, err := journalled.RestartBMC(context.Background(), restartRequest("metal")); err != nil {
		t.Fatal(err)
	}
	want := operationstore.JournalAdmission{Verb: "bmc-restart", Scope: operationstore.JournalScope{Machines: []string{"metal"}}, Confirmation: "interactive"}
	if len(admitted) != 1 || !reflect.DeepEqual(admitted[0], want) {
		t.Fatalf("admitted = %+v, want %+v", admitted, want)
	}
}

// The restart is held to the proofs of a physical power run before it is sent:
// the controller host and the declared MAC set are refused by the run.
func TestARestartBMCCarriesTheProofsOfAPhysicalPowerRun(t *testing.T) {
	runner := &adapter{machine: "metal", power: "on", changed: true}
	if _, err := service(&boundary{}, runner, nil).RestartBMC(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{controllerHost, hardwareMismatch, identityUnproved} {
		if runner.seen.Refusals[key] == nil {
			t.Fatalf("the run names no %s refusal: %v", key, runner.seen.Refusals)
		}
	}
	if runner.seen.MaterialValues["expectedMACsBase64"] == "" || runner.seen.MaterialValues["controllerHostUUIDBase64"] == "" {
		t.Fatalf("material = %v", runner.seen.MaterialValues)
	}
}

// Only a physical Machine reached through the Redfish arm is restarted. Every
// other Machine is refused naming itself and the remedy before anything is
// confirmed, lent or run.
func TestARestartBMCOfAMachineThatIsNotPhysicalRedfishIsRefusedBeforeAnyRun(t *testing.T) {
	for name, test := range map[string]struct {
		service Service
		machine string
	}{
		"a guest its libvirt provider emulates a controller for": {service(&boundary{}, &adapter{}, &answer{}), "guest"},
		"a hosted KubeVirt machine":                              {hostedService(&boundary{}, &hostedAdapter{}, &hostLender{}), "node-0"},
		"an external KubeVirt machine":                           {hostedService(&boundary{}, &hostedAdapter{}, &hostLender{}), "vm-0"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := test.service.RestartBMC(context.Background(), restartRequest(test.machine))
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "machine.power" || reported[0].Object == nil || reported[0].Object.Name != test.machine ||
				!strings.Contains(reported[0].Message, "not a physical machine managed through Redfish") || reported[0].Remediation == "" {
				t.Fatalf("refusal = %+v", reported)
			}
		})
	}
}

func TestARefusedRestartBMCAsksAndRunsNothing(t *testing.T) {
	runner, runtime, confirmer := &adapter{}, &boundary{}, &answer{}
	if _, err := service(runtime, runner, confirmer).RestartBMC(context.Background(), restartRequest("guest")); err == nil {
		t.Fatal("a guest's controller was restarted")
	}
	if runtime.entered != 0 || runner.seen.Implementation != "" || len(confirmer.asked) != 0 {
		t.Fatalf("a refused restart entered %d runtimes, ran %q and asked %v", runtime.entered, runner.seen.Implementation, confirmer.asked)
	}
}

func TestARestartBMCNamesTheControllerMachineAndRefusesIt(t *testing.T) {
	runner := &adapter{}
	if _, err := service(&boundary{}, runner, nil).RestartBMC(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"controller"}, SkipConfirmation: true}); err == nil || runner.seen.Implementation != "" {
		t.Fatalf("the controller machine's own controller was restarted: %v", err)
	}
}

// A restart takes the runtime the other power commands take, so a context
// whose lifecycle is held by another operation refuses it and nothing runs.
func TestARestartBMCInheritsTheLifecycleRefusalOfPowerCommands(t *testing.T) {
	busy := diagnostics.NewFailureWithRemediation("context.busy", "another operation holds this context", "", "wait for it to finish")
	runner, confirmer := &adapter{machine: "metal", power: "on", changed: true}, &answer{}
	_, err := service(unlent{busy}, runner, confirmer).RestartBMC(context.Background(), restartRequest("metal"))
	if !errors.Is(err, busy) && (len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != "context.busy") {
		t.Fatalf("a held context did not refuse the restart: %v", err)
	}
	if runner.seen.Implementation != "" {
		t.Fatal("a held context reached the adapter")
	}
}

// Several Machines are one batch with one confirmation, the way a stop is.
func TestSeveralControllerRestartsAreOneConfirmedConcurrentBatch(t *testing.T) {
	runner, confirmer := &fleet{}, &answer{}
	service, _, _ := batchService(0, runner, nil, confirmer, nil)
	results, err := service.RestartBMC(context.Background(), restartRequest("rack", "metal"))
	if err != nil {
		t.Fatal(err)
	}
	if len(confirmer.asked) != 1 || confirmer.asked[0] != "restart-bmc machines metal, rack in lab" {
		t.Fatalf("confirmation = %+v", confirmer.asked)
	}
	var names []string
	for _, row := range results.Machines {
		names = append(names, row.Machine)
		if row.Power != machine.PowerOn || row.Previous != machine.PowerOn || !row.Changed {
			t.Fatalf("row = %+v", row)
		}
	}
	if !slices.Equal(names, []string{"metal", "rack"}) {
		t.Fatalf("rows = %v", names)
	}
}

func TestRestartBMCEvidenceIsAcceptedOnlyForARestartThatHeldThePower(t *testing.T) {
	request := Request{Identity: Identity{Context: "lab", Object: "metal"}, Verb: RestartBMC}
	for _, power := range []string{machine.PowerOn, machine.PowerOff} {
		valid := Evidence{Changed: true, Machine: "metal", Postcondition: true, Power: power, Previous: power, Request: "digest"}
		if _, err := validate(encode(t, valid), request, "digest"); err != nil {
			t.Fatalf("%s: %v", power, err)
		}
	}
	for _, test := range []struct {
		name     string
		evidence Evidence
		code     string
	}{
		{"a power that moved", Evidence{Changed: true, Machine: "metal", Postcondition: true, Power: machine.PowerOff, Previous: machine.PowerOn, Request: "digest"}, "power.unproved"},
		{"no restart observed", Evidence{Machine: "metal", Postcondition: true, Power: machine.PowerOn, Previous: machine.PowerOn, Request: "digest"}, "power.unproved"},
		{"no postcondition", Evidence{Changed: true, Machine: "metal", Power: machine.PowerOn, Previous: machine.PowerOn, Request: "digest"}, "power.unproved"},
		{"no power", Evidence{Changed: true, Machine: "metal", Postcondition: true, Request: "digest"}, "power.unproved"},
		{"media a restart never reads", Evidence{Changed: true, Machine: "metal", Postcondition: true, Power: machine.PowerOn, Previous: machine.PowerOn, Media: MediaNone, Request: "digest"}, "power.evidence-mismatch"},
		{"another machine", Evidence{Changed: true, Machine: "rack", Postcondition: true, Power: machine.PowerOn, Previous: machine.PowerOn, Request: "digest"}, "power.evidence-mismatch"},
		{"another request", Evidence{Changed: true, Machine: "metal", Postcondition: true, Power: machine.PowerOn, Previous: machine.PowerOn, Request: "other"}, "power.evidence-mismatch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := validate(encode(t, test.evidence), request, "digest")
			if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != test.code {
				t.Fatalf("diagnostics = %+v, want %s", reported, test.code)
			}
		})
	}
}

func TestARestartBMCReportsOneStepWithTheRolesGroups(t *testing.T) {
	groups := [][2]string{{"read-state", "ok"}, {"read-media", "running"}, {"read-media", "ok"}, {"restart-controller", "running"}, {"restart-controller", "ok"}}
	reporter := &announced{}
	runner := &adapter{machine: "metal", power: "on", changed: true, groups: groups}
	_, err := New(stateSource{}, evidenceSource{}, &pins{}, &boundary{}, runner, nil, nil, reporter, nil).
		RestartBMC(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true})
	if err != nil {
		t.Fatal(err)
	}
	var details []string
	for _, event := range reporter.events {
		if event.Description != "Restart the management controller of Machine/metal" {
			t.Fatalf("event = %+v", event)
		}
		details = append(details, event.Group+"|"+event.Detail+"|"+event.Status)
	}
	last := reporter.events[len(reporter.events)-1]
	if last.Group != "" || last.Status != "changed" || last.Detail != "controller restarted, power on" || !slices.Contains(details, "restart-controller|restart the management controller|running") {
		t.Fatalf("events = %v", details)
	}
}

func TestARestartBMCDeadlineCoversTheRestartAndTheReadsAroundIt(t *testing.T) {
	bounds, _ := substrate.MachineBoundsFor(substrate.ArmBaremetal)
	if bounds.ControllerRestart != substrate.ControllerRestartBound {
		t.Fatalf("the physical arm bounds a restart by %s, not %s", bounds.ControllerRestart, substrate.ControllerRestartBound)
	}
	if got, want := powerDeadline(substrate.ArmBaremetal, RestartBMC), bounds.ControllerRestart+4*bounds.StateRead+runOverhead; got != want {
		t.Fatalf("deadline = %s, want %s", got, want)
	}
	if libvirt, _ := substrate.MachineBoundsFor(substrate.ArmLibvirt); libvirt.ControllerRestart != 0 {
		t.Fatalf("an emulated controller publishes a restart bound %s", libvirt.ControllerRestart)
	}
}

// sharedState renders the golden catalog with physical Machines whose BMC
// addresses are the ones given, in order, named node-01 onwards.
type sharedState struct{ addresses []string }

func (s sharedState) RenderEffective(context.Context, compilation.EffectiveRequest) (*compilation.EffectiveResult, error) {
	objects := goldenCatalog(nil).Objects()
	for index, address := range s.addresses {
		name := fmt.Sprintf("node-%02d", index+1)
		objects = append(objects, object(api.Machine, name, m("os", m("provided", m()), "network", addresses(fmt.Sprintf("192.0.2.%d/24", 100+index)),
			"hardware", m("bmc", m("address", address, "credentialsRef", name+"-bmc"),
				"nics", list(m("name", "eno1", "macAddress", fmt.Sprintf("52:54:00:9a:1d:%02d", index)))))))
	}
	return &compilation.EffectiveResult{Effective: api.NewCatalog(objects)}, nil
}

// Two Machines behind one BMC authority would have it restarted twice, and a
// controller shared by several servers restarts for all of them: a batch that
// names two refuses before it is confirmed or run, whichever way the authority
// is spelled, while one Machine per controller runs.
func TestARestartBMCBatchNamingTwoMachinesBehindOneControllerIsRefusedBeforeAnyRun(t *testing.T) {
	for name, addresses := range map[string][]string{
		"the same address": {"https://chassis.example.test/redfish/v1/Systems/1", "https://chassis.example.test/redfish/v1/Systems/2"},
		"a defaulted port": {"https://chassis.example.test/redfish/v1/Systems/1", "https://chassis.example.test:443/redfish/v1/Systems/2"},
	} {
		t.Run(name, func(t *testing.T) {
			runner, confirmer := &fleet{}, &answer{}
			runtime, proved := &lender{}, &pins{}
			service := New(sharedState{addresses}, evidenceSource{}, proved, runtime, runner, nil, confirmer, nil, nil)
			_, err := service.RestartBMC(context.Background(), restartRequest("node-02", "node-01"))
			found := diagnostics.Of(err)
			if len(found) != 1 || found[0].Code != "machine.power" {
				t.Fatalf("err = %v, diagnostics %+v", err, found)
			}
			for _, want := range []string{"Machine/node-01", "Machine/node-02", "chassis.example.test:443", "restart"} {
				if !strings.Contains(found[0].Message, want) {
					t.Fatalf("message %q does not name %q", found[0].Message, want)
				}
			}
			if found[0].Remediation == "" || len(confirmer.asked) != 0 || runtime.entered != 0 {
				t.Fatalf("remediation %q, asked %v, lent %d", found[0].Remediation, confirmer.asked, runtime.entered)
			}
		})
	}
}

func TestARestartBMCBatchOfMachinesOnDistinctControllersRuns(t *testing.T) {
	for name, addresses := range map[string][]string{
		"another host":   {"https://one.example.test/redfish/v1/Systems/1", "https://two.example.test/redfish/v1/Systems/1"},
		"another port":   {"https://chassis.example.test/redfish/v1/Systems/1", "https://chassis.example.test:8443/redfish/v1/Systems/1"},
		"another scheme": {"https://chassis.example.test/redfish/v1/Systems/1", "http://chassis.example.test/redfish/v1/Systems/1"},
	} {
		t.Run(name, func(t *testing.T) {
			runner, confirmer := &fleet{}, &answer{}
			service := New(sharedState{addresses}, evidenceSource{}, &pins{}, &lender{}, runner, nil, confirmer, nil, nil)
			if _, err := service.RestartBMC(context.Background(), restartRequest("node-01", "node-02")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTwoMachinesBehindOneControllerMayStillBePowerOperatedTogether(t *testing.T) {
	runner, confirmer := &fleet{}, &answer{}
	addresses := []string{"https://chassis.example.test/redfish/v1/Systems/1", "https://chassis.example.test/redfish/v1/Systems/2"}
	service := New(sharedState{addresses}, evidenceSource{}, &pins{}, &lender{}, runner, nil, confirmer, nil, nil)
	if _, err := service.Start(context.Background(), restartRequest("node-01", "node-02")); err != nil {
		t.Fatal(err)
	}
}
