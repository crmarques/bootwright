package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/desiredstate/yamlstream"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func TestUpdatePolicyReportsUnsupportedChangesPastTheDisplayLimit(t *testing.T) {
	t.Parallel()
	f := newDiffHarness(t, "alpha")
	before, after := servers("v1", "alpha"), servers("v1", "alpha")
	for i := range 33 {
		name := fmt.Sprintf("network-%02d", i)
		base := api.MapValue(api.FieldValue{Name: "description", Value: api.StringValue("before")})
		changed := base.With("description", api.StringValue("after"))
		if i == 32 {
			changed = changed.With("mtu", api.IntegerValue("9000"))
		}
		before = append(before, api.NewObject(api.Network, name, api.Value{}, base))
		after = append(after, api.NewObject(api.Network, name, api.Value{}, changed))
	}
	f.compiler.states[digestOf(f.workspace.inputs)] = diffState(before...)
	f.apply(t)
	candidate := diffSources("candidate input")
	candidate.Files = append(candidate.Files, desiredstate.NewSourceFile("/synthetic/unselected.yaml", []byte("additional input")))
	f.compiler.states[digestOf(candidate)] = diffState(after...)
	f.update("rev-55555555555555555555555555555555", candidate)

	host, binder := &countingHost{HostIdentity: f.service.host}, &countingBinder{SecretBinder: f.service.binder}
	f.reconfigure(func(c *TestConfig) { c.Host, c.Binder = host, binder })
	writes := countWrites(f.harness)
	result, err := f.service.Diff(context.Background(), DiffRequest{ContextName: "lab", UpdatePolicy: true})
	if err != nil {
		t.Fatal(err)
	}
	policy := result.UpdatePolicy
	if policy == nil || policy.Verdict != "blocked" || !slices.Contains(policy.Reasons, "unsupported-change") {
		t.Fatalf("policy = %+v", policy)
	}
	if len(policy.Changes) != 68 || policy.Changes[33].Rule != "" ||
		!slices.Equal(policy.Changes[33].Path, []string{"spec", "mtu"}) {
		t.Fatalf("expected the first unsupported field after 33 replacements, got %+v", policy.Changes)
	}
	assertNothingWritten(t, f.harness, writes)
	if host.asked != 0 || binder.reopened != 0 {
		t.Fatalf("policy asked the host %d times and reopened %d bindings", host.asked, binder.reopened)
	}
}

func TestHistoryIncludesFailedAttemptBeforeSuccessfulRetry(t *testing.T) {
	t.Parallel()
	f := newDiffHarness(t, "alpha")
	ctx := context.Background()
	f.capability.errorFor = map[string]error{"alpha": errors.New("failed fixture effect")}
	if _, err := f.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("the first apply unexpectedly succeeded")
	}
	f.capability.errorFor = nil
	applyID := f.apply(t)
	destroyID := f.destroy(t)
	recreatedID := f.apply(t)
	writes := countWrites(f.harness)
	result, err := f.service.Status(ctx, StatusRequest{ContextName: "lab", History: true})
	if err != nil {
		t.Fatal(err)
	}
	if h := result.History; h == nil || h.Selected != testRevision || h.Current != recreatedID ||
		len(h.Operations) != 3 || h.Operations[0].ID != applyID || h.Operations[1].ID != destroyID ||
		h.Operations[2].ID != recreatedID || h.Operations[2].PreviousPublished != destroyID {
		t.Fatalf("history = %+v", h)
	}
	recordedRemoval := result.History.Operations[1]
	if recordedRemoval.Source != applyID || recordedRemoval.Build == "" || recordedRemoval.Stage != nil {
		t.Fatalf("recorded removal lost its source or build: %+v", recordedRemoval)
	}
	invocations := result.History.Invocations
	if len(invocations) != 3 || invocations[0].Receipt.Outcome != operationstore.InvocationFailed ||
		invocations[1].Receipt.Outcome != operationstore.InvocationSucceeded ||
		invocations[2].Receipt.Outcome != operationstore.InvocationSucceeded ||
		!slices.Equal(invocations[0].Operations, []string{applyID}) ||
		!slices.Equal(invocations[1].Operations, []string{applyID}) ||
		!slices.Equal(invocations[2].Operations, []string{recreatedID}) {
		t.Fatalf("invocations = %+v", invocations)
	}
	operation := result.History.Operations[0]
	attempts := operation.Blocks[0].Attempts
	if operation.State != reconciliation.OperationDone || len(attempts) < 2 ||
		attempts[0].Outcome != reconciliation.OutcomeFailed || attempts[0].ApplyInvocation != 1 ||
		attempts[len(attempts)-1].Effect != reconciliation.EffectCompleted || attempts[len(attempts)-1].ApplyInvocation != 2 {
		t.Fatalf("recorded operation = %+v, attempts = %+v", operation, attempts)
	}
	assertNothingWritten(t, f.harness, writes)
	filtered, err := f.service.Status(ctx, StatusRequest{ContextName: "lab", History: true, HistoryFailed: true})
	if err != nil || !filtered.History.Filtered || len(filtered.History.Operations) != 1 ||
		filtered.History.Operations[0].ID != applyID || len(filtered.History.Invocations) != len(invocations) {
		t.Fatalf("failed history = %+v (%v)", filtered, err)
	}
	attempts = filtered.History.Operations[0].Blocks[0].Attempts
	if len(attempts) != 1 || attempts[0].Outcome != reconciliation.OutcomeFailed {
		t.Fatalf("filtered attempts = %+v", attempts)
	}
	operationOnly, err := f.service.Status(ctx, StatusRequest{ContextName: "lab", History: true, HistoryOperation: destroyID})
	if err != nil || len(operationOnly.History.Operations) != 1 || operationOnly.History.Operations[0].ID != destroyID {
		t.Fatalf("operation history = %+v (%v)", operationOnly, err)
	}
	missingID := "op-abababababababababababababababab"
	missing, err := f.service.Status(ctx, StatusRequest{ContextName: "lab", History: true, HistoryOperation: missingID})
	if err != nil || len(missing.History.Operations) != 0 || missing.History.MissingOperation != missingID ||
		!missing.History.LinksToRevision(testRevision) {
		t.Fatalf("missing operation history = %+v (%v)", missing, err)
	}
}

func TestUpdatePolicyDistinguishesMissingBaselineFromUnchangedInput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDiffHarness(t, "alpha")
	request := DiffRequest{ContextName: "lab", UpdatePolicy: true}
	before, err := f.service.Diff(ctx, request)
	if err != nil || before == nil || before.UpdatePolicy.Verdict != "blocked" ||
		!slices.Equal(before.UpdatePolicy.Reasons, []string{"baseline-unavailable"}) {
		t.Fatalf("without a baseline = %+v (%v)", before, err)
	}
	f.apply(t)
	after, err := f.service.Diff(ctx, request)
	if err != nil || after == nil || after.UpdatePolicy.Verdict != "unchanged" ||
		len(after.UpdatePolicy.Changes) != 0 || len(after.UpdatePolicy.Reasons) != 0 {
		t.Fatalf("with unchanged input = %+v (%v)", after, err)
	}
	f.publish("rev-55555555555555555555555555555555", "changed", diffState(servers("v2", "alpha")...))
	delete(f.workspace.revisions, testRevision)
	missing, err := f.service.Diff(ctx, request)
	if err != nil || missing == nil || missing.UpdatePolicy.Verdict != "blocked" ||
		!slices.Equal(missing.UpdatePolicy.Reasons, []string{"baseline-unavailable"}) {
		t.Fatalf("with an unavailable frozen revision = %+v (%v)", missing, err)
	}
}

func TestUpdatePolicyReportsChangedPlanAndBuildAlongsideTheFieldDelta(t *testing.T) {
	t.Parallel()
	f := newDiffHarness(t, "alpha")
	f.apply(t)
	f.capability.definitions = []reconciliation.BlockDefinition{definition("bravo")}
	f.reconfigure(func(c *TestConfig) {
		contracts := c.Options.Contracts
		c.Options.Contracts = func(block reconciliation.Block) (ExecutionContract, bool) {
			contract, ok := contracts(block)
			contract.Fingerprint = strings.Repeat("1", 64)
			return contract, ok
		}
	})
	f.publish("rev-55555555555555555555555555555555", "changed", diffState(servers("v1", "bravo")...))

	result, err := f.service.Diff(context.Background(), DiffRequest{ContextName: "lab", UpdatePolicy: true})
	if err != nil {
		t.Fatal(err)
	}
	policy := result.UpdatePolicy
	for _, reason := range []string{"effects-unproved", "build-unproved", "unsupported-change"} {
		if policy.Verdict != "blocked" || !slices.Contains(policy.Reasons, reason) {
			t.Errorf("policy = %+v, want blocked with %q", policy, reason)
		}
	}
	if len(policy.Changes) != 4 || policy.Changes[0].Action != "remove" || policy.Changes[1].Action != "add" {
		t.Fatalf("changes = %+v", policy.Changes)
	}
}

func TestDescriptionUpdatePolicyClassifiesBothCatalogs(t *testing.T) {
	t.Parallel()
	const environment = "apiVersion: bootwright.io/v1alpha1\nkind: Environment\nmetadata: {name: lab}\nspec:\n  controller: {machineRef: controller}\n  domains: {base: example.test}\n"
	const controller = "\n---\napiVersion: bootwright.io/v1alpha1\nkind: Machine\nmetadata: {name: controller}\nspec:\n  os: {provided: {}}\n  access: {local: {}}\n"
	const network = "apiVersion: bootwright.io/v1alpha1\nkind: Network\nmetadata: {name: lab-network}\nspec:\n  provided: true\n"
	const before = "\n---\n" + network + "  description: Old private text  # keep comment\n"
	const after = "\n---\n" + network + "  description: New private text  # keep comment\n"
	const sites = "  sites:\n  - name: west\n    description: Old private text\n  - name: east\n    description: Old private text\n"
	const updatedSites = "  sites:\n  - name: west\n    description: New private text\n  - name: east\n    description: Old private text\n"
	for _, test := range []struct {
		name, baseline, candidate string
		oldSites, newSites        string
		changeSources             func(*desiredstate.Sources)
		blocked                   bool
	}{
		{name: "description", baseline: before, candidate: after},
		{name: "site description", baseline: before, candidate: before,
			oldSites: sites, newSites: updatedSites},
		{name: "site added", baseline: before, candidate: before,
			oldSites: sites, newSites: updatedSites + "  - name: north\n", blocked: true},
		{name: "site removed", baseline: before, candidate: before,
			oldSites: sites, newSites: strings.TrimSuffix(updatedSites, "  - name: east\n    description: Old private text\n"), blocked: true},
		{name: "comment", baseline: before, candidate: after + "# extra\n"},
		{name: "other field", baseline: before, candidate: after + "  mtu: 9000\n", blocked: true},
		{name: "added", baseline: "\n---\n" + network, candidate: after},
		{name: "cleared", baseline: before, candidate: "\n---\n" + network},
		{name: "quoted", baseline: before, candidate: strings.Replace(after, "New private text", "'New private text'", 1)},
		{name: "folded", baseline: before, candidate: strings.Replace(after, "New private text", ">-\n    New private text", 1)},
		{name: "moved", baseline: before, candidate: after, changeSources: func(s *desiredstate.Sources) {
			s.Files[0] = desiredstate.NewSourceFile("/synthetic/moved.yaml", s.Files[0].Bytes())
		}},
		{name: "marker", baseline: before, candidate: after, changeSources: func(s *desiredstate.Sources) {
			s.Markers = []desiredstate.SourceFile{desiredstate.NewSourceFile("/synthetic/.keep", nil)}
		}},
		{name: "another object", baseline: before + strings.ReplaceAll(before, "lab-network", "second-network"),
			candidate: after + strings.ReplaceAll(after, "lab-network", "second-network")},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newDiffHarness(t, "alpha")
			compiler := compilation.NewCompiler(yamlstream.Parser{}, nil)
			f.reconfigure(func(c *TestConfig) { c.Compiler = compiler })
			f.update(testRevision, diffSources(environment+test.oldSites+controller+test.baseline))
			if _, err := f.service.Apply(t.Context(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
				t.Fatalf("apply fixture: %v, diagnostics: %+v", err, diagnostics.Of(err))
			}
			candidate := diffSources(environment + test.newSites + controller + test.candidate)
			if test.changeSources != nil {
				test.changeSources(&candidate)
			}
			f.update("rev-55555555555555555555555555555555", candidate)
			host, binder := &countingHost{HostIdentity: f.service.host}, &countingBinder{SecretBinder: f.service.binder}
			f.reconfigure(func(c *TestConfig) { c.Host, c.Binder = host, binder })
			writes := countWrites(f.harness)
			result, err := f.service.Diff(t.Context(), DiffRequest{ContextName: "lab", UpdatePolicy: true})
			if err != nil {
				t.Fatalf("diff: %v, diagnostics: %+v", err, diagnostics.Of(err))
			}
			policy := result.UpdatePolicy
			want := "inert"
			if test.blocked {
				want = "blocked"
			}
			if policy.Verdict != want {
				t.Fatalf("update policy = %+v, want %s", policy, want)
			}
			assertNothingWritten(t, f.harness, writes)
			if host.asked != 0 || binder.reopened != 0 {
				t.Fatalf("inspection accessed a host or binding: %d, %d", host.asked, binder.reopened)
			}
		})
	}
}

// WP7.2: the update policy names a changed list member by its key, never by
// its position among the members.
func TestTheUpdatePolicyNamesAListMemberByKey(t *testing.T) {
	t.Parallel()
	const environment = "apiVersion: bootwright.io/v1alpha1\nkind: Environment\nmetadata: {name: lab}\nspec:\n  controller: {machineRef: controller}\n  domains: {base: example.test}\n"
	const controller = "\n---\napiVersion: bootwright.io/v1alpha1\nkind: Machine\nmetadata: {name: controller}\nspec:\n  os: {provided: {}}\n  access: {local: {}}\n"
	const sites = "  sites:\n  - name: east\n    description: Old\n  - name: north\n    description: Old\n  - name: west\n    description: Old\n"
	f := newDiffHarness(t, "alpha")
	compiler := compilation.NewCompiler(yamlstream.Parser{}, nil)
	f.reconfigure(func(c *TestConfig) { c.Compiler = compiler })
	f.workspace.inputs = diffSources(environment + sites + controller)
	if _, err := f.service.Apply(t.Context(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("apply fixture: %v, diagnostics: %+v", err, diagnostics.Of(err))
	}
	f.update("rev-55555555555555555555555555555555", diffSources(environment+strings.Replace(sites, "west\n    description: Old", "west\n    description: New", 1)+controller))
	result, err := f.service.Diff(t.Context(), DiffRequest{ContextName: "lab", UpdatePolicy: true})
	if err != nil {
		t.Fatalf("diff: %v, diagnostics: %+v", err, diagnostics.Of(err))
	}
	want := []string{"spec", "sites", "[west]", "description"}
	changes := result.UpdatePolicy.Changes
	if len(changes) != 2 || !slices.Equal(changes[0].Path, want) || !slices.Equal(changes[1].Path, want) || changes[0].Rule != "environment.site-description" {
		t.Fatalf("the policy names the changes %+v", changes)
	}
}

func TestAReorderOnlyEditIsInert(t *testing.T) {
	t.Parallel()
	const environment = "apiVersion: bootwright.io/v1alpha1\nkind: Environment\nmetadata: {name: lab}\nspec:\n  controller: {machineRef: controller}\n  domains: {base: example.test}\n"
	const controller = "\n---\napiVersion: bootwright.io/v1alpha1\nkind: Machine\nmetadata: {name: controller}\nspec:\n  os: {provided: {}}\n  access: {local: {}}\n"
	const east, west = "  - name: east\n    description: Old\n", "  - name: west\n    description: Old\n"
	for name, candidate := range map[string]string{
		"reorder": environment + "  sites:\n" + west + east + controller,
		"comment": environment + "  sites:\n" + east + west + "# a comment\n" + controller,
	} {
		t.Run(name, func(t *testing.T) {
			f := newDiffHarness(t, "alpha")
			f.reconfigure(func(c *TestConfig) { c.Compiler = compilation.NewCompiler(yamlstream.Parser{}, nil) })
			f.update(testRevision, diffSources(environment+"  sites:\n"+east+west+controller))
			if _, err := f.service.Apply(t.Context(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
				t.Fatalf("apply fixture: %v, diagnostics: %+v", err, diagnostics.Of(err))
			}
			f.update("rev-55555555555555555555555555555555", diffSources(candidate))
			result, err := f.service.Diff(t.Context(), DiffRequest{ContextName: "lab", UpdatePolicy: true})
			if err != nil {
				t.Fatalf("diff: %v, diagnostics: %+v", err, diagnostics.Of(err))
			}
			if policy := result.UpdatePolicy; policy.Verdict != "inert" || len(policy.Changes) != 0 || len(policy.Reasons) != 0 {
				t.Fatalf("the policy reads %+v", policy)
			}
		})
	}
}

func TestAnInertOnlyEditSettlesReachingNoHost(t *testing.T) {
	t.Parallel()
	f := newDiffHarness(t, "alpha")
	withDescription := func(text string) *compilation.State {
		network := api.NewObject(api.Network, "example", api.Value{},
			api.MapValue(api.FieldValue{Name: "description", Value: api.StringValue(text)}))
		return diffState(serverObject("alpha", "v1"), network)
	}
	f.compiler.states[digestOf(f.workspace.inputs)] = withDescription("first")
	first := f.apply(t)
	calls := slices.Clone(f.capability.calls)
	const revision = "rev-55555555555555555555555555555555"
	f.publish(revision, "second", withDescription("second"))
	result, err := f.service.Apply(t.Context(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || result == nil || result.Receipt.Operation == first || len(result.Steps) != 0 ||
		!slices.Equal(f.capability.calls, calls) {
		t.Fatalf("inert apply = %+v (%v), calls = %v", result, diagnostics.Of(err), f.capability.calls)
	}
	settled := result.Receipt.Operation
	operation, err := f.service.store(f.workspace.view()).ReadOperation(t.Context(), settled)
	if err != nil || operation.Predecessor != first || operation.Restores != "" || operation.Revision != revision {
		t.Fatalf("record = %+v (%v)", operation, err)
	}
	f.capability.planned = func() { t.Error("repeated apply planned the already applied input") }
	if got := f.apply(t); got != settled || !slices.Equal(f.capability.calls, calls) {
		t.Fatalf("repeat apply = %s, calls = %v", got, f.capability.calls)
	}
	f.capability.planned = nil
	f.destroy(t)
	if !slices.Equal(f.capability.destroys, []string{"alpha"}) {
		t.Fatalf("destroy reached %v after an inert member", f.capability.destroys)
	}
}

func TestAnInertDeclaredFieldThatMovesThePlanDigestIsRefused(t *testing.T) {
	t.Parallel()
	f := newDiffHarness(t, "alpha")
	f.apply(t)
	definition := definition("alpha")
	definition.Request = []byte(`{"different":true}`)
	f.capability.definitions = []reconciliation.BlockDefinition{definition}
	f.publish("rev-55555555555555555555555555555555", "comment only", diffState(serverObject("alpha", "v1")))
	_, err := f.service.Apply(t.Context(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if firstCode(err) != applyInputChanged.Code {
		t.Fatalf("edited input with moved plan = %+v", diagnostics.Of(err))
	}
}
