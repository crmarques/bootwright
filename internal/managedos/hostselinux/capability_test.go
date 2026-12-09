package hostselinux

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var _ lifecycle.Hosts = Capability{}

type runnerFunc func(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error)

func (f runnerFunc) Run(ctx context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	return f(ctx, request)
}

func answering(t *testing.T, evidence Evidence) Capability {
	t.Helper()
	return New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
		evidence.Request = adapterprotocol.Digest(r.Digest)
		data, err := json.Marshal(evidence)
		return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged, Evidence: data}, err
	}))
}

func field(name string, value api.Value) api.FieldValue {
	return api.FieldValue{Name: name, Value: value}
}

func text(name, value string) api.FieldValue { return field(name, api.StringValue(value)) }

func provided(name string, members ...api.FieldValue) api.Object {
	spec := append([]api.FieldValue{
		field("os", api.MapValue(field("provided", api.MapValue()))),
		field("network", api.MapValue(field("addresses", api.ListValue(api.MapValue(text("name", "ssh"), text("address", "192.0.2.234")))))),
		field("access", api.MapValue(field("ssh", api.MapValue(text("addressRef", "ssh"), text("knownHostsRef", "witness-host-key"),
			field("auth", api.MapValue(text("privateKeyRef", "witness-admin"))))))),
	}, members...)
	return api.NewObject(api.Machine, name, api.Value{}, api.MapValue(spec...))
}

func managed() api.FieldValue { return field("selinux", api.MapValue(text("management", "managed"))) }

func planInput(verb reconciliation.Verb, machines ...api.Object) lifecycle.PlanInput {
	catalog := api.NewCatalog(machines)
	return lifecycle.PlanInput{Verb: verb, State: compilation.NewState(catalog, catalog, nil), Controller: "controller", Context: lifecycle.ContextIdentity{Name: "example"}}
}

func TestOnlyAManagedRemoteProvidedMachinePlansABlock(t *testing.T) {
	plan, err := New(nil).Plan(t.Context(), planInput(reconciliation.Apply,
		provided("witness", managed()), provided("operator"), provided("external", field("selinux", api.MapValue(text("management", "external")))),
		provided("controller", managed())))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Definitions) != 1 {
		t.Fatalf("planned %d blocks, want the one managed remote Machine: %+v", len(plan.Definitions), plan.Definitions)
	}
	definition := plan.Definitions[0]
	if definition.ID != "os-selinux-witness" || definition.Family != machine.SELinuxFamily || definition.Stage != reconciliation.StageMachines ||
		!reflect.DeepEqual(definition.Requires, []reconciliation.ObjectRef{{Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily}}) {
		t.Fatalf("definition = %+v", definition)
	}
	if !reflect.DeepEqual(plan.Secrets, []string{"witness-admin", "witness-host-key"}) {
		t.Fatalf("secrets = %v", plan.Secrets)
	}
	if !strings.Contains(definition.Impacts[0], "relabeling and rebooting") {
		t.Fatalf("impacts = %v", definition.Impacts)
	}
}

func priorOf(mode, runtime Mode, arguments ...KernelArgument) *Prior {
	policy := Policy("targeted")
	return &Prior{Mode: &mode, Policy: &policy, Runtime: runtime, KernelArguments: append([]KernelArgument{}, arguments...)}
}

func TestApplyCompletesOnlyWithItsProvedPostcondition(t *testing.T) {
	execution := selinuxExecution(t)
	enforcing := priorOf("enforcing", "enforcing")
	for _, test := range []struct {
		name     string
		evidence Evidence
		want     reconciliation.Outcome
	}{
		{"already enforcing", Evidence{State: "complete", Postcondition: true, Prior: enforcing, Version: EvidenceVersion}, reconciliation.OutcomeUnchanged},
		{"enforced after a reboot", Evidence{State: "complete", Postcondition: true, Changed: true, Rebooted: true, Prior: priorOf("disabled", "disabled", "selinux=0"),
			Version: EvidenceVersion}, reconciliation.OutcomeUnchanged},
		{"no prior state", Evidence{State: "complete", Postcondition: true, Version: EvidenceVersion}, reconciliation.OutcomeUnknown},
		{"no postcondition", Evidence{State: "complete", Version: EvidenceVersion}, reconciliation.OutcomeUnknown},
		{"partial", Evidence{State: "partial", Version: EvidenceVersion}, reconciliation.OutcomeUnknown},
		{"waiting for a reboot", Evidence{State: "reboot", Changed: true, Version: EvidenceVersion}, reconciliation.OutcomeUnknown},
		{"wrong version", Evidence{State: "complete", Postcondition: true, Version: "other"}, reconciliation.OutcomeUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := answering(t, test.evidence).Apply(t.Context(), execution)
			if result.Outcome != test.want || (test.want == reconciliation.OutcomeUnknown) != (err != nil) {
				t.Fatalf("apply = %+v, %v, want outcome %q", result, err, test.want)
			}
		})
	}
}

func TestALaterUnchangedApplyKeepsTheEarlierPriorState(t *testing.T) {
	execution := selinuxExecution(t)
	earlier, err := reconciliation.Freeze(Evidence{State: "complete", Postcondition: true, Changed: true, Prior: priorOf("permissive", "permissive", "enforcing=0"),
		Request: adapterprotocol.Digest(execution.Block.RequestDigest), Version: EvidenceVersion}, "test")
	if err != nil {
		t.Fatal(err)
	}
	execution.PreviousEvidence = earlier
	result, err := answering(t, Evidence{State: "complete", Postcondition: true, Prior: priorOf("enforcing", "enforcing"), Version: EvidenceVersion}).Apply(t.Context(), execution)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := reconciliation.DecodeEvidence[Evidence](result.Evidence, evidenceLimit, "test")
	if err != nil || kept.Prior == nil || *kept.Prior.Mode != "permissive" || !reflect.DeepEqual(kept.Prior.KernelArguments, []KernelArgument{"enforcing=0"}) {
		t.Fatalf("evidence = %s, %v", result.Evidence, err)
	}
	if err := (Capability{}).ValidateEvidence(execution.Block, reconciliation.Apply, result.Evidence); err != nil {
		t.Fatal(err)
	}
}

func TestCompletedEvidenceRefusesInvalidPriorState(t *testing.T) {
	execution := selinuxExecution(t)
	for _, test := range []struct {
		name string
		edit func(*Evidence)
	}{
		{"invalid digest", func(e *Evidence) { e.Request = "not-a-digest" }},
		{"unrecognized mode", func(e *Evidence) { *e.Prior.Mode = "arbitrary" }},
		{"empty runtime", func(e *Evidence) { e.Prior.Runtime = "" }},
		{"invalid policy", func(e *Evidence) { *e.Prior.Policy = "targeted\nother" }},
		{"unrelated kernel argument", func(e *Evidence) { e.Prior.KernelArguments = []KernelArgument{"other=0"} }},
		{"too many kernel arguments", func(e *Evidence) {
			e.Prior.KernelArguments = []KernelArgument{"selinux=0", "selinux=1", "selinux=2", "enforcing=0", "enforcing=1"}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			evidence := Evidence{State: "complete", Postcondition: true, Version: EvidenceVersion,
				Request: adapterprotocol.Digest(execution.Block.RequestDigest), Prior: priorOf("disabled", "disabled", "selinux=0")}
			test.edit(&evidence)
			data, err := json.Marshal(evidence)
			if err != nil {
				t.Fatal(err)
			}
			if (Capability{}).ValidateEvidence(execution.Block, reconciliation.Apply, data) == nil {
				t.Fatalf("accepted %s", data)
			}
		})
	}
}

func TestAnObservationThatResolvesAnApplyKeepsTheEarlierPriorState(t *testing.T) {
	execution := selinuxExecution(t)
	earlier, err := reconciliation.Freeze(Evidence{State: "partial", Changed: true, Prior: priorOf("disabled", "disabled", "selinux=0"),
		Request: adapterprotocol.Digest(execution.Block.RequestDigest), Version: EvidenceVersion}, "test")
	if err != nil {
		t.Fatal(err)
	}
	execution.PreviousEvidence = earlier
	observation, err := answering(t, Evidence{State: "complete", Postcondition: true, Version: EvidenceVersion}).Observe(t.Context(), execution)
	if err != nil || observation.Effect != reconciliation.EffectCompleted {
		t.Fatalf("observation = %+v, %v", observation, err)
	}
	kept, err := reconciliation.DecodeEvidence[Evidence](observation.Evidence, evidenceLimit, "test")
	if err != nil || kept.Prior == nil || *kept.Prior.Mode != "disabled" || !reflect.DeepEqual(kept.Prior.KernelArguments, []KernelArgument{"selinux=0"}) {
		t.Fatalf("evidence = %s, %v", observation.Evidence, err)
	}
	if err := (Capability{}).ValidateEvidence(execution.Block, reconciliation.Apply, observation.Evidence); err != nil {
		t.Fatal(err)
	}
}

func TestObservationNamesItsEffect(t *testing.T) {
	execution := selinuxExecution(t)
	for _, test := range []struct {
		name     string
		evidence Evidence
		want     reconciliation.EffectState
	}{
		{"enforcing", Evidence{State: "complete", Postcondition: true, Version: EvidenceVersion}, reconciliation.EffectCompleted},
		{"an outstanding record", Evidence{State: "partial", Version: EvidenceVersion}, reconciliation.EffectPartial},
		{"not enforcing", Evidence{State: "absent", Version: EvidenceVersion}, reconciliation.EffectNoEffect},
		{"absent claiming a change", Evidence{State: "absent", Changed: true, Version: EvidenceVersion}, reconciliation.EffectUnknown},
		{"observation claiming a reboot", Evidence{State: "complete", Postcondition: true, Rebooted: true, Version: EvidenceVersion}, reconciliation.EffectPartial},
		{"a read the host did not answer", Evidence{State: "unknown", Version: EvidenceVersion}, reconciliation.EffectUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			observation, err := answering(t, test.evidence).Observe(t.Context(), execution)
			if err != nil || observation.Effect != test.want {
				t.Fatalf("observation = %+v, %v, want %q", observation, err, test.want)
			}
		})
	}
}

func TestRemovalRetainsTheHostWithoutRunningAnAdapter(t *testing.T) {
	removal, err := New(runnerFunc(func(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error) {
		t.Fatal("removal reached the SELinux adapter")
		return lifecycle.RunResult{}, nil
	})).Removal(t.Context(), selinuxExecution(t).Block)
	if err != nil || !removal.TakesNoAction || len(removal.Effects) != 1 || removal.Effects[0].Disposition.Reason != reconciliation.RetainedOperatorHost ||
		removal.Effects[0].Location != "machine/witness/root" {
		t.Fatalf("removal = %+v, %v", removal, err)
	}
}

func TestRefusalsNameTheMachineTheRecordAndOnlyClosedDetails(t *testing.T) {
	request, err := decodeBlock(selinuxExecution(t).Block)
	if err != nil {
		t.Fatal(err)
	}
	refused := refusals(request)
	if len(refused) != 4 {
		t.Fatalf("refusals = %v", refused)
	}
	for reason, err := range refused {
		got := diagnostics.Of(err)
		if len(got) != 1 || got[0].Code != selinuxRefused.Code || !strings.Contains(got[0].Message, "Machine/witness") || got[0].Remediation == "" {
			t.Fatalf("%s refusal = %+v", reason, got)
		}
	}
	render := func(detail string) diagnostics.Diagnostic {
		return diagnostics.Of(refused["selinux-unproved"].(interface{ WithDetail(string) error }).WithDetail(detail))[0]
	}
	if got := render("runtime"); !strings.HasSuffix(got.Message, "is runtime") || !strings.Contains(got.Remediation, RecordPath) {
		t.Fatalf("runtime = %+v", got)
	}
	if got := render("injected text"); !strings.HasSuffix(got.Message, "is unknown") {
		t.Fatalf("unrecognized detail = %+v", got)
	}
}

func TestARequestFromAnotherMachineRefuses(t *testing.T) {
	block := selinuxExecution(t).Block
	block.Object = "other"
	if _, err := (Capability{}).SecretReferences(block); len(diagnostics.Of(err)) != 1 || !strings.Contains(diagnostics.Of(err)[0].Message, "another block or Machine") {
		t.Fatalf("foreign request = %v", err)
	}
}

func TestHostsNamesTheBlockMachine(t *testing.T) {
	got, err := Capability{}.Hosts(reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Object: "witness"}})
	if err != nil || !reflect.DeepEqual(got, []capability.HostUse{{Machine: "witness", Use: capability.Placed}}) {
		t.Fatalf("Hosts = %v, %v", got, err)
	}
}

func TestEveryCapabilityDeadlineCoversItsFrozenBudgets(t *testing.T) {
	execution := selinuxExecution(t)
	want := map[string]time.Duration{"apply": 5550 * time.Second, "observe": 120 * time.Second}
	called := map[string]bool{}
	capability := New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
		called[r.Operation] = true
		if r.Deadline != want[r.Operation] {
			t.Fatalf("%s deadline = %s, want %s", r.Operation, r.Deadline, want[r.Operation])
		}
		return lifecycle.RunResult{}, nil
	}))
	_, _ = capability.Apply(t.Context(), execution)
	_, _ = capability.Observe(t.Context(), execution)
	if !called["apply"] || !called["observe"] {
		t.Fatalf("adapter reached for %v", called)
	}
	bound, err := capability.RunBound(execution.Block.BlockDefinition)
	if err != nil || bound.Deadline() != want["apply"] || bound.Ceiling != lifecycle.MaxDeadline {
		t.Fatalf("plan bound = %+v (%v), want the longer apply deadline", bound, err)
	}
}

func selinuxExecution(t *testing.T) lifecycle.Execution {
	t.Helper()
	id := Identity{Block: BlockID("witness"), Context: "example", Object: "witness"}
	request := Request{Identity: id, Budgets: hostBudgets, Version: Version,
		Placement: machine.Placement{Connection: machine.ConnectionSSH, Port: 22, Address: "192.0.2.234", User: "root",
			KnownHostsRef: "witness-host-key", PrivateKeyRef: "witness-admin", Machine: id.Object}}
	data, err := reconciliation.Freeze(request, "managed SELinux test")
	if err != nil {
		t.Fatal(err)
	}
	definition := reconciliation.BlockDefinition{Kind: string(api.Machine), Object: id.Object, ID: id.Block,
		Implementation: Implementation, ContentDigest: ContentDigest(), Request: data}
	digest, err := reconciliation.RequestDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	return lifecycle.Execution{ApplyOperation: "op-0123456789abcdef0123456789abcdef",
		Block: reconciliation.Block{BlockDefinition: definition, RequestDigest: digest}}
}
