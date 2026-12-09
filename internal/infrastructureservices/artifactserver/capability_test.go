package artifactserver

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type fakeRunner struct {
	requests []lifecycle.RunRequest
	result   lifecycle.RunResult
	err      error
}

func (r *fakeRunner) Run(_ context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.requests = append(r.requests, request)
	return r.result, r.err
}

type fixedClock struct{}

func (fixedClock) Now() time.Time { return testMoment }

func planInput(t *testing.T, verb reconciliation.Verb, objects ...api.Object) lifecycle.PlanInput {
	t.Helper()
	catalog := catalogOf(objects...)
	return lifecycle.PlanInput{
		Verb:       verb,
		Context:    lifecycle.ContextIdentity{Name: testContext, OwnershipID: testOwner, Revision: "rev-1"},
		State:      compilation.NewState(catalog, catalog, nil),
		Controller: "controller",
	}
}

func TestPlanFreezesOneBlockPerManagedServer(t *testing.T) {
	capability := New(&fakeRunner{}, fixedClock{})
	plan, err := capability.Plan(context.Background(), planInput(t, reconciliation.Apply, controller(), artifactServer()))
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v (%v)", plan, err)
	}
	definition := plan.Definitions[0]
	if definition.ID != "artifact-server-lab-artifacts" || definition.Kind != Kind || definition.Implementation != Implementation {
		t.Fatalf("definition = %+v", definition)
	}
	if definition.ContentDigest != ContentDigest() || len(definition.ContentDigest) != 64 {
		t.Fatal("the block does not carry this build's content digest")
	}
	if !slices.Equal(plan.Secrets, []string{"artifact-server-tls"}) {
		t.Fatalf("secrets = %v", plan.Secrets)
	}
	if len(plan.Reservations) != 1 || plan.Reservations[0].Context != testContext || plan.Reservations[0].Kind != "artifact-server" {
		t.Fatalf("reservations = %+v", plan.Reservations)
	}
	groups := []string{}
	for _, group := range definition.Groups {
		groups = append(groups, group.ID)
	}
	if !slices.Equal(groups, []string{"pull-image", "publish-configuration", "start-service", "verify-readiness"}) {
		t.Fatalf("apply groups = %v", groups)
	}
	if _, err := reconciliation.NewPlan(reconciliation.Apply, plan.Definitions); err != nil {
		t.Fatal("the capability produced a block the plan model refuses:", err)
	}
}

func TestDestroyPlanUsesRemovalGroups(t *testing.T) {
	capability := New(&fakeRunner{}, fixedClock{})
	plan, err := capability.Plan(context.Background(), planInput(t, reconciliation.Destroy, controller(), artifactServer()))
	if err != nil {
		t.Fatal(err)
	}
	groups := []string{}
	for _, group := range plan.Definitions[0].Groups {
		groups = append(groups, group.ID)
	}
	if !slices.Equal(groups, []string{"stop-service", "remove-configuration", "verify-absence"}) {
		t.Fatalf("destroy groups = %v", groups)
	}
}

// A server bound to a managed bridge's host address, or bound to a wildcard
// with an endpoint at that address, waits for the provider block that creates
// the bridge, as every managed service does.
func TestAServerBoundToAManagedBridgeRequiresItsProvider(t *testing.T) {
	provider := api.NewObject(api.InfraProvider, "lab-libvirt", api.Value{}, api.MapValue(
		field("libvirt", api.MapValue(text("machineRef", "controller"), text("uri", "qemu:///system"))),
	))
	network := api.NewObject(api.Network, "lab-guests", api.Value{}, api.MapValue(
		field("provided", api.BoolValue(false)), field("ipv4", api.MapValue(text("cidr", "198.51.100.0/24"))),
		field("libvirt", api.MapValue(text("providerRef", "lab-libvirt"), text("bridge", "virbr-lab"), text("hostAddress", "198.51.100.1"))),
	))
	addresses := controller().Spec().Get("network", "addresses").Items()
	host := api.NewObject(api.Machine, "controller", api.Value{}, controller().Spec().With("network", api.MapValue(field("addresses", api.ListValue(append(addresses,
		api.MapValue(text("name", "guests"), text("address", "198.51.100.1")),
	)...)))))
	endpoints := func(https string) api.FieldValue {
		return field("endpoints", api.ListValue(
			api.MapValue(text("name", "ip-https"), text("listenerRef", "https"), text("addressRef", https)),
			api.MapValue(text("name", "ip-http"), text("listenerRef", "http"), text("addressRef", "ip")),
		))
	}
	requires := []reconciliation.ObjectRef{{Kind: "InfraProvider", Object: "lab-libvirt", Family: "substrate-host"}}
	capability := New(&fakeRunner{}, fixedClock{})
	for name, test := range map[string]struct {
		server api.Object
		want   []reconciliation.ObjectRef
	}{
		"the bridge host address":                 {artifactServer(text("bindAddress", "198.51.100.1")), requires},
		"another address":                         {artifactServer(text("bindAddress", "192.0.2.1")), nil},
		"a wildcard whose endpoint is the bridge": {artifactServer(text("bindAddress", "0.0.0.0"), endpoints("guests")), requires},
		"a wildcard with no endpoint on it":       {artifactServer(text("bindAddress", "0.0.0.0"), endpoints("ip")), nil},
	} {
		plan, err := capability.Plan(context.Background(), planInput(t, reconciliation.Apply, host, provider, network, test.server))
		if err != nil || len(plan.Definitions) != 1 {
			t.Fatalf("%s: plan = %+v (%v)", name, plan, err)
		}
		if !slices.Equal(plan.Definitions[0].Requires, test.want) {
			t.Fatalf("%s requires %+v, want %+v", name, plan.Definitions[0].Requires, test.want)
		}
	}
}

// A server on a Machine reached over SSH that also hosts a libvirt provider
// waits for that provider's host block, which installs the container runtime;
// one on the controller Machine does not, since the controller stage does.
func TestAServerOnAProviderHostMachineRequiresTheHostBlock(t *testing.T) {
	ssh := api.MapValue(
		text("addressRef", "ip"),
		field("auth", api.MapValue(text("privateKeyRef", "services-key"))),
		text("knownHostsRef", "services-host-key"),
	)
	remote := api.NewObject(api.Machine, "services", api.Value{},
		controller().Spec().Without("access").With("access", api.MapValue(field("ssh", ssh))))
	hosted := func(machine string) api.Object {
		return api.NewObject(api.InfraProvider, "lab-libvirt", api.Value{}, api.MapValue(
			field("libvirt", api.MapValue(text("machineRef", machine), text("uri", "qemu:///system"))),
		))
	}
	capability := New(&fakeRunner{}, fixedClock{})
	for name, test := range map[string]struct {
		server, provider api.Object
		want             []reconciliation.ObjectRef
	}{
		"an SSH Machine that hosts the provider": {artifactServer(text("machineRef", "services")), hosted("services"), []reconciliation.ObjectRef{{Kind: "InfraProvider", Object: "lab-libvirt", Family: "substrate-host"},
			{Kind: "Machine", Object: "services", Family: "machine-hardware"}}},
		"an SSH Machine that hosts no provider":       {artifactServer(text("machineRef", "services")), hosted("controller"), []reconciliation.ObjectRef{{Kind: "Machine", Object: "services", Family: "machine-hardware"}}},
		"the controller Machine hosting the provider": {artifactServer(), hosted("controller"), nil},
	} {
		plan, err := capability.Plan(context.Background(), planInput(t, reconciliation.Apply, controller(), remote, test.provider, test.server))
		if err != nil || len(plan.Definitions) != 1 {
			t.Fatalf("%s: plan = %+v (%v)", name, plan, err)
		}
		if !slices.Equal(plan.Definitions[0].Requires, test.want) {
			t.Fatalf("%s requires %+v, want %+v", name, plan.Definitions[0].Requires, test.want)
		}
	}
}

// An SSH placement publishes no controller reservation, but its claims are
// qualified by its host's Machine and the SSH address and port it is reached
// at, so its own context compares their sockets there.
func TestSSHPlacementClaimsOnItsHostAlone(t *testing.T) {
	ssh := api.MapValue(
		text("addressRef", "ip"),
		field("auth", api.MapValue(text("privateKeyRef", "services-key"))),
		text("knownHostsRef", "services-host-key"),
	)
	host := api.NewObject(api.Machine, "services", api.Value{},
		controller().Spec().Without("access").With("access", api.MapValue(field("ssh", ssh))))
	capability := New(&fakeRunner{}, fixedClock{})
	plan, err := capability.Plan(context.Background(), planInput(t, reconciliation.Apply, host, artifactServer(text("machineRef", "services"))))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Reservations) != 0 {
		t.Fatalf("an SSH placement reserved host resources: %+v", plan.Reservations)
	}
	if len(plan.SSHReservations) != 1 || plan.SSHReservations[0].Machine != "services" ||
		plan.SSHReservations[0].Address != "192.0.2.1" || plan.SSHReservations[0].Port != 22 ||
		plan.SSHReservations[0].Reservation.Kind != "artifact-server" ||
		!slices.Contains(plan.SSHReservations[0].Reservation.Keys, "socket:192.0.2.1:8443") {
		t.Fatalf("SSH claims = %+v, want the server's sockets qualified by the Machine services at 192.0.2.1:22", plan.SSHReservations)
	}
}

func execution(t *testing.T, material secrets.Material) lifecycle.Execution {
	t.Helper()
	capability := New(&fakeRunner{}, fixedClock{})
	plan, err := capability.Plan(context.Background(), planInput(t, reconciliation.Apply, controller(), artifactServer()))
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := reconciliation.NewPlan(reconciliation.Apply, plan.Definitions)
	if err != nil {
		t.Fatal(err)
	}
	return lifecycle.Execution{
		ApplyOperation: testCreator, Operation: "op-1", Attempt: 1, Block: frozen.Blocks[0],
		Material: map[string]secrets.Material{"artifact-server-tls": material},
	}
}

func TestApplyValidatesTheAdapterOutcomeAndEvidence(t *testing.T) {
	material, fingerprint := issue(t, validOptions())
	call := execution(t, material)
	request, err := DecodeRequest(call.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: presenceEvidence(request, call.Block.RequestDigest, fingerprint)}}
	result, err := New(runner, fixedClock{}).Apply(context.Background(), call)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("apply = %+v (%v)", result, err)
	}
	if len(runner.requests) != 1 || runner.requests[0].Operation != "apply" {
		t.Fatalf("adapter invocation = %+v", runner.requests)
	}
	runner.result.Outcome = "unchanged"
	result, err = New(runner, fixedClock{}).Apply(context.Background(), call)
	if err != nil || result.Outcome != reconciliation.OutcomeUnchanged {
		t.Fatalf("replay = %+v (%v)", result, err)
	}
	for name, outcome := range map[string]reconciliation.Outcome{"no-effect": "no-effect", "failed": "failed", "invented": "done"} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: outcome}}
			result, err := New(runner, fixedClock{}).Apply(context.Background(), call)
			if err == nil || result.Outcome != reconciliation.OutcomeUnknown {
				t.Fatalf("outcome %q was accepted: %+v (%v)", outcome, result, err)
			}
		})
	}
}

func TestApplyRefusesBeforeTheAdapterWhenMaterialIsUnusable(t *testing.T) {
	material, _ := issue(t, certificateOptions{
		ips: []string{"203.0.113.9"}, notBefore: testMoment.Add(-time.Hour), notAfter: testMoment.Add(time.Hour),
	})
	runner := &fakeRunner{}
	uncovered := execution(t, material)
	uncovered.Context = testContext
	result, err := New(runner, fixedClock{}).Apply(context.Background(), uncovered)
	if err == nil || result.Outcome != reconciliation.OutcomeFailed {
		t.Fatalf("an uncovered certificate reached the adapter: %+v (%v)", result, err)
	}
	if len(runner.requests) != 0 {
		t.Fatal("the adapter ran despite an unusable certificate")
	}
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "secret.part" || reported[0].Object == nil ||
		reported[0].Object.Kind != "Secret" || reported[0].Object.Name != "artifact-server-tls" ||
		!strings.Contains(reported[0].Remediation, "--context "+testContext) {
		t.Fatalf("the refusal = %#v, want secret.part on Secret/artifact-server-tls with a remedy in this context", reported)
	}
	missing := execution(t, material)
	missing.Material = nil
	if _, err := New(runner, fixedClock{}).Apply(context.Background(), missing); err == nil {
		t.Fatal("an attempt without its bound material reached the adapter")
	}
	if len(runner.requests) != 0 {
		t.Fatal("the adapter ran without bound material")
	}
}

func TestAdapterFailureIsUnknownNotFailed(t *testing.T) {
	material, _ := issue(t, validOptions())
	runner := &fakeRunner{err: errors.New("lost")}
	result, err := New(runner, fixedClock{}).Apply(context.Background(), execution(t, material))
	if err == nil || result.Outcome != reconciliation.OutcomeUnknown {
		t.Fatalf("a lost adapter result was not unknown: %+v (%v)", result, err)
	}
}

// A fresh destroy over an incomplete apply resolves the apply's block through
// this same observation, so a server the apply left all present whose listener
// never answered, or answers with another certificate, is this context's own
// server not yet ready: partial, which that destroy then removes, rather than
// unknown, which refuses it.
func TestObserveMapsLiveEvidenceToItsEffectState(t *testing.T) {
	material, fingerprint := issue(t, validOptions())
	call := execution(t, material)
	request, err := DecodeRequest(call.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	present := func(change func(*Evidence)) json.RawMessage {
		var evidence Evidence
		if err := json.Unmarshal(presenceEvidence(request, call.Block.RequestDigest, fingerprint), &evidence); err != nil {
			t.Fatal(err)
		}
		change(&evidence)
		data, err := json.Marshal(evidence)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	silent := func(e *Evidence) { e.Listeners = []ListenerEvidence{} }
	foreignLeaf := func(e *Evidence) {
		for index := range e.Listeners {
			if e.Listeners[index].Protocol == "https" {
				e.Listeners[index].Fingerprint = testFingerprint
			}
		}
	}
	for name, tc := range map[string]struct {
		result lifecycle.RunResult
		err    error
		want   reconciliation.EffectState
	}{
		"complete":                   {lifecycle.RunResult{Outcome: "unchanged", Evidence: presenceEvidence(request, call.Block.RequestDigest, fingerprint)}, nil, reconciliation.EffectCompleted},
		"absent":                     {lifecycle.RunResult{Outcome: "unchanged", Evidence: absenceEvidence(call.Block.RequestDigest)}, nil, reconciliation.EffectNoEffect},
		"partial":                    {lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{"absent":false,"container":"","contentRoot":true,"listeners":[],"postcondition":false,"request":"` + call.Block.RequestDigest + `","unit":"active"}`)}, nil, reconciliation.EffectPartial},
		"present and silent":         {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(silent)}, nil, reconciliation.EffectPartial},
		"present, another leaf":      {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(foreignLeaf)}, nil, reconciliation.EffectPartial},
		"silent, another request":    {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(func(e *Evidence) { silent(e); e.Request = testDigest })}, nil, reconciliation.EffectUnknown},
		"a postcondition unreported": {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(func(e *Evidence) { silent(e); e.Unit = "inactive" })}, nil, reconciliation.EffectUnknown},
		"nothing owned":              {lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{"absent":false,"container":"","contentRoot":false,"listeners":[],"postcondition":false,"request":"` + call.Block.RequestDigest + `","unit":""}`)}, nil, reconciliation.EffectUnknown},
		"adapter failed":             {lifecycle.RunResult{}, errors.New("unreachable"), reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{result: tc.result, err: tc.err}
			observation, err := New(runner, fixedClock{}).Observe(context.Background(), call)
			if !errors.Is(err, tc.err) || observation.Effect != tc.want {
				t.Fatalf("observation = %+v (%v), want %s", observation, err, tc.want)
			}
		})
	}
}

// A removal's resolution reads the same observation for what the removal
// proves, so a server still present is a removal that had no effect rather
// than one that completed. It reads only what the removal takes back: a
// listener that stays silent or presents another certificate leaves a present
// server a removal with no effect rather than an unresolvable one. Each of the
// unit, the container of the frozen image and the content root decides on its
// own, whatever postcondition the observation reports beside it, so whatever
// is left of them, down to any one alone, is a removal part way through. Only
// the presence form reports what is left: an absence form that still reports
// the server contradicts itself and stays unknown.
func TestARemovalObservationReadsWhatTheRemovalProves(t *testing.T) {
	material, fingerprint := issue(t, validOptions())
	call := execution(t, material)
	request, err := DecodeRequest(call.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	digest := call.Block.RequestDigest
	present := func(change func(*Evidence)) json.RawMessage {
		var evidence Evidence
		if err := json.Unmarshal(presenceEvidence(request, digest, fingerprint), &evidence); err != nil {
			t.Fatal(err)
		}
		change(&evidence)
		data, err := json.Marshal(evidence)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	silent := func(e *Evidence) { e.Listeners = []ListenerEvidence{} }
	foreignLeaf := func(e *Evidence) {
		for index := range e.Listeners {
			if e.Listeners[index].Protocol == "https" {
				e.Listeners[index].Fingerprint = testFingerprint
			}
		}
	}
	if ValidatePresence(present(foreignLeaf), request, digest, fingerprint) == nil {
		t.Fatal("the foreign-leaf fixture presents the bound certificate")
	}
	for name, tc := range map[string]struct {
		result lifecycle.RunResult
		err    error
		want   reconciliation.EffectState
	}{
		"absent":                       {lifecycle.RunResult{Outcome: "unchanged", Evidence: absenceEvidence(digest)}, nil, reconciliation.EffectCompleted},
		"present":                      {lifecycle.RunResult{Outcome: "unchanged", Evidence: presenceEvidence(request, digest, fingerprint)}, nil, reconciliation.EffectNoEffect},
		"present and silent":           {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(silent)}, nil, reconciliation.EffectNoEffect},
		"present, another leaf":        {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(foreignLeaf)}, nil, reconciliation.EffectNoEffect},
		"unit without a container":     {lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{"absent":false,"container":"","contentRoot":true,"listeners":[],"postcondition":true,"request":"` + digest + `","unit":"active"}`)}, nil, reconciliation.EffectPartial},
		"another image running":        {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(func(e *Evidence) { e.Container = adapterprotocol.NewImageText("registry.example.test/other:1") })}, nil, reconciliation.EffectPartial},
		"unit stopped, root left":      {lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{"absent":false,"container":"","contentRoot":true,"listeners":[],"postcondition":false,"request":"` + digest + `","unit":"inactive"}`)}, nil, reconciliation.EffectPartial},
		"unit stopped, container left": {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(func(e *Evidence) { silent(e); e.Unit = "inactive"; e.Postcondition = false })}, nil, reconciliation.EffectPartial},
		"content root gone":            {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(func(e *Evidence) { e.ContentRoot = false; e.Postcondition = false })}, nil, reconciliation.EffectPartial},
		"only the content root left":   {lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{"absent":false,"container":"","contentRoot":true,"listeners":[],"postcondition":false,"request":"` + digest + `","unit":""}`)}, nil, reconciliation.EffectPartial},
		"only the unit left":           {lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{"absent":false,"container":"","contentRoot":false,"listeners":[],"postcondition":false,"request":"` + digest + `","unit":"inactive"}`)}, nil, reconciliation.EffectPartial},
		"only the container left":      {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(func(e *Evidence) { silent(e); e.Unit, e.ContentRoot, e.Postcondition = "", false, false })}, nil, reconciliation.EffectPartial},
		"nothing reported":             {lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{"absent":false,"container":"","contentRoot":false,"listeners":[],"postcondition":false,"request":"` + digest + `","unit":""}`)}, nil, reconciliation.EffectUnknown},
		"absence form, server left":    {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(func(e *Evidence) { e.Absent = true })}, nil, reconciliation.EffectUnknown},
		"silent, another request":      {lifecycle.RunResult{Outcome: "unchanged", Evidence: present(func(e *Evidence) { silent(e); e.Request = testDigest })}, nil, reconciliation.EffectUnknown},
		"another request":              {lifecycle.RunResult{Outcome: "unchanged", Evidence: absenceEvidence(testDigest)}, nil, reconciliation.EffectUnknown},
		"adapter failed":               {lifecycle.RunResult{}, errors.New("unreachable"), reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{result: tc.result, err: tc.err}
			observation, err := New(runner, fixedClock{}).ObserveRemoval(context.Background(), call)
			if !errors.Is(err, tc.err) || observation.Effect != tc.want {
				t.Fatalf("removal observation = %+v (%v), want %s", observation, err, tc.want)
			}
			if len(runner.requests) != 1 || runner.requests[0].Operation != "observe" {
				t.Fatalf("adapter invocation = %+v", runner.requests)
			}
			readings := 0
			for _, validate := range []error{
				ValidateAbsence(tc.result.Evidence, digest), ValidateUnremoved(tc.result.Evidence, request, digest), ValidateRemovalUnfinished(tc.result.Evidence, request, digest),
			} {
				if validate == nil {
					readings++
				}
			}
			if readings > 1 {
				t.Fatalf("the evidence proves %d removal effects at once", readings)
			}
		})
	}
}

func TestDestroyRequiresPositiveAbsence(t *testing.T) {
	material, fingerprint := issue(t, validOptions())
	call := execution(t, material)
	request, err := DecodeRequest(call.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: absenceEvidence(call.Block.RequestDigest)}}
	result, err := New(runner, fixedClock{}).Destroy(context.Background(), call)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("destroy = %+v (%v)", result, err)
	}
	if runner.requests[0].Operation != "destroy" {
		t.Fatalf("adapter operation = %q", runner.requests[0].Operation)
	}
	if runner.requests[0].MaterialValues["creator"] != testCreator || request.Identity.OwnershipID != testOwner {
		t.Fatal("the removal did not preserve the original owner and creator")
	}
	present := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: presenceEvidence(request, call.Block.RequestDigest, fingerprint)}}
	result, err = New(present, fixedClock{}).Destroy(context.Background(), call)
	if err == nil || result.Outcome != reconciliation.OutcomeUnknown {
		t.Fatalf("destroy accepted presence evidence: %+v (%v)", result, err)
	}
}

func TestUnconfiguredCapabilityPerformsNoWork(t *testing.T) {
	material, _ := issue(t, validOptions())
	if _, err := (Capability{}).Apply(context.Background(), execution(t, material)); err == nil {
		t.Fatal("an unconfigured capability applied")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(&fakeRunner{}, fixedClock{}).Apply(ctx, execution(t, material)); !errors.Is(err, context.Canceled) {
		t.Fatalf("a canceled attempt = %v", err)
	}
}

func TestAnApplyHandsTheRunnerItsForeignListenerRefusal(t *testing.T) {
	material, _ := issue(t, validOptions())
	call := execution(t, material)
	request, err := DecodeRequest(call.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	recorder := &fakeRunner{err: errors.New("unused")}
	if _, err := New(recorder, fixedClock{}).Apply(context.Background(), call); err == nil {
		t.Fatal("a failed run was accepted")
	}
	if len(recorder.requests) != 1 {
		t.Fatalf("adapter invocations = %d", len(recorder.requests))
	}
	refusals := recorder.requests[0].Refusals
	if keys := slices.Sorted(maps.Keys(refusals)); !slices.Equal(keys, []string{"certificate-mismatch-8080", "certificate-mismatch-8443", "container-runtime-8080", "container-runtime-8443", "content-unpublished", "foreign-listener-8080", "foreign-listener-8443", "listener-failed-8080", "listener-failed-8443", "readiness-timeout-8080", "readiness-timeout-8443", "readiness-unproved-8080", "readiness-unproved-8443", "unassigned-bind-address-8080", "unassigned-bind-address-8443"}) {
		t.Fatalf("the runner was handed refusals %v, want foreign and unassigned refusals per listener port", keys)
	}
	runtime := diagnostics.Of(refusals["container-runtime-8443"])
	if len(runtime) != 1 || runtime[0].Object == nil || runtime[0].Object.Kind != Kind || runtime[0].Object.Name != request.Identity.Service ||
		!strings.Contains(runtime[0].Message, "Machine/"+request.Placement.Machine) || !strings.Contains(runtime[0].Remediation, "podman package") {
		t.Fatalf("the container runtime refusal = %#v, want one naming the Machine and the package", runtime)
	}
	socket := infrastructureservices.HostPort(request.BindAddress, 8443)
	for _, refused := range []string{"foreign-listener-8443", "unassigned-bind-address-8443"} {
		runner := &fakeRunner{err: refusals[refused]}
		result, err := New(runner, fixedClock{}).Apply(context.Background(), call)
		if result.Outcome != reconciliation.OutcomeFailed {
			t.Fatalf("%s = %+v (%v), want failed", refused, result, err)
		}
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Object == nil || reported[0].Object.Kind != Kind ||
			reported[0].Object.Name != request.Identity.Service || !strings.Contains(reported[0].Message, socket) {
			t.Fatalf("the refusal = %#v, want one naming %s on %s/%s", reported, socket, Kind, request.Identity.Service)
		}
	}
}

func TestCertificateMismatchIsDefiniteFailure(t *testing.T) {
	material, _ := issue(t, validOptions())
	call := execution(t, material)
	request, err := DecodeRequest(call.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: presenceEvidence(request, call.Block.RequestDigest, strings.Repeat("b", 64))}}
	result, err := New(runner, fixedClock{}).Apply(context.Background(), call)
	if err == nil || result.Outcome != reconciliation.OutcomeFailed {
		t.Fatalf("wrong certificate outcome: %v %v", result, err)
	}
}

func TestUnansweredListenerIsUnknown(t *testing.T) {
	material, _ := issue(t, validOptions())
	call := execution(t, material)
	recorder := &fakeRunner{err: errors.New("record")}
	_, _ = New(recorder, fixedClock{}).Apply(context.Background(), call)
	timeout := recorder.requests[0].Refusals["readiness-timeout-8443"]
	if timeout == nil {
		t.Fatal("timeout lacks a typed refusal")
	}
	result, err := New(&fakeRunner{err: timeout}, fixedClock{}).Apply(context.Background(), call)
	if err == nil || result.Outcome != reconciliation.OutcomeUnknown {
		t.Fatalf("timeout outcome: %v %v", result, err)
	}
}

func TestMalformedCertificateProofRemainsUnknown(t *testing.T) {
	for _, fingerprint := range []string{"", "invalid", strings.Repeat("A", 64)} {
		t.Run(fingerprint, func(t *testing.T) {
			material, _ := issue(t, validOptions())
			call := execution(t, material)
			request, err := DecodeRequest(call.Block.Request)
			if err != nil {
				t.Fatal(err)
			}
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: presenceEvidence(request, call.Block.RequestDigest, fingerprint)}}
			result, err := New(runner, fixedClock{}).Apply(context.Background(), call)
			if err == nil || result.Outcome != reconciliation.OutcomeUnknown {
				t.Fatalf("unproved certificate outcome: %v %v", result, err)
			}
		})
	}
}

// TestOnlyAnApplyIsLentTheServingKeyPair keeps the serving certificate and key
// off the observe and destroy runs, whose playbooks never read them.
func TestOnlyAnApplyIsLentTheServingKeyPair(t *testing.T) {
	material, _ := issue(t, validOptions())
	call := execution(t, material)
	lent := map[string][]string{}
	for operation, run := range map[string]func(Capability){
		"apply":   func(c Capability) { _, _ = c.Apply(context.Background(), call) },
		"observe": func(c Capability) { _, _ = c.ObserveRemoval(context.Background(), call) },
		"destroy": func(c Capability) { _, _ = c.Destroy(context.Background(), call) },
	} {
		runner := &fakeRunner{err: errors.New("unused")}
		run(New(runner, fixedClock{}))
		if len(runner.requests) != 1 || runner.requests[0].Operation != operation {
			t.Fatalf("%s ran %+v", operation, runner.requests)
		}
		for _, file := range runner.requests[0].Materials {
			if file.Name == "tls.crt" || file.Name == "tls.key" {
				lent[operation] = append(lent[operation], file.Name)
			}
		}
	}
	if want := map[string][]string{"apply": {"tls.crt", "tls.key"}}; !reflect.DeepEqual(lent, want) {
		t.Fatalf("serving files lent %v, want %v", lent, want)
	}
}

func TestADestroyRefusesAHeldSocketAsAFailedRemoval(t *testing.T) {
	material, _ := issue(t, validOptions())
	call := execution(t, material)
	request, err := DecodeRequest(call.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	recorder := &fakeRunner{err: errors.New("unused")}
	if _, err := New(recorder, fixedClock{}).Destroy(context.Background(), call); err == nil {
		t.Fatal("a failed run was accepted")
	}
	refusals := recorder.requests[0].Refusals
	for _, port := range []string{"8080", "8443"} {
		if refusals["socket-held-"+port] == nil {
			t.Fatalf("a destroy was handed refusals %v, want socket-held-%s", slices.Sorted(maps.Keys(refusals)), port)
		}
	}
	result, err := New(&fakeRunner{err: refusals["socket-held-8443"]}, fixedClock{}).Destroy(context.Background(), call)
	if result.Outcome != reconciliation.OutcomeFailed {
		t.Fatalf("a held socket = %+v (%v), want failed so a repeat converges once it is free", result, err)
	}
	socket := infrastructureservices.HostPort(request.BindAddress, 8443)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "artifact.socket-held" || reported[0].Object == nil || reported[0].Object.Kind != Kind ||
		reported[0].Object.Name != request.Identity.Service || !strings.Contains(reported[0].Message, socket) ||
		!strings.Contains(reported[0].Remediation, "stop the process that holds the socket") {
		t.Fatalf("the refusal = %#v, want artifact.socket-held naming %s on %s/%s", reported, socket, Kind, request.Identity.Service)
	}
}
