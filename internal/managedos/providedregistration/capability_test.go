package providedregistration

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/providedledger"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type runnerFunc func(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error)

func (f runnerFunc) Run(ctx context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	return f(ctx, request)
}

func answering(state, consumer string, postcondition bool, outcome reconciliation.Outcome) Capability {
	return New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
		evidence, err := json.Marshal(Evidence{Consumer: consumer, Postcondition: postcondition, Request: r.Digest, State: state, Version: EvidenceVersion})
		return lifecycle.RunResult{Outcome: outcome, Evidence: evidence}, err
	}))
}

const consumer = "11111111-2222-3333-4444-555555555555"

func TestRegistrationApplyCompletesOnlyOnProvedConvergence(t *testing.T) {
	execution := registrationExecution(t)
	for _, test := range []struct {
		name          string
		state         string
		consumer      string
		postcondition bool
		want          reconciliation.Outcome
	}{
		{"converged", "converged", consumer, true, reconciliation.OutcomeChanged},
		{"unchanged", "unchanged", consumer, true, reconciliation.OutcomeUnchanged},
		{"converged without its postcondition", "converged", consumer, false, reconciliation.OutcomeUnknown},
		{"diverged", "diverged", consumer, false, reconciliation.OutcomeUnknown},
		{"absent", "absent", "", false, reconciliation.OutcomeUnknown},
		{"another state", "registered", consumer, true, reconciliation.OutcomeUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := answering(test.state, test.consumer, test.postcondition, test.want).Apply(t.Context(), execution)
			if test.want == reconciliation.OutcomeUnknown {
				if err == nil || result.Outcome != reconciliation.OutcomeUnknown {
					t.Fatalf("apply = %+v, %v, want an unproved registration", result, err)
				}
				return
			}
			if err != nil || result.Outcome != test.want {
				t.Fatalf("apply = %+v, %v, want %q", result, err, test.want)
			}
		})
	}
}

func TestRegistrationObservationClassifiesTheHost(t *testing.T) {
	execution := registrationExecution(t)
	for _, test := range []struct {
		state         string
		consumer      string
		postcondition bool
		want          reconciliation.EffectState
	}{
		{"converged", consumer, true, reconciliation.EffectCompleted},
		{"diverged", consumer, false, reconciliation.EffectPartial},
		{"absent", "", false, reconciliation.EffectNoEffect},
		{"converged", consumer, false, reconciliation.EffectPartial},
		{"converged", "", true, reconciliation.EffectUnknown},
		{"diverged", "", false, reconciliation.EffectUnknown},
		{"absent", consumer, false, reconciliation.EffectUnknown},
		{"surprise", consumer, true, reconciliation.EffectUnknown},
		{"unknown", "", false, reconciliation.EffectUnknown},
	} {
		t.Run(test.state+" "+test.consumer, func(t *testing.T) {
			observation, err := answering(test.state, test.consumer, test.postcondition, reconciliation.OutcomeUnchanged).Observe(t.Context(), execution)
			if err != nil || observation.Effect != test.want {
				t.Fatalf("observation = %+v, %v, want %q", observation, err, test.want)
			}
		})
	}
	foreign := New(runnerFunc(func(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error) {
		evidence, err := json.Marshal(Evidence{Consumer: consumer, Postcondition: true, Request: strings.Repeat("0", 64), State: "converged", Version: EvidenceVersion})
		return lifecycle.RunResult{Evidence: evidence}, err
	}))
	if observation, err := foreign.Observe(t.Context(), execution); err != nil || observation.Effect != reconciliation.EffectUnknown {
		t.Fatalf("another request's evidence = %+v, %v", observation, err)
	}
}

func TestRegistrationRunLendsTheCertificatePartAndNoOtherSecret(t *testing.T) {
	execution := registrationExecution(t)
	seen := false
	capability := New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
		seen = true
		var bundles []lifecycle.MaterialFile
		for _, file := range r.Materials {
			if file.Variable == "satelliteCA" {
				bundles = append(bundles, file)
			}
		}
		if len(bundles) != 1 || bundles[0].Secret != "satellite-ca" || bundles[0].Part != secrets.CertificatePart ||
			r.Variable != "bootwright_provided_registration" || r.Implementation != Implementation || len(r.Materials) != 3 {
			t.Fatalf("%s materials = %+v", r.Operation, r.Materials)
		}
		return lifecycle.RunResult{}, nil
	}))
	_, _ = capability.Apply(t.Context(), execution)
	_, _ = capability.Observe(t.Context(), execution)
	if !seen {
		t.Fatal("the adapter never ran")
	}
}

func TestRegistrationRefusalsNameTheMachineTheSatelliteAndTheBundle(t *testing.T) {
	request := registrationRequest()
	table := refusals(request)
	for _, reason := range []string{"registration-absent", "registration-foreign", "registration-trust", "registration-unavailable", "registration-content-root"} {
		got := diagnostics.Of(table[reason])
		if len(got) != 1 || got[0].Code != registrationRefused.Code || !strings.Contains(got[0].Message+got[0].Remediation, "Machine/witness") ||
			!strings.Contains(got[0].Message+got[0].Remediation, "satellite.example.test") || !strings.HasSuffix(got[0].Remediation, "and repeat apply") {
			t.Errorf("%s = %+v", reason, got)
		}
	}
	if got := diagnostics.Of(table["registration-trust"]); !strings.Contains(got[0].Message, "Secret/satellite-ca") || !strings.Contains(got[0].Remediation, "Secret/satellite-ca") {
		t.Errorf("trust refusal = %+v", got)
	}
	if got := diagnostics.Of(table["registration-trust-path"].(interface{ WithDetail(string) error }).WithDetail("file:link")); len(got) != 1 ||
		got[0].Code != registrationRefused.Code || got[0].Message != "the CA trust path of Machine/witness is not safe: /etc/rhsm/ca/bootwright-satellite.pem is a link" ||
		!strings.HasSuffix(got[0].Remediation, "and repeat apply") {
		t.Errorf("trust path refusal = %+v", got)
	}
	if got := diagnostics.Of(table["registration-foreign"]); !strings.Contains(got[0].Remediation, "spec.os.provided.subscription.entitlementRef") {
		t.Errorf("foreign refusal = %+v", got)
	}
	if got := diagnostics.Of(table["registration-content-root"]); !strings.Contains(got[0].Message, "https://satellite.example.test/pulp/content") {
		t.Errorf("content root refusal = %+v", got)
	}
}

func TestProvidedLedgerRemovalEffectsEqualTheDeclaredSettings(t *testing.T) {
	removal, err := New(nil).Removal(t.Context(), registrationExecution(t).Block)
	if err != nil || removal.TakesNoAction || !removal.Reads || len(removal.Effects) != len(settings)+2 ||
		removal.Description != "retain the Satellite registration of witness and release its provided-host record" {
		t.Fatalf("the removal declares %+v, %v", removal, err)
	}
	for _, setting := range settings {
		if !slices.ContainsFunc(removal.Effects, func(effect reconciliation.LocatedEffect) bool { return effect.Object == setting.Shown }) {
			t.Fatalf("the removal omits %q: %+v", setting.Key, removal.Effects)
		}
	}
	for _, effect := range removal.Effects {
		if effect.Location != "machine/witness/root" || effect.Disposition.Reason != reconciliation.RetainedOperatorHost {
			t.Fatalf("the removal declares the effect %+v", effect)
		}
	}
}

func TestRegistrationDestroyAcceptsOnlyAReleaseWithoutAConsumer(t *testing.T) {
	execution := registrationExecution(t)
	execution.Operation = "op-fedcba9876543210fedcba9876543210"
	for name, test := range map[string]struct {
		evidence Evidence
		ok       bool
	}{
		"released": {Evidence{State: "released", Postcondition: true, Version: EvidenceVersion,
			Settings: []providedledger.Reported{{Key: "server.hostname", Class: "setting", Prior: json.RawMessage(`"subscription.rhsm.redhat.com"`), Current: json.RawMessage(`"satellite.example.test"`)}}}, true},
		"absent":            {Evidence{State: "absent", Postcondition: true, Version: EvidenceVersion}, true},
		"a consumer":        {Evidence{State: "released", Consumer: "11111111-2222-3333-4444-555555555555", Postcondition: true, Version: EvidenceVersion}, false},
		"an apply state":    {Evidence{State: "converged", Postcondition: true, Version: EvidenceVersion}, false},
		"an undeclared key": {Evidence{State: "released", Postcondition: true, Version: EvidenceVersion, Settings: []providedledger.Reported{{Key: "password", Class: "setting", Prior: json.RawMessage(`null`), Current: json.RawMessage(`null`)}}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			capability := New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
				if r.Operation != "destroy" || r.MaterialValues["ledgerDestroy"] != execution.Operation {
					t.Fatalf("destroy ran %q", r.Operation)
				}
				test.evidence.Request = r.Digest
				data, err := json.Marshal(test.evidence)
				return lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: data}, err
			}))
			result, err := capability.Destroy(t.Context(), execution)
			if (err == nil) != test.ok || (result.Outcome == reconciliation.OutcomeChanged) != test.ok {
				t.Fatalf("destroy = %+v, %v", result, err)
			}
			if test.ok && capability.ValidateEvidence(execution.Block, reconciliation.Destroy, result.Evidence) != nil {
				t.Fatalf("the release evidence is refused")
			}
		})
	}
}

func TestRegistrationUnresolvedNamesTheRegistration(t *testing.T) {
	execution := registrationExecution(t)
	got, ok := Capability{}.Unresolved(reconciliation.Apply, execution.Block, json.RawMessage(`{}`), nil)
	if !ok || !strings.Contains(got.Reason, "the Satellite registration of Machine witness") {
		t.Fatalf("unresolved = %+v, %v", got, ok)
	}
	if _, ok := (Capability{}).Unresolved(reconciliation.Destroy, execution.Block, json.RawMessage(`{}`), nil); ok {
		t.Fatal("a destroy was reported unresolved")
	}
}

func TestEveryCapabilityDeadlineCoversItsFrozenBudgets(t *testing.T) {
	execution := registrationExecution(t)
	capability := New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
		minimum := 4 * time.Minute
		if r.Operation == "observe" {
			minimum = 90 * time.Second
		}
		if r.Deadline <= minimum || r.Deadline > lifecycle.MaxDeadline {
			t.Fatalf("%s deadline = %s, need between %s and %s", r.Operation, r.Deadline, minimum, lifecycle.MaxDeadline)
		}
		return lifecycle.RunResult{}, nil
	}))
	_, _ = capability.Apply(t.Context(), execution)
	_, _ = capability.Observe(t.Context(), execution)
}

func registrationRequest() Request {
	id := Identity{Block: blockID("witness"), Context: "example", Object: "witness"}
	return Request{EntitlementRef: "rhel", Identity: id, Version: Version,
		Satellite: Satellite{ContentBaseURL: "https://satellite.example.test/pulp/content", Hostname: "satellite.example.test", TrustBundleRef: "satellite-ca"},
		Placement: machine.Placement{Connection: machine.ConnectionSSH, Port: 22, Address: "192.0.2.234", User: "root",
			KnownHostsRef: "witness-host-key", PrivateKeyRef: "witness-admin", Machine: id.Object}}
}

func registrationExecution(t *testing.T) lifecycle.Execution {
	t.Helper()
	request := registrationRequest()
	data, err := reconciliation.Freeze(request, "provided registration test")
	if err != nil {
		t.Fatal(err)
	}
	definition := reconciliation.BlockDefinition{Kind: string(api.Machine), Object: request.Identity.Object, ID: request.Identity.Block,
		Implementation: Implementation, ContentDigest: ContentDigest(), Request: data}
	digest, err := reconciliation.RequestDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	return lifecycle.Execution{ApplyOperation: "op-0123456789abcdef0123456789abcdef", Context: "lab", OwnershipID: "ctx-0123456789abcdef0123456789abcdef",
		Block: reconciliation.Block{BlockDefinition: definition, RequestDigest: digest}}
}
