package power

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

// stateSource renders the fixture catalog, with each named Machine's controller
// trust declared as tls gives it.
type stateSource struct{ tls map[string]api.Value }

func (s stateSource) RenderEffective(context.Context, compilation.EffectiveRequest) (*compilation.EffectiveResult, error) {
	if s.tls != nil {
		return &compilation.EffectiveResult{Effective: goldenCatalog(s.tls)}, nil
	}
	return &compilation.EffectiveResult{Effective: catalog()}, nil
}

// evidenceSource answers as a current apply that completed guest's machine
// block, unless states names what each Machine's block reached instead.
type evidenceSource struct {
	states map[string]machine.OwnershipState
}

func (e evidenceSource) Realization(_ context.Context, _, name string) (machine.OwnershipState, bool, error) {
	if e.states != nil {
		return realizedAs(e.states)(name)
	}
	return realized()(name)
}

// boundary lends a runtime as the lifecycle does: inside the context the
// request names, refusing a run that drives what another context of held
// reserves, and a run that asks to retain its output is given a file named
// under an identity of its own, and one that does not is given none.
type boundary struct {
	requested []string
	entered   int
	retaining []bool
	held      []infrastructureservices.HostReservation
	drives    [][]lifecycle.Drive
}

func (b *boundary) WithRuntime(ctx context.Context, request lifecycle.RuntimeRequest, call func(context.Context, lifecycle.Runtime) error) error {
	b.entered++
	b.requested = slices.Clone(request.Secrets)
	b.retaining = append(b.retaining, request.Retain != nil)
	b.drives = append(b.drives, request.Drives)
	if err := lifecycle.RefuseHeldDrives(request.ContextName, b.held, request.Drives); err != nil {
		return err
	}
	identity := lifecycle.ContextIdentity{Name: request.ContextName}
	if request.Retain == nil {
		return call(ctx, lifecycle.Runtime{Context: identity, Material: map[string]secrets.Material{}})
	}
	return call(ctx, lifecycle.Runtime{
		Context: identity, Material: map[string]secrets.Material{}, Output: &retained{},
		LogLocation:       "/var/log/bootwright/contexts/lab/runs/run-000001.output",
		Logs:              []string{"contexts/lab/runs/run-000001.output"},
		Run:               "run-000001",
		OutputRemediation: lentRemediation,
	})
}

// lentRemediation stands in for what the lender says a run's output failure
// asks an operator to read.
const lentRemediation = "read the adapter output retained in this run's Logs file"

// retained stands in for the file a bounded run keeps its adapter output in.
type retained struct{ written []byte }

func (r *retained) Write(value []byte) (int, error) {
	r.written = append(r.written, value...)
	return len(value), nil
}

// announced records what an operator is told, in the order it is told: the
// log location as "logs" and each progress event as "progress".
type announced struct {
	locations []string
	named     []lifecycle.LogLocation
	events    []lifecycle.ProgressEvent
	order     []string
}

func (a *announced) ReportLogLocation(_ context.Context, location lifecycle.LogLocation) {
	a.locations = append(a.locations, location.Path)
	a.named = append(a.named, location)
	a.order = append(a.order, "logs")
}

func (a *announced) ReportProgress(_ context.Context, event lifecycle.ProgressEvent) {
	a.events = append(a.events, event)
	a.order = append(a.order, "progress")
}

// adapter answers for the Machine it is told to, "guest" unless the case names
// another, because evidence naming any other Machine is refused. It reports
// each of groups to the run's progress, as the power role's group records do,
// before it answers.
type adapter struct {
	seen    lifecycle.RunRequest
	machine string
	power   string
	changed bool
	media   [2]string
	groups  [][2]string
	err     error
}

func (a *adapter) Run(ctx context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	a.seen = request
	for _, group := range a.groups {
		if request.Progress != nil {
			request.Progress(ctx, group[0], group[1], lifecycle.ByteProgress{})
		}
	}
	if a.err != nil {
		return lifecycle.RunResult{}, a.err
	}
	answering := a.machine
	if answering == "" {
		answering = "guest"
	}
	evidence, err := json.Marshal(Evidence{
		Changed: a.changed, Machine: answering, Postcondition: true,
		Power: a.power, Previous: "on", Media: a.media[0], PreviousMedia: a.media[1], Request: request.Digest,
	})
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	return lifecycle.RunResult{Outcome: "changed", Evidence: evidence}, nil
}

type answer struct {
	asked  []string
	refuse error
}

func (*answer) Interactive() bool { return true }

// Confirm records each question as the action, the Machines and the context
// it names.
func (a *answer) Confirm(_ context.Context, asked confirm.Question) error {
	action := map[confirm.Kind]string{confirm.StopMachine: "stop", confirm.RestartMachine: "restart", confirm.EjectMedia: "eject-media", confirm.RestartBMC: "restart-bmc"}[asked.Kind]
	if asked.Force {
		action = "force " + action
	}
	action += " machine"
	if len(asked.Objects) > 1 {
		action += "s"
	}
	a.asked = append(a.asked, action+" "+strings.Join(asked.Objects, ", ")+" in "+asked.Context)
	return a.refuse
}

// pins stands in for the identity the apply this context holds proved, and
// records every Machine it was asked about.
type pins struct {
	asked    [][2]string
	identity machine.HardwareIdentity
	found    bool
	err      error
	host     *HostIdentity
	hostErr  error
}

func (p *pins) ProvedIdentity(_ context.Context, contextName, name string) (machine.HardwareIdentity, bool, error) {
	p.asked = append(p.asked, [2]string{contextName, name})
	return p.identity, p.found, p.err
}

// testHost is the controller host's own identity the tests run beside, one
// no fixture's management controller reports.
var testHost = HostIdentity{UUID: "8e1b6a3c-0d7f-4c2a-9a51-3f0c2d4b5e61", MACs: []string{"aa:bb:cc:00:00:01"}}

// hostValues is testHost as a physical run's material carries it.
var hostValues = map[string]string{
	"controllerHostUUIDBase64": "OGUxYjZhM2MtMGQ3Zi00YzJhLTlhNTEtM2YwYzJkNGI1ZTYx",
	"controllerHostMACsBase64": "YWE6YmI6Y2M6MDA6MDA6MDE=",
}

func (p *pins) ControllerHost(context.Context) (HostIdentity, error) {
	if p.hostErr != nil || p.host != nil {
		return *cmp.Or(p.host, &HostIdentity{}), p.hostErr
	}
	return testHost, nil
}

func service(runtime Runtime, runner Runner, confirmer confirm.Confirmer) Service {
	return New(stateSource{}, evidenceSource{}, &pins{}, runtime, runner, nil, confirmer, nil, nil)
}

func TestAStopCrossesTheAdapterWithItsFrozenRequestAndBoundCredential(t *testing.T) {
	runtime, runner, confirmer := &boundary{}, &adapter{power: "off"}, &answer{}
	result, err := service(runtime, runner, confirmer).Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Machines) != 1 || result.Context != "lab" || result.Verb != Stop {
		t.Fatalf("result = %+v", result)
	}
	if row := result.Machines[0]; row.Power != machine.PowerOff || row.Machine != "guest" || row.Verb != Stop || row.Context != "lab" {
		t.Fatalf("row = %+v", row)
	}
	if runner.seen.Implementation != Implementation || runner.seen.Operation != Operation {
		t.Fatalf("adapter entrypoint = %q/%q", runner.seen.Implementation, runner.seen.Operation)
	}
	if !slices.Contains(runtime.requested, "bmc") || !slices.Contains(runtime.requested, "host-identity") {
		t.Fatalf("bound Secrets = %+v", runtime.requested)
	}
	names := []string{}
	for _, file := range runner.seen.Materials {
		names = append(names, file.Name)
	}
	for _, want := range []string{"bmc-user", "bmc-password", "id", "known_hosts"} {
		if !slices.Contains(names, want) {
			t.Fatalf("material %q is not written for the run: %+v", want, names)
		}
	}
	if len(confirmer.asked) != 1 || confirmer.asked[0] != "stop machine guest in lab" {
		t.Fatalf("confirmation = %+v", confirmer.asked)
	}
}

// The runner records what a run is for against its job, so a run still holding
// it refuses only its own context's next run and names what it is doing: a
// power run names its context and its one step, and a reading names its
// context and the host it reads through. Neither reaches the frozen request.
func TestAPowerRunNamesItsContextAndStep(t *testing.T) {
	for _, test := range []struct {
		force bool
		want  string
	}{{false, "Stop Machine/guest"}, {true, "Force off Machine/guest"}} {
		runner := &adapter{power: "off"}
		if _, err := service(&boundary{}, runner, &answer{}).Stop(context.Background(),
			PowerRequest{ContextName: "lab", Names: []string{"guest"}, Force: test.force, SkipConfirmation: true}); err != nil {
			t.Fatal(err)
		}
		if runner.seen.Context != "lab" || runner.seen.Description != test.want || runner.seen.Block != "" {
			t.Fatalf("the run names context %q, block %q and description %q, want lab and %q",
				runner.seen.Context, runner.seen.Block, runner.seen.Description, test.want)
		}
		if strings.Contains(string(runner.seen.Canonical), test.want) {
			t.Fatalf("the frozen request carries the step: %s", runner.seen.Canonical)
		}
	}
	surveys := &surveyor{reports: map[string]string{"guest": machine.PowerOn}}
	if _, _, err := New(stateSource{}, evidenceSource{}, &pins{}, &boundary{}, surveys, nil, nil, nil, nil).
		Read(context.Background(), "lab", selected()); err != nil {
		t.Fatal(err)
	}
	if len(surveys.runs) == 0 {
		t.Fatal("the reading ran nothing")
	}
	for _, run := range surveys.runs {
		var survey ReadSurvey
		if err := json.Unmarshal(run.Canonical, &survey); err != nil {
			t.Fatal(err)
		}
		want := "Read the power state through Machine/" + survey.Placement.Machine
		if survey.Placement.Machine == "" || run.Context != "lab" || run.Description != want {
			t.Fatalf("a reading names context %q and description %q, want lab and %q", run.Context, run.Description, want)
		}
	}
}

// A power run registers no operation, so its retained output is the only
// record of what its adapter did. The location is named before the adapter
// runs, because a run that refuses never reaches the result that carries it.
func TestAPowerRunRetainsItsAdapterOutputAndNamesWhereFirst(t *testing.T) {
	runtime, runner, confirmer, reporter := &boundary{}, &adapter{power: "off"}, &answer{}, &announced{}
	service := New(stateSource{}, evidenceSource{}, &pins{}, runtime, runner, nil, confirmer, reporter, nil)
	result, err := service.Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}})
	if err != nil {
		t.Fatal(err)
	}
	location := "/var/log/bootwright/contexts/lab/runs/run-000001.output"
	if len(reporter.locations) != 1 || reporter.locations[0] != location {
		t.Fatalf("announced locations = %+v", reporter.locations)
	}
	if runner.seen.Output == nil {
		t.Fatal("the adapter was run with nothing to retain its output in")
	}
	if row := result.Machines[0]; row.LogLocation != location || !slices.Equal(row.Logs, []string{"contexts/lab/runs/run-000001.output"}) || row.Run != "run-000001" {
		t.Fatalf("result logs = %q %+v run %q", row.LogLocation, row.Logs, row.Run)
	}
	if want := (lifecycle.LogLocation{Path: location, Context: "lab", Run: "run-000001"}); len(reporter.named) != 1 || reporter.named[0] != want {
		t.Fatalf("announced %+v, want %+v", reporter.named, want)
	}
	refusing := &adapter{err: errors.New("the adapter operation did not complete")}
	reporter = &announced{}
	if _, err := New(stateSource{}, evidenceSource{}, &pins{}, runtime, refusing, nil, confirmer, reporter, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}}); !errors.Is(err, refusing.err) {
		t.Fatalf("a refused run reported %v, not the adapter's own refusal", err)
	}
	if len(reporter.locations) != 1 || reporter.locations[0] != location {
		t.Fatalf("a refused run left nothing named to read: %+v", reporter.locations)
	}
}

// A stop waits on the guest for as long as it takes to shut down, so the run
// is one progress step after the log location, the role's groups are its
// sub-steps, and it settles with the outcome and the power it proved. A run
// that proves nothing settles as what it is: refused, unproved or canceled.
func TestAPowerRunReportsOneStepWithTheRolesGroups(t *testing.T) {
	groups := [][2]string{{"read-state", "running"}, {"read-state", "ok"}, {"power-off", "running"}, {"power-off", "ok"}}
	step := func(description, group, detail, status string) lifecycle.ProgressEvent {
		return lifecycle.ProgressEvent{Block: "power", Description: description, Group: group, Detail: detail,
			Status: status, Position: 1, Total: 1}
	}
	for _, test := range []struct {
		name   string
		force  bool
		runner Runner
		want   []lifecycle.ProgressEvent
	}{
		{"a stop that changed the power", false, &adapter{power: "off", changed: true, groups: groups}, []lifecycle.ProgressEvent{
			step("Stop Machine/guest", "", "", "running"),
			step("Stop Machine/guest", "read-state", "read the power state", "running"),
			step("Stop Machine/guest", "read-state", "read the power state", "ok"),
			step("Stop Machine/guest", "power-off", "shut down", "running"),
			step("Stop Machine/guest", "power-off", "shut down", "ok"),
			step("Stop Machine/guest", "", "off", "changed"),
		}},
		{"a stop of a Machine already off", false, &adapter{power: "off", groups: groups[:2]}, []lifecycle.ProgressEvent{
			step("Stop Machine/guest", "", "", "running"),
			step("Stop Machine/guest", "read-state", "read the power state", "running"),
			step("Stop Machine/guest", "read-state", "read the power state", "ok"),
			step("Stop Machine/guest", "", "off", "unchanged"),
		}},
		{"a forced stop", true, &adapter{power: "off", changed: true, groups: groups[2:3]}, []lifecycle.ProgressEvent{
			step("Force off Machine/guest", "", "", "running"),
			step("Force off Machine/guest", "power-off", "power off", "running"),
			step("Force off Machine/guest", "", "off", "changed"),
		}},
		{"a refused run", false, &adapter{err: errors.New("the adapter operation did not complete")}, []lifecycle.ProgressEvent{
			step("Stop Machine/guest", "", "", "running"),
			step("Stop Machine/guest", "", "", "failed"),
		}},
		{"an unproved run", false, &adapter{power: "on"}, []lifecycle.ProgressEvent{
			step("Stop Machine/guest", "", "", "running"),
			step("Stop Machine/guest", "", "", "unknown"),
		}},
		{"a canceled run", false, &adapter{err: context.Canceled}, []lifecycle.ProgressEvent{
			step("Stop Machine/guest", "", "", "running"),
			step("Stop Machine/guest", "", "", "canceled"),
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			reporter := &announced{}
			_, _ = New(stateSource{}, evidenceSource{}, &pins{}, &boundary{}, test.runner, nil, nil, reporter, nil).
				Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, Force: test.force, SkipConfirmation: true})
			if len(reporter.order) == 0 || reporter.order[0] != "logs" || slices.Contains(reporter.order[1:], "logs") {
				t.Fatalf("reported in the order %v, want the log location first", reporter.order)
			}
			if !reflect.DeepEqual(reporter.events, test.want) {
				t.Fatalf("progress =\n%+v\nwant\n%+v", reporter.events, test.want)
			}
		})
	}
	reporter := &announced{}
	if _, _, err := New(stateSource{}, evidenceSource{}, &pins{}, &boundary{}, &surveyor{reports: map[string]string{"guest": machine.PowerOn}}, nil, nil, reporter, nil).
		Read(context.Background(), "lab", selected()); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(reporter.order, "logs") {
		t.Fatalf("a reading named a log location: %v", reporter.order)
	}
}

// A power run names where its output is, so an adapter failure that output
// explains points there. A reading names none, so its request carries no
// remediation pointing at output an operator is never told about.
func TestOnlyARunThatNamesItsOutputPointsAFailureAtIt(t *testing.T) {
	runner := &adapter{power: "off"}
	if _, err := service(&boundary{}, runner, nil).Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if runner.seen.OutputRemediation != lentRemediation {
		t.Fatalf("the power run's request says %q, not what its lender named", runner.seen.OutputRemediation)
	}
	surveyor := &surveyor{reports: map[string]string{"guest": machine.PowerOn}}
	if _, _, err := service(&boundary{}, surveyor, nil).Read(context.Background(), "lab", selected()); err != nil {
		t.Fatal(err)
	}
	if len(surveyor.runs) == 0 {
		t.Fatal("the reading crossed no adapter")
	}
	for _, run := range surveyor.runs {
		if run.OutputRemediation != "" {
			t.Fatalf("a reading points its failures at %q, which it never names", run.OutputRemediation)
		}
	}
}

// A reading names no retained output, so it asks its runtime to keep none and
// its adapter writes into nothing; only a power run, which names its file,
// asks for one.
func TestOnlyARunThatNamesItsOutputAsksToRetainIt(t *testing.T) {
	converging := &boundary{}
	if _, err := service(converging, &adapter{power: "off"}, nil).Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(converging.retaining, []bool{true}) {
		t.Fatalf("a power run asked to retain its output %v", converging.retaining)
	}
	reading, surveyor := &boundary{}, &surveyor{reports: map[string]string{"guest": machine.PowerOn}}
	if _, _, err := service(reading, surveyor, nil).Read(context.Background(), "lab", selected()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(reading.retaining, []bool{false}) {
		t.Fatalf("a reading asked to retain its output %v", reading.retaining)
	}
	if len(surveyor.runs) == 0 {
		t.Fatal("the reading crossed no adapter")
	}
	for _, run := range surveyor.runs {
		if run.Output != nil {
			t.Fatal("a reading's adapter was given a file to retain its output in")
		}
	}
}

// A run that fails once its runtime is lent proves no power state, but a JSON
// invocation reports no progress, so the refusal itself must carry where that
// output is. A refusal before the runtime is lent names no file.
func TestARefusedRunReturnsOnlyWhereItsOutputIs(t *testing.T) {
	location := "/var/log/bootwright/contexts/lab/runs/run-000001.output"
	logs := []string{"contexts/lab/runs/run-000001.output"}
	for _, test := range []struct {
		name   string
		runner *adapter
	}{
		{"the adapter refuses", &adapter{err: errors.New("the adapter operation did not complete")}},
		{"its evidence is refused", &adapter{power: "on"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := service(&boundary{}, test.runner, nil).Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, SkipConfirmation: true})
			if err == nil {
				t.Fatal("a failed run succeeded")
			}
			if result == nil || len(result.Machines) != 1 {
				t.Fatalf("the refusal named %+v, not the run's retained output", result)
			}
			row := result.Machines[0]
			if row.LogLocation != location || !slices.Equal(row.Logs, logs) || row.Machine != "guest" {
				t.Fatalf("the refusal named %+v, not the run's retained output", row)
			}
			if row.Context != "" || row.Verb != "" || row.Power != "" || row.Previous != "" || row.Changed {
				t.Fatalf("a refused run reported what it never proved: %+v", row)
			}
		})
	}
	refused := unlent{errors.New("the controller runtime is unavailable")}
	result, err := service(refused, &adapter{power: "off"}, nil).Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, SkipConfirmation: true})
	if !errors.Is(err, refused.err) || result == nil || len(result.Machines) != 0 {
		t.Fatalf("a runtime that was never lent returned %+v, %v", result, err)
	}
}

// unlent refuses before it lends a runtime, so no run output is named.
type unlent struct{ err error }

func (u unlent) WithRuntime(context.Context, lifecycle.RuntimeRequest, func(context.Context, lifecycle.Runtime) error) error {
	return u.err
}

// Powering a machine on interrupts nothing, so it asks nothing. Stopping and
// restarting interrupt a running system, so they always do.
func TestOnlyAnInterruptingVerbAsksForConfirmation(t *testing.T) {
	for _, test := range []struct {
		name   string
		settle string
		invoke func(Service) (*Results, error)
		asks   bool
	}{
		{"start", machine.PowerOn, func(s Service) (*Results, error) {
			return s.Start(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}})
		}, false},
		{"stop", machine.PowerOff, func(s Service) (*Results, error) {
			return s.Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}})
		}, true},
		{"restart", machine.PowerOn, func(s Service) (*Results, error) {
			return s.Restart(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}})
		}, true},
		{"eject-media", machine.PowerOn, func(s Service) (*Results, error) {
			return s.EjectMedia(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}})
		}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			confirmer := &answer{}
			runner := &adapter{power: test.settle}
			if test.name == "eject-media" {
				runner.media = [2]string{MediaNone, MediaPresent}
			}
			if _, err := test.invoke(service(&boundary{}, runner, confirmer)); err != nil {
				t.Fatal(err)
			}
			if asked := len(confirmer.asked) == 1; asked != test.asks {
				t.Fatalf("asked = %t, want %t", asked, test.asks)
			}
		})
	}
}

func TestADeclinedOrUnavailableConfirmationRunsNothing(t *testing.T) {
	runner := &adapter{power: "off"}
	confirmer := &answer{refuse: errors.New("declined")}
	if _, err := service(&boundary{}, runner, confirmer).Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}}); err == nil {
		t.Fatal("a declined confirmation ran the operation")
	}
	if runner.seen.Implementation != "" {
		t.Fatal("a declined confirmation reached the adapter")
	}
	if _, err := service(&boundary{}, runner, nil).Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}}); err == nil {
		t.Fatal("an unavailable confirmer ran the operation")
	}
	if _, err := service(&boundary{}, runner, nil).Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
}

// The prompt names the Machine and the context it acts in, and a refusal is the
// confirmer's own, which names the command that repeats it with --yes. Without
// a confirmer power names that command itself, under its own code.
func TestAPowerPromptNamesTheMachineAndItsContextAndKeepsItsRefusal(t *testing.T) {
	declined := diagnostics.Diagnostic{Severity: "error", Code: "machine.power", Message: "power confirmation was declined; nothing changed",
		Remediation: "review it, then repeat bootwright machine stop --context lab --name guest with --yes"}
	runner := &adapter{power: "off"}
	confirmer := &answer{refuse: &diagnostics.Failure{Diagnostics: []diagnostics.Diagnostic{declined}}}
	_, err := service(&boundary{}, runner, confirmer).Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, Force: true})
	if reported := diagnostics.Of(err); !reflect.DeepEqual(reported, []diagnostics.Diagnostic{declined}) {
		t.Fatalf("a declined stop = %+v, want the confirmer's own refusal", reported)
	}
	if !slices.Equal(confirmer.asked, []string{"force stop machine guest in lab"}) || runner.seen.Implementation != "" {
		t.Fatalf("asked %v; the adapter saw %q", confirmer.asked, runner.seen.Implementation)
	}
	for _, test := range []struct {
		request PowerRequest
		invoke  func(Service, context.Context, PowerRequest) (*Results, error)
		kind    string
	}{
		{PowerRequest{ContextName: "lab", Names: []string{"guest"}}, Service.Stop, "stop-machine"},
		{PowerRequest{ContextName: "lab", Names: []string{"guest"}, Force: true}, Service.Restart, "restart-machine"},
	} {
		_, err := test.invoke(service(&boundary{}, runner, nil), context.Background(), test.request)
		want := []diagnostics.Diagnostic{{Severity: "error", Code: "runtime.internal", Message: "the " + test.kind + " confirmation is not configured", Remediation: confirm.MissingRemedy}}
		if reported := diagnostics.Of(err); !reflect.DeepEqual(reported, want) {
			t.Fatalf("an unconfirmable request = %+v, want %+v", reported, want)
		}
	}
}

// The reported state is the state the controller proved, so a verb whose state
// never arrived is unknown rather than successful.
func TestAStateTheControllerNeverReachedIsNeverReportedAsSettled(t *testing.T) {
	runner := &adapter{power: "on"}
	if _, err := service(&boundary{}, runner, nil).Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, SkipConfirmation: true}); err == nil {
		t.Fatal("a machine still running satisfied a stop")
	}
}

// A physical Machine is held to the identity the context's current apply
// proved. The pin reaches the adapter base64-encoded, because a run's
// variables are rendered as templates when they are read, and a field the
// proof recorded empty is not sent at all.
func TestAProvedMachineCarriesItsIdentityToTheAdapter(t *testing.T) {
	for _, test := range []struct {
		name string
		pin  machine.HardwareIdentity
		want map[string]string
	}{
		{"uuid and serial", machine.HardwareIdentity{UUID: "4C4C4544-0042-3510-8052-B4C04F4D4E31", Serial: "{{ 6 * 7 }}?~"},
			map[string]string{
				"pinnedUUIDBase64":   "NEM0QzQ1NDQtMDA0Mi0zNTEwLTgwNTItQjRDMDRGNEQ0RTMx",
				"pinnedSerialBase64": "e3sgNiAqIDcgfX0/fg==",
			}},
		{"uuid alone", machine.HardwareIdentity{UUID: "4C4C4544-0042-3510-8052-B4C04F4D4E31"},
			map[string]string{"pinnedUUIDBase64": "NEM0QzQ1NDQtMDA0Mi0zNTEwLTgwNTItQjRDMDRGNEQ0RTMx"}},
		{"serial alone", machine.HardwareIdentity{Serial: "SN1"},
			map[string]string{"pinnedSerialBase64": "U04x"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			proved, runner := &pins{identity: test.pin, found: true}, &adapter{machine: "metal", power: "off"}
			result, err := New(stateSource{}, evidenceSource{}, proved, &boundary{}, runner, nil, nil, nil, nil).
				Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Machines) != 1 || result.Machines[0].Machine != "metal" {
				t.Fatalf("result = %+v", result)
			}
			maps.Copy(test.want, hostValues)
			if !maps.Equal(runner.seen.MaterialValues, test.want) {
				t.Fatalf("material values = %v, want %v", runner.seen.MaterialValues, test.want)
			}
			if !slices.Equal(proved.asked, [][2]string{{"lab", "metal"}}) {
				t.Fatalf("pins asked = %v", proved.asked)
			}
		})
	}
}

// A pinned run names the one refusal its adapter may give before any power
// request: a controller that answers as another system. The run then fails with
// a diagnostic carrying the Machine, what was refused and the remedy, pointing
// at the retained output for the identities themselves, which are what a
// controller reported. A run with no pin can name no refusal at all.
func TestAPinnedRunRefusesAnotherSystemNamingTheMachineAndTheRemedy(t *testing.T) {
	want := []diagnostics.Diagnostic{{
		Severity: "error", Code: "power.identity-changed", Certainty: diagnostics.CertaintyNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Message: "the management controller at https://bmc.example.test/redfish/v1/Systems/1 answers as another system " +
			"than the identity the apply this context holds proved, so no power request was sent",
		Object: &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: "Machine", Name: "metal"},
		Remediation: "correct spec.hardware.bmc.address on Machine/metal, or run bootwright destroy --context lab" +
			", then bootwright apply --context lab to prove its identity again, and " + lentRemediation + " for both identities",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}},
	}}
	proved := &pins{identity: machine.HardwareIdentity{UUID: "4C4C4544-0042-3510-8052-B4C04F4D4E31", Serial: "SN1"}, found: true}
	runner := &adapter{machine: "metal", power: "off"}
	if _, err := New(stateSource{}, evidenceSource{}, proved, &boundary{}, runner, nil, nil, nil, nil).WithStandings(&standingProbe{held: appliedStanding}).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if len(runner.seen.Refusals) != 2 || runner.seen.Refusals["controller-host"] == nil ||
		!reflect.DeepEqual(diagnostics.Of(runner.seen.Refusals["identity-mismatch"]), want) {
		t.Fatalf("refusals = %+v, want identity-mismatch as %+v", runner.seen.Refusals, want)
	}
	refusing := &adapter{machine: "metal", err: runner.seen.Refusals["identity-mismatch"]}
	result, err := New(stateSource{}, evidenceSource{}, proved, &boundary{}, refusing, nil, nil, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true})
	if !reflect.DeepEqual(diagnostics.Of(err), want) || result == nil || len(result.Machines) != 1 || len(result.Machines[0].Logs) != 1 {
		t.Fatalf("a refused run reported %+v, %v; want %+v and its output", result, diagnostics.Of(err), want)
	}
	unpinned := &adapter{machine: "metal", power: "off"}
	if _, err := New(stateSource{}, evidenceSource{}, &pins{}, &boundary{}, unpinned, nil, nil, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if _, named := unpinned.seen.Refusals["identity-mismatch"]; named {
		t.Fatalf("a run with no pin names refusals %+v", unpinned.seen.Refusals)
	}
}

// A controller that declares a trust bundle is driven through it: the request
// freezes it, the runtime binds it and the adapter receives it as its own
// file. One that declares none is reached through the system trust store, so
// nothing is bound or written for it.
func TestPowerCarriesTheControllerBundle(t *testing.T) {
	for name, bundle := range map[string]string{"declared": "metal-bmc-ca", "absent": ""} {
		t.Run(name, func(t *testing.T) {
			tls := map[string]api.Value{}
			if bundle != "" {
				tls["metal"] = m("trustBundleRef", bundle)
			}
			runtime, runner := &boundary{}, &adapter{machine: "metal", power: "off"}
			if _, err := New(stateSource{tls: tls}, evidenceSource{}, &pins{}, runtime, runner, nil, nil, nil, nil).
				Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true}); err != nil {
				t.Fatal(err)
			}
			var frozen Request
			if err := json.Unmarshal(runner.seen.Canonical, &frozen); err != nil {
				t.Fatal(err)
			}
			var files []lifecycle.MaterialFile
			for _, file := range runner.seen.Materials {
				if file.Name == "bmc-ca" || file.Variable == "controllerCA" {
					files = append(files, file)
				}
			}
			if frozen.Controller.TrustBundleRef != bundle {
				t.Fatalf("frozen bundle = %q, want %q", frozen.Controller.TrustBundleRef, bundle)
			}
			if bundle == "" {
				if len(files) != 0 || slices.ContainsFunc(runtime.requested, func(s string) bool { return strings.HasSuffix(s, "-ca") }) {
					t.Fatalf("a controller with no bundle carried %+v, bound %v", files, runtime.requested)
				}
				return
			}
			want := lifecycle.MaterialFile{Name: "bmc-ca", Part: secrets.CertificatePart, Secret: bundle, Variable: "controllerCA"}
			if len(files) != 1 || files[0] != want || !slices.Contains(runtime.requested, bundle) {
				t.Fatalf("bundle files = %+v, bound %v", files, runtime.requested)
			}
		})
	}
}

// A physical Machine the current apply never proved has no pin, so it is
// held to the full target proof instead: the adapter is sent its declared MAC
// set, in canonical form, and names a hardware mismatch.
func TestAnUnprovedMachineCarriesItsDeclaredMACSet(t *testing.T) {
	proved, runner := &pins{}, &adapter{machine: "metal", power: "off"}
	if _, err := New(stateSource{}, evidenceSource{}, proved, &boundary{}, runner, nil, nil, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"expectedMACsBase64": "NTI6NTQ6MDA6OWE6MWI6MDE="}
	maps.Copy(want, hostValues)
	if !maps.Equal(runner.seen.MaterialValues, want) || runner.seen.Refusals["hardware-mismatch"] == nil {
		t.Fatalf("material values = %v, refusals %v", runner.seen.MaterialValues, runner.seen.Refusals)
	}
	if !maps.Equal(runner.seen.MaterialValues, want) {
		t.Fatalf("material values = %v", runner.seen.MaterialValues)
	}
	for reason, cause := range map[string]string{
		"hardware-mismatch": "does not report exactly the hardware addresses Machine/metal declares in a complete inventory, so no power request was sent",
		"identity-unproved": "reports the hardware addresses Machine/metal declares but no system UUID or serial number a proof can carry, so no power request was sent",
	} {
		var failure *diagnostics.Failure
		if !errors.As(runner.seen.Refusals[reason], &failure) || !strings.HasSuffix(failure.Diagnostics[0].Message, cause) ||
			failure.Diagnostics[0].Remediation == "" {
			t.Fatalf("refusal %s = %v, want it to name %q", reason, runner.seen.Refusals[reason], cause)
		}
	}
	if !slices.Equal(proved.asked, [][2]string{{"lab", "metal"}}) {
		t.Fatalf("pins asked = %v", proved.asked)
	}
}

// A Machine whose controller its provider emulates answers only while the
// context owns its realization, so it is never held to a hardware pin.
func TestAnEmulatedMachineConsultsNoPin(t *testing.T) {
	proved := &pins{identity: machine.HardwareIdentity{UUID: "4C4C4544-0042-3510-8052-B4C04F4D4E31", Serial: "SN1"}, found: true}
	runner := &adapter{power: "off"}
	if _, err := New(stateSource{}, evidenceSource{}, proved, &boundary{}, runner, nil, nil, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if len(proved.asked) != 0 {
		t.Fatalf("an emulated Machine asked for a pin: %v", proved.asked)
	}
	if len(runner.seen.MaterialValues) != 0 {
		t.Fatalf("material values = %v", runner.seen.MaterialValues)
	}
	if !strings.Contains(string(runner.seen.Canonical), `"arm":"libvirt"`) {
		t.Fatalf("the frozen request carries no libvirt arm: %s", runner.seen.Canonical)
	}
}

// A pin that cannot be read refuses before the operator is asked anything and
// before any runtime or adapter is reached. Stopping asks for confirmation,
// so it is the verb that shows the order.
func TestAnUnreadableProofRefusesBeforeAnyPromptOrRun(t *testing.T) {
	unreadable := errors.New("the proof that pins Machine/metal cannot be read")
	proved, runtime, runner, confirmer := &pins{err: unreadable}, &boundary{}, &adapter{machine: "metal", power: "off"}, &answer{}
	_, err := New(stateSource{}, evidenceSource{}, proved, runtime, runner, nil, confirmer, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}})
	if !errors.Is(err, unreadable) {
		t.Fatalf("err = %v, want the pin's own refusal", err)
	}
	if !slices.Equal(proved.asked, [][2]string{{"lab", "metal"}}) {
		t.Fatalf("pins asked = %v", proved.asked)
	}
	if len(confirmer.asked) != 0 {
		t.Fatalf("an unreadable pin still asked %v", confirmer.asked)
	}
	if runtime.entered != 0 || runner.seen.Implementation != "" {
		t.Fatalf("an unreadable pin still reached the runtime %d times and the adapter with %q", runtime.entered, runner.seen.Implementation)
	}
}

// A reading drives nothing, so it holds no Machine to a pin, physical or not.
func TestAReadingConsultsNoPin(t *testing.T) {
	proved := &pins{identity: machine.HardwareIdentity{UUID: "4C4C4544-0042-3510-8052-B4C04F4D4E31"}, found: true}
	runner := &surveyor{reports: map[string]string{"guest": machine.PowerOn, "metal": machine.PowerOff}}
	readings, _, err := New(stateSource{}, evidenceSource{}, proved, &boundary{}, runner, nil, nil, nil, nil).
		Read(context.Background(), "lab", selected())
	if err != nil {
		t.Fatal(err)
	}
	if readings["metal"] != machine.PowerOff {
		t.Fatalf("readings = %+v", readings)
	}
	if len(proved.asked) != 0 {
		t.Fatalf("a reading asked for a pin: %v", proved.asked)
	}
	for _, run := range runner.runs {
		if run.MaterialValues != nil {
			t.Fatalf("a reading sent material values %v", run.MaterialValues)
		}
	}
}

func TestEvidenceIsAcceptedOnlyForTheExactFrozenRequest(t *testing.T) {
	request := Request{Identity: Identity{Object: "guest"}, Verb: Start}
	valid := Evidence{Machine: "guest", Postcondition: true, Power: machine.PowerOn, Request: "digest"}
	if _, err := validate(encode(t, valid), request, "digest"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		evidence Evidence
		digest   string
	}{
		{"another request", valid, "other"},
		{"another machine", Evidence{Machine: "host", Postcondition: true, Power: machine.PowerOn, Request: "digest"}, "digest"},
		{"no postcondition", Evidence{Machine: "guest", Power: machine.PowerOn, Request: "digest"}, "digest"},
		{"no reported state", Evidence{Machine: "guest", Postcondition: true, Request: "digest"}, "digest"},
		{"the wrong state", Evidence{Machine: "guest", Postcondition: true, Power: machine.PowerOff, Request: "digest"}, "digest"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := validate(encode(t, test.evidence), request, test.digest); err == nil {
				t.Fatal("unbound evidence was accepted")
			}
		})
	}
	if _, err := validate([]byte(`{"power":"on","unexpected":true}`), request, "digest"); err == nil {
		t.Fatal("evidence with an unknown field was accepted")
	}
	for _, closer := range []string{"}", "]"} {
		if _, err := validate([]byte(string(encode(t, valid))+closer), request, "digest"); err == nil {
			t.Errorf("evidence followed by %s was accepted", closer)
		}
	}
	if _, err := validate(nil, request, "digest"); err == nil {
		t.Fatal("absent evidence was accepted")
	}
}

func TestAnEjectFreezesItsVerbAndReportsTheMediaItProved(t *testing.T) {
	runner, confirmer := &adapter{power: "on", changed: true, media: [2]string{MediaNone, MediaPresent}}, &answer{}
	result, err := service(&boundary{}, runner, confirmer).EjectMedia(context.Background(),
		PowerRequest{ContextName: "lab", Names: []string{"guest"}, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	var frozen Request
	if err := json.Unmarshal(runner.seen.Canonical, &frozen); err != nil {
		t.Fatal(err)
	}
	if frozen.Verb != EjectMedia || frozen.Force {
		t.Fatalf("frozen verb = %q, force = %t", frozen.Verb, frozen.Force)
	}
	if runner.seen.Repeat != "bootwright machine media eject --context lab --name guest" {
		t.Fatalf("repeat = %q", runner.seen.Repeat)
	}
	row := result.Machines[0]
	if result.Verb != EjectMedia || row.Media != MediaNone || row.PreviousMedia != MediaPresent || !row.Changed || row.Power != machine.PowerOn {
		t.Fatalf("result = %+v", result)
	}
	if len(confirmer.asked) != 1 || confirmer.asked[0] != "eject-media machine guest in lab" {
		t.Fatalf("confirmation = %+v", confirmer.asked)
	}
}

// An eject is one progress step too: the role's media groups are its
// sub-steps, in the operator's words, and it settles with the media it proved
// rather than the power it left alone. A device not proved empty settles
// unproved, with nothing reported as its media.
func TestAnEjectReportsOneStepWithTheRolesMediaGroups(t *testing.T) {
	groups := [][2]string{{"read-media", "running"}, {"read-media", "ok"}, {"eject-media", "running"}, {"eject-media", "ok"}}
	step := func(group, detail, status string) lifecycle.ProgressEvent {
		return lifecycle.ProgressEvent{Block: "power", Description: "Eject the media of Machine/guest", Group: group, Detail: detail,
			Status: status, Position: 1, Total: 1}
	}
	for _, test := range []struct {
		name   string
		runner Runner
		want   []lifecycle.ProgressEvent
	}{
		{"an eject that released media", &adapter{power: "on", changed: true, media: [2]string{MediaNone, MediaPresent}, groups: groups}, []lifecycle.ProgressEvent{
			step("", "", "running"),
			step("read-media", "read the presented media", "running"),
			step("read-media", "read the presented media", "ok"),
			step("eject-media", "eject the presented media", "running"),
			step("eject-media", "eject the presented media", "ok"),
			step("", "media none", "changed"),
		}},
		{"an eject of a device already empty", &adapter{power: "off", media: [2]string{MediaNone, MediaNone}, groups: groups}, []lifecycle.ProgressEvent{
			step("", "", "running"),
			step("read-media", "read the presented media", "running"),
			step("read-media", "read the presented media", "ok"),
			step("eject-media", "eject the presented media", "running"),
			step("eject-media", "eject the presented media", "ok"),
			step("", "media none", "unchanged"),
		}},
		{"an eject that left the device presenting", &adapter{power: "on", media: [2]string{MediaPresent, MediaPresent}}, []lifecycle.ProgressEvent{
			step("", "", "running"),
			step("", "", "unknown"),
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			reporter := &announced{}
			_, _ = New(stateSource{}, evidenceSource{}, &pins{}, &boundary{}, test.runner, nil, nil, reporter, nil).
				EjectMedia(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, SkipConfirmation: true})
			if len(reporter.order) == 0 || reporter.order[0] != "logs" || slices.Contains(reporter.order[1:], "logs") {
				t.Fatalf("reported in the order %v, want the log location first", reporter.order)
			}
			if !reflect.DeepEqual(reporter.events, test.want) {
				t.Fatalf("progress =\n%+v\nwant\n%+v", reporter.events, test.want)
			}
		})
	}
}

func TestEjectEvidenceIsAcceptedOnlyForADeviceReadBackEmpty(t *testing.T) {
	request := Request{Identity: Identity{Context: "lab", Object: "guest"}, Verb: EjectMedia}
	for _, power := range []string{machine.PowerOn, machine.PowerOff} {
		for _, previous := range []string{MediaNone, MediaPresent, MediaUnknown} {
			valid := Evidence{Machine: "guest", Postcondition: true, Power: power, Media: MediaNone, PreviousMedia: previous, Request: "digest"}
			if _, err := validate(encode(t, valid), request, "digest"); err != nil {
				t.Fatalf("%s/%s: %v", power, previous, err)
			}
		}
	}
	for _, test := range []struct {
		name     string
		evidence Evidence
		code     string
	}{
		{"still presenting", Evidence{Machine: "guest", Postcondition: true, Power: machine.PowerOn, Media: MediaPresent, PreviousMedia: MediaPresent, Request: "digest"}, "power.unproved"},
		{"unproved", Evidence{Machine: "guest", Postcondition: true, Power: machine.PowerOn, Media: MediaUnknown, PreviousMedia: MediaPresent, Request: "digest"}, "power.unproved"},
		{"no media read", Evidence{Machine: "guest", Postcondition: true, Power: machine.PowerOn, Request: "digest"}, "power.evidence-mismatch"},
		{"another value", Evidence{Machine: "guest", Postcondition: true, Power: machine.PowerOn, Media: "own", PreviousMedia: MediaPresent, Request: "digest"}, "power.unproved"},
		{"no postcondition", Evidence{Machine: "guest", Power: machine.PowerOn, Media: MediaNone, PreviousMedia: MediaPresent, Request: "digest"}, "power.unproved"},
		{"no power", Evidence{Machine: "guest", Postcondition: true, Media: MediaNone, PreviousMedia: MediaPresent, Request: "digest"}, "power.unproved"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := validate(encode(t, test.evidence), request, "digest")
			if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != test.code {
				t.Fatalf("diagnostics = %+v, want %s", reported, test.code)
			}
		})
	}
	stop := Request{Identity: Identity{Object: "guest"}, Verb: Stop}
	if _, err := validate(encode(t, Evidence{Machine: "guest", Postcondition: true, Power: machine.PowerOff, Media: MediaNone, Request: "digest"}), stop, "digest"); err == nil {
		t.Fatal("a power verb accepted evidence reporting media")
	}
}

func encode(t *testing.T, evidence Evidence) []byte {
	t.Helper()
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A power command never reaches the host that runs Bootwright: one naming the
// Environment's controller Machine refuses before anything is read, asked or
// run, whatever --force and --yes say.
func TestAPowerCommandRefusesTheControllerMachine(t *testing.T) {
	proved, runtime, runner, confirmer := &pins{}, &boundary{}, &adapter{power: "off"}, &answer{}
	_, err := New(stateSource{}, evidenceSource{}, proved, runtime, runner, nil, confirmer, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"controller"}, Force: true, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "machine.power" || reported[0].Object == nil || reported[0].Object.Name != "controller" ||
		!strings.Contains(reported[0].Message, "the Environment's controller Machine") {
		t.Fatalf("refusal = %+v", reported)
	}
	if runtime.entered != 0 || len(proved.asked) != 0 || len(confirmer.asked) != 0 || runner.seen.Implementation != "" {
		t.Fatalf("the controller Machine still lent %d, read pins %v, asked %v, ran %q", runtime.entered, proved.asked, confirmer.asked, runner.seen.Implementation)
	}
}

// A physical run carries the controller host's own identity and names the
// refusal its adapter gives when the management controller answers with it,
// so the diagnostic names the Machine and the remedy, never the host's values.
func TestAPhysicalRunRefusesTheControllerHostsOwnIdentity(t *testing.T) {
	runner := &adapter{machine: "metal", power: "off"}
	if _, err := New(stateSource{}, evidenceSource{}, &pins{}, &boundary{}, runner, nil, nil, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	for key, value := range hostValues {
		if runner.seen.MaterialValues[key] != value {
			t.Fatalf("material values = %v", runner.seen.MaterialValues)
		}
	}
	refusal := runner.seen.Refusals["controller-host"]
	reported := diagnostics.Of(refusal)
	if len(reported) != 1 || reported[0].Code != "machine.power" || reported[0].Object.Name != "metal" ||
		!strings.Contains(reported[0].Message, "the host that runs Bootwright") || strings.Contains(reported[0].Message, testHost.UUID) {
		t.Fatalf("refusal = %+v", reported)
	}
	refusing := &adapter{machine: "metal", err: refusal}
	if _, err := New(stateSource{}, evidenceSource{}, &pins{}, &boundary{}, refusing, nil, nil, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true}); !reflect.DeepEqual(diagnostics.Of(err), reported) {
		t.Fatalf("a refused run reported %+v", diagnostics.Of(err))
	}
	emulated := &adapter{power: "off"}
	if _, err := New(stateSource{}, evidenceSource{}, &pins{}, &boundary{}, emulated, nil, nil, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"guest"}, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if len(emulated.seen.Refusals) != 0 {
		t.Fatalf("an emulated run names %v", emulated.seen.Refusals)
	}
}

// A controller host whose own identity cannot be read cannot show that a
// physical request does not reach it, so the command refuses before any run.
func TestAnUnreadableControllerHostIdentityRefusesAPhysicalRun(t *testing.T) {
	for name, proved := range map[string]*pins{
		"unreadable": {hostErr: errors.New("product_uuid: permission denied")},
		"empty":      {host: &HostIdentity{}},
	} {
		t.Run(name, func(t *testing.T) {
			runtime, runner := &boundary{}, &adapter{machine: "metal", power: "off"}
			_, err := New(stateSource{}, evidenceSource{}, proved, runtime, runner, nil, nil, nil, nil).
				Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true})
			if code(t, err) != "machine.power" || runtime.entered != 0 {
				t.Fatalf("refusal = %+v, lent %d", diagnostics.Of(err), runtime.entered)
			}
		})
	}
}

// A physical Machine with no pin is held to the full target proof, and one
// that declares no MAC address has nothing to be proved by, so it refuses
// before any run rather than compare with nothing.
func TestAnUnpinnedPhysicalMachineDeclaringNoMACRefuses(t *testing.T) {
	objects := catalogWithoutMACs("metal")
	runtime, runner := &boundary{}, &adapter{machine: "metal", power: "off"}
	_, err := New(objects, evidenceSource{}, &pins{}, runtime, runner, nil, nil, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "machine.power" || !strings.Contains(reported[0].Message, "declares no MAC address") ||
		reported[0].Remediation != "declare spec.hardware.nics[].macAddress on Machine/metal, or bootwright apply --context lab realizes Machine/metal and proves its identity again" || runtime.entered != 0 {
		t.Fatalf("refusal = %+v, lent %d", reported, runtime.entered)
	}
	pinned := &pins{identity: machine.HardwareIdentity{UUID: "4C4C4544-0042-3510-8052-B4C04F4D4E31"}, found: true}
	if _, err := New(objects, evidenceSource{}, pinned, &boundary{}, &adapter{machine: "metal", power: "off"}, nil, nil, nil, nil).
		Stop(context.Background(), PowerRequest{ContextName: "lab", Names: []string{"metal"}, SkipConfirmation: true}); err != nil {
		t.Fatalf("a pinned Machine declaring no MAC was refused: %v", err)
	}
}

// stripped answers with the fixture less the MAC addresses of a Machine.
type stripped struct{ catalog api.Catalog }

func (s stripped) RenderEffective(context.Context, compilation.EffectiveRequest) (*compilation.EffectiveResult, error) {
	return &compilation.EffectiveResult{Effective: s.catalog}, nil
}

func catalogWithoutMACs(name string) stripped {
	objects := catalog().Objects()
	for index, candidate := range objects {
		if candidate.Kind() == api.Machine && candidate.Name() == name {
			objects[index] = candidate.WithSpec(candidate.Spec().WithPath(list(m("name", "eno1")), "hardware", "nics"))
		}
	}
	return stripped{catalog: api.NewCatalog(objects)}
}
