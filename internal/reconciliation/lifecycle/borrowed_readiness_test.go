package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

const borrowingImplementation = "os-package-tree-v1"

type servingDouble struct{ *testCapability }

func (c servingDouble) Contract() capability.Contract {
	return capability.Contract{Role: capability.RunsOnHost, EntryPower: capability.EntryRunning, ServesDependants: true, Outputs: c.testCapability.Contract().Outputs}
}

type borrowingDouble struct{ *testCapability }

func (borrowingDouble) Plan(context.Context, PlanInput) (CapabilityPlan, error) {
	return CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}, nil
}

type servingResolver struct{ serving, borrowing Capability }

func (servingResolver) Agree() error { return nil }

func (servingResolver) Bindings() []CapabilityBinding {
	return []CapabilityBinding{
		{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"},
		{Kind: "ArtifactServer", Implementation: borrowingImplementation},
	}
}

func (r servingResolver) Resolve(kind, implementation string) (Capability, bool) {
	switch {
	case kind != "ArtifactServer":
		return nil, false
	case implementation == borrowingImplementation:
		return r.borrowing, true
	case implementation == "artifact-server-nginx-v1":
		return r.serving, true
	}
	return nil, false
}

// servingHarness plans one served artifact server and borrowers that depend
// on it; only the server's binding declares it serves dependants.
func servingHarness(t *testing.T, borrowers int) *harness {
	t.Helper()
	definitions := []reconciliation.BlockDefinition{definition("server")}
	for index := range borrowers {
		borrower := dependent("install-"+strconv.Itoa(index), "server")
		borrower.Implementation = borrowingImplementation
		definitions = append(definitions, borrower)
	}
	h := newPlannedHarness(t, definitions)
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = servingResolver{serving: servingDouble{h.capability}, borrowing: borrowingDouble{h.capability}}
	})
	return h
}

func observedServer(h *harness) int {
	h.capability.mutex.Lock()
	defer h.capability.mutex.Unlock()
	return occurrences(h.capability.calls, "observe:server")
}

func TestADoneServingStepThatStoppedRefusesItsDependentBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := servingHarness(t, 1)
	h.capability.outcomeFor = map[string]Result{"install-0": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := apply(h); err == nil {
		t.Fatal("an apply whose borrowing step failed completed")
	}
	run := unsettledRun(t, h)
	server, err := run.store.Block(ctx, run.operation.ID, "server")
	if err != nil || server.State != reconciliation.BlockDone {
		t.Fatalf("the server reads %+v, %v", server, err)
	}
	resetCalls(h, reconciliation.EffectPartial)
	result, err := apply(h)
	reported := diagnostics.Of(err)
	if firstCode(err) != "apply.serving-unready" || result == nil {
		t.Fatalf("a continuation over a server that stopped = %+v, %+v", result, reported)
	}
	if !strings.Contains(reported[0].Message, "ArtifactServer/server") || !strings.Contains(reported[0].Message, "install-0") || !strings.Contains(reported[0].Message, "partial") ||
		!strings.Contains(reported[0].Remediation, "repair ArtifactServer/server") || !strings.Contains(reported[0].Remediation, "apply --context "+testContextName) {
		t.Fatalf("the refusal names %+v", reported[0])
	}
	h.capability.mutex.Lock()
	calls := append([]string(nil), h.capability.calls...)
	h.capability.mutex.Unlock()
	if strings.Join(calls, " ") != "observe:server" {
		t.Fatalf("the continuation ran %v, want the server's observation alone", calls)
	}
	requireUnstarted(t, run, "install-0", reconciliation.BlockFailed, 1)
	after, err := run.store.Block(ctx, run.operation.ID, "server")
	if err != nil || after != server {
		t.Fatalf("the re-proof moved the server's record to %+v, %v", after, err)
	}
	if _, found, err := storeIn(run).LastResolution(ctx, run.operation.ID, "server", server.Attempts); err != nil || found {
		t.Fatalf("the re-proof recorded a resolution of the server: %t, %v", found, err)
	}
}

func TestBorrowingRefusesInvalidServingEvidence(t *testing.T) {
	t.Parallel()
	h := servingHarness(t, 1)
	h.capability.outcomeFor = map[string]Result{"install-0": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := apply(h); err == nil {
		t.Fatal("an apply whose borrowing step failed completed")
	}
	run := unsettledRun(t, h)
	resetCalls(h, reconciliation.EffectCompleted)
	h.capability.rejects = func(block reconciliation.Block, _ reconciliation.Verb, _ json.RawMessage) error {
		if block.ID == "server" {
			return errors.New("invalid test evidence")
		}
		return nil
	}
	if _, err := apply(h); firstCode(err) != applyServingUnready.Code {
		t.Fatalf("continuing with invalid serving evidence returned %v", diagnostics.Of(err))
	}
	requireUnstarted(t, run, "install-0", reconciliation.BlockFailed, 1)
}

func TestOneReadinessRunPerServingBlockPerInvocation(t *testing.T) {
	t.Parallel()
	h := servingHarness(t, 14)
	h.capability.outcomeFor = map[string]Result{"install-0": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := apply(h); err == nil {
		t.Fatal("an apply whose borrowing step failed completed")
	}
	resetCalls(h, reconciliation.EffectCompleted)
	h.capability.mutex.Lock()
	for range 13 {
		h.capability.observations = append(h.capability.observations, Observation{Effect: reconciliation.EffectCompleted})
	}
	h.capability.mutex.Unlock()
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 4 })
	if result, err := apply(h); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the continuation = %+v, %+v", result, diagnostics.Of(err))
	}
	if got := observedServer(h); got != 1 {
		t.Fatalf("the continuation re-proved the server %d times, want once", got)
	}
}

func TestAServingStepDoneInThisInvocationIsNotReproved(t *testing.T) {
	t.Parallel()
	h := servingHarness(t, 2)
	if result, err := apply(h); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the apply = %+v, %+v", result, diagnostics.Of(err))
	}
	if got := observedServer(h); got != 0 {
		t.Fatalf("a fresh apply re-proved the server it completed %d times", got)
	}
}

func TestADestroyAndAResolutionRunNoReadinessReproof(t *testing.T) {
	t.Parallel()
	h := servingHarness(t, 1)
	h.capability.outcomeFor = map[string]Result{"install-0": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("an apply whose borrowing step was left unknown completed")
	}
	resetCalls(h, reconciliation.EffectCompleted)
	if result, err := apply(h); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the observing continuation = %+v, %+v", result, diagnostics.Of(err))
	}
	if got := observedServer(h); got != 0 {
		t.Fatalf("a continuation that only observed its borrowing step re-proved the server %d times", got)
	}
	resetCalls(h, reconciliation.EffectPartial)
	if err := destroyWith(h); err != nil {
		t.Fatalf("the destroy = %+v", diagnostics.Of(err))
	}
	if got := observedServer(h); got != 0 {
		t.Fatalf("a destroy re-proved the server %d times", got)
	}
}

type armedProgress func(ProgressEvent)

func (p armedProgress) ReportProgress(_ context.Context, event ProgressEvent) { p(event) }

func (armedProgress) ReportLogLocation(context.Context, LogLocation) {}

// stoppedServer leaves an apply whose server is done and whose borrower
// failed, so its continuation re-proves the server first.
func stoppedServer(t *testing.T) (*harness, invocation) {
	t.Helper()
	h := servingHarness(t, 1)
	h.capability.outcomeFor = map[string]Result{"install-0": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := apply(h); err == nil {
		t.Fatal("an apply whose borrowing step failed completed")
	}
	resetCalls(h, reconciliation.EffectCompleted)
	return h, unsettledRun(t, h)
}

func TestAReproofThatCannotReadReturnsItsOwnCause(t *testing.T) {
	t.Parallel()
	t.Run("an unreadable record", func(t *testing.T) {
		t.Parallel()
		h, run := stoppedServer(t)
		attempt, _ := reconciliation.FormatNumber(1)
		read := "read " + path.Join(run.operation.ID, "blocks", "server", "attempt-"+attempt+".json")
		h.reconfigure(func(c *TestConfig) {
			c.Options.Progress = armedProgress(func(event ProgressEvent) {
				if event.Block == "readiness-server" && event.Status == "running" {
					h.workspace.area.mutex.Lock()
					h.workspace.area.fail[read] = &os.PathError{Op: "read", Path: "/var/lib/private-path", Err: syscall.EIO}
					h.workspace.area.mutex.Unlock()
				}
			})
		})
		_, err := apply(h)
		h.workspace.area.mutex.Lock()
		delete(h.workspace.area.fail, read)
		h.workspace.area.mutex.Unlock()
		if code := firstCode(err); code != "engine.start-unrecorded" {
			t.Fatalf("a re-proof over an unreadable record = %+v (%v)", diagnostics.Of(err), err)
		}
		requireUnstarted(t, run, "install-0", reconciliation.BlockFailed, 1)
	})
	t.Run("a cancelled invocation", func(t *testing.T) {
		t.Parallel()
		h, run := stoppedServer(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h.reconfigure(func(c *TestConfig) {
			c.Options.Progress = armedProgress(func(event ProgressEvent) {
				if event.Block == "readiness-server" && event.Status == "running" {
					cancel()
				}
			})
		})
		_, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
		if code := firstCode(err); code != "apply.incomplete" {
			t.Fatalf("a cancelled re-proof = %+v (%v)", diagnostics.Of(err), err)
		}
		requireUnstarted(t, run, "install-0", reconciliation.BlockFailed, 1)
	})
}

type servingAddons struct{ *addonCapability }

func (c servingAddons) Contract() capability.Contract {
	return capability.Contract{Role: capability.RunsOnHost, EntryPower: capability.EntryRunning, ServesDependants: true, Outputs: c.addonCapability.Contract().Outputs}
}

// observedMaterial records what each observation was lent while it ran.
type observedMaterial struct {
	servingAddons
	lent       []map[string]secrets.Material
	executions []Execution
}

func (c *observedMaterial) Observe(ctx context.Context, execution Execution) (Observation, error) {
	c.lent = append(c.lent, maps.Clone(execution.Material))
	c.executions = append(c.executions, execution)
	return c.servingAddons.Observe(ctx, execution)
}

// servedLineage applies a root whose server producer-a serves dependants and
// publishes an added instance whose prerequisite is that lineage server, so
// the additive apply re-proves it from the root's own binding, which also
// holds the Secret of another root step that the server never reads.
func servedLineage(t *testing.T) (*additiveFixture, *observedMaterial, operationstore.Operation) {
	t.Helper()
	f := newAdditiveFixture(t)
	other := definition("other")
	other.Request = json.RawMessage(`{"name":"other","tokenRef":"other-secret"}`)
	f.harness.capability.definitions = append(f.harness.capability.definitions, other)
	f.harness.capability.secrets = append(f.harness.capability.secrets, "other-secret")
	f.binder.material["other-secret"] = secrets.NewMaterial(nil)
	served := &observedMaterial{servingAddons: servingAddons{f.capability}}
	f.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: served} })
	f.binder.versions = map[string]string{"artifact-server-tls": "tls-1", "other-secret": "other-1", addonSecret: "addon-1"}
	root := f.root(t)
	if len(served.executions) != 0 {
		t.Fatalf("the root apply re-proved %v", served.executions[0].Block.ID)
	}
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	return f, served, root
}

func TestAPredecessorServingStepIsReprovedWithItsOwnBinding(t *testing.T) {
	t.Parallel()
	f, served, root := servedLineage(t)
	f.capability.mutex.Lock()
	f.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
	f.capability.mutex.Unlock()
	if result, err := apply(f.harness); err != nil || result.Receipt.State != "done" {
		t.Fatalf("the additive apply = %+v (%v)", result, diagnostics.Of(err))
	}
	if len(served.executions) != 1 {
		t.Fatalf("the additive apply observed %d times, want the server's re-proof alone", len(served.executions))
	}
	execution := served.executions[0]
	if execution.Block.ID != "producer-a" || execution.ApplyOperation != root.ID {
		t.Fatalf("the re-proof observed %s of apply %s, want producer-a of the root %s", execution.Block.ID, execution.ApplyOperation, root.ID)
	}
	if got := slices.Sorted(maps.Keys(served.lent[0])); !slices.Equal(got, []string{"artifact-server-tls"}) {
		t.Fatalf("the re-proof was lent %v, want only the server's own Secret", got)
	}
	if len(execution.Material) != 0 {
		t.Fatalf("the re-proof's lent material outlived it: %v", slices.Sorted(maps.Keys(execution.Material)))
	}
	if !slices.Contains(f.capability.applies, "addon-nmstate") {
		t.Fatalf("the added instance never started after a ready re-proof: %v", f.capability.applies)
	}
}

func TestAReproofWhoseBindingIsGoneKeepsTheSecretRemedy(t *testing.T) {
	t.Parallel()
	f, served, root := servedLineage(t)
	f.binder.lost = append(f.binder.lost, root.Bindings...)
	ran := len(f.capability.applies)
	_, err := apply(f.harness)
	if code := firstCode(err); !strings.HasPrefix(code, "secret.") {
		t.Fatalf("a re-proof whose binding is gone = %+v, want the secret store's own stop", diagnostics.Of(err))
	}
	if len(served.executions) != 0 || len(f.capability.applies) != ran {
		t.Fatalf("a re-proof without its binding observed %d times and ran %v", len(served.executions), f.capability.applies[ran:])
	}
}

func TestAServingRefusalRepeatsTheInvocationsSelection(t *testing.T) {
	t.Parallel()
	h, run := stoppedServer(t)
	resetCalls(h, reconciliation.EffectPartial)
	stage := string(reconciliation.StageInfrastructureServices)
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Stages: []string{stage}})
	reported := diagnostics.Of(err)
	if firstCode(err) != "apply.serving-unready" || !strings.Contains(reported[0].Remediation, "apply --context "+testContextName+" --stage "+stage) {
		t.Fatalf("a staged continuation over a server that stopped = %+v", reported)
	}
	requireUnstarted(t, run, "install-0", reconciliation.BlockFailed, 1)
}

// The scheduler admits a start from the states it holds; the start guard reads
// the records again. A dependency whose record moves after the scheduler
// admitted its dependant, here while the dependant's re-proof runs, is refused
// by the guard inside the scheduled run, and nothing starts.
func TestTheStartGuardRefusesADependencyThatMovedUnderTheScheduler(t *testing.T) {
	t.Parallel()
	h, run := stoppedServer(t)
	state := path.Join(run.operation.ID, "blocks", "server", "state.json")
	moved := false
	h.capability.observeHold = func(id string) {
		if id != "server" {
			return
		}
		h.workspace.area.mutex.Lock()
		defer h.workspace.area.mutex.Unlock()
		done := []byte(`"` + string(reconciliation.BlockDone) + `"`)
		moved = bytes.Count(h.workspace.area.files[state], done) == 1
		h.workspace.area.files[state] = bytes.Replace(h.workspace.area.files[state], done, []byte(`"`+string(reconciliation.BlockFailed)+`"`), 1)
	}
	applied := len(h.capability.applies)
	_, err := apply(h)
	if !moved {
		t.Fatal("the server's record never moved under the scheduler")
	}
	var refused *diagnostics.Diagnostic
	for _, reported := range diagnostics.Of(err) {
		if reported.Code == "engine.dependency-unsettled" {
			refused = &reported
		}
	}
	if refused == nil || !strings.Contains(refused.Message, "frozen dependency server is failed") {
		t.Fatalf("a start over a dependency that moved = %+v", diagnostics.Of(err))
	}
	if len(h.capability.applies) != applied {
		t.Fatalf("the refused start ran %v", h.capability.applies[applied:])
	}
	requireUnstarted(t, run, "install-0", reconciliation.BlockFailed, 1)
}

func TestTheStartGuardRefusesAPrerequisiteThatMovedDuringItsReproof(t *testing.T) {
	t.Parallel()
	f, _, root := servedLineage(t)
	state := path.Join(root.ID, "blocks", "producer-a", "state.json")
	moved := false
	f.capability.observeHold = func(id string) {
		if id != "producer-a" {
			return
		}
		f.workspace.area.mutex.Lock()
		defer f.workspace.area.mutex.Unlock()
		done := []byte(`"done"`)
		moved = bytes.Count(f.workspace.area.files[state], done) == 1
		f.workspace.area.files[state] = bytes.Replace(f.workspace.area.files[state], done, []byte(`"failed"`), 1)
	}
	f.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
	applied := len(f.capability.applies)
	_, err := apply(f.harness)
	if !moved {
		t.Fatal("the prerequisite's record never moved during re-proof")
	}
	want := "frozen prerequisite producer-a of apply " + root.ID + " is failed"
	if !slices.ContainsFunc(diagnostics.Of(err), func(d diagnostics.Diagnostic) bool {
		return d.Code == "engine.dependency-unsettled" && strings.Contains(d.Message, want)
	}) {
		t.Fatalf("a start over a prerequisite that moved = %+v", diagnostics.Of(err))
	}
	if len(f.capability.applies) != applied {
		t.Fatalf("the refused start ran %v", f.capability.applies[applied:])
	}
	requireUnstarted(t, unsettledRun(t, f.harness), "addon-nmstate", reconciliation.BlockPending, 0)
}

func TestARefusedServingReproofPublishesNoProvedClaim(t *testing.T) {
	t.Parallel()
	h, run := stoppedServer(t)
	h.capability.claims = map[string][]string{"server": {"synthetic-proved-reservation"}}
	resetCalls(h, reconciliation.EffectPartial)
	if _, err := apply(h); firstCode(err) != "apply.serving-unready" {
		t.Fatalf("the continuation reported %+v", diagnostics.Of(err))
	}
	if len(h.workspace.reservations) != 0 {
		t.Fatalf("the refused consumer published %+v", h.workspace.reservations)
	}
	requireUnstarted(t, run, "install-0", reconciliation.BlockFailed, 1)
}

type servingDiagnostic struct {
	Capability
	reason string
}

func (c servingDiagnostic) Unresolved(reconciliation.Verb, reconciliation.Block, json.RawMessage, []OwnedBlock) (Unresolved, bool) {
	return Unresolved{Reason: c.reason}, true
}

func TestServingDiagnosticsOnlyReportSafeDetails(t *testing.T) {
	t.Parallel()
	const value = "synthetic-readiness-material"
	lent := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(value)})
	defer lent.Clear()
	execution := Execution{Material: map[string]secrets.Material{"fixture": lent}}
	basic := Observation{Effect: reconciliation.EffectUnknown}
	for _, tc := range []struct {
		name     string
		observed Observation
		err      error
		hook     string
		want     string
	}{
		{name: "observer error", observed: basic, err: errors.New(value), want: "unknown"},
		{name: "unknown cause", observed: Observation{Effect: reconciliation.EffectUnknown, Unknown: &UnknownCause{Kind: UnknownForeign, Detail: value}}, want: "unknown"},
		{name: "hook reason", observed: basic, hook: value, want: "unknown"},
		{name: "safe detail", observed: basic, hook: "the response was incomplete", want: "unknown (the response was incomplete)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reading, err := reportedServing(servingDiagnostic{reason: tc.hook}, execution, tc.observed, tc.err, false)
			if err != nil || reading.ready || reading.read != tc.want {
				t.Fatalf("reported availability = %+v (%v), want %q", reading, err, tc.want)
			}
		})
	}
}

type servingProducedObservation struct{ borrowedObservationCapability }

func (c servingProducedObservation) Contract() capability.Contract {
	return capability.Contract{ServesDependants: true, Outputs: c.lendingCapability.Contract().Outputs}
}

func TestServingReadinessKeepsProducedInputOutOfItsRefusal(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{
		definition("producer-a"), dependent("server", "producer-a"), dependent("install-0", "server"),
	})
	const value = "synthetic-produced-readiness-material"
	capability := servingProducedObservation{borrowedObservationCapability{
		lendingCapability: &lendingCapability{
			testCapability: h.capability,
			references: map[string][]ProducedInput{
				"server": {{Kind: "ArtifactServer", Object: "producer-a", Output: "access"}},
			},
		},
		effect: reconciliation.EffectPartial,
	}}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: capability} })
	h.capability.outcomeFor = map[string]Result{
		"producer-a": {Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`), Produced: []Produced{{
			Name: "access", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(value)}),
		}}},
		"install-0": {Outcome: reconciliation.OutcomeFailed},
	}
	if _, err := apply(h); err == nil {
		t.Fatal("the first apply completed")
	}
	run := unsettledRun(t, h)
	_, err := apply(h)
	reported := diagnostics.Of(err)
	if firstCode(err) != "apply.serving-unready" || !strings.Contains(reported[0].Message, "observation read partial") {
		t.Fatalf("the continuation reported %+v", reported)
	}
	if strings.Contains(reported[0].Message, value) {
		t.Fatal("the readiness refusal published its produced input")
	}
	requireUnstarted(t, run, "install-0", reconciliation.BlockFailed, 1)
}
