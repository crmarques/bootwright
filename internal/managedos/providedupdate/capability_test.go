package providedupdate

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type runnerFunc func(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error)

func (f runnerFunc) Run(ctx context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	return f(ctx, request)
}

func TestUpdateDoesNotCompleteWithoutProvedReboot(t *testing.T) {
	execution := updateExecution(t)
	for _, test := range []struct {
		name     string
		changed  int
		rebooted bool
		want     reconciliation.Outcome
	}{
		{"current", 0, false, reconciliation.OutcomeUnchanged},
		{"package change and reboot", 3, true, reconciliation.OutcomeUnchanged},
		{"package change without reboot", 3, false, reconciliation.OutcomeUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			apply := New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
				evidence, err := json.Marshal(Evidence{Packages: test.changed, Postcondition: true, Rebooted: test.rebooted,
					Release: "9.8", Request: r.Digest, State: "complete", Version: EvidenceVersion})
				return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged, Evidence: evidence}, err
			}))
			result, _ := apply.Apply(t.Context(), execution)
			if result.Outcome != test.want {
				t.Fatalf("apply outcome = %q, want %q", result.Outcome, test.want)
			}
		})
	}
}

func TestUpdateRemovalRetainsTheHostWithoutRunningAnAdapter(t *testing.T) {
	execution := updateExecution(t)
	capability := New(runnerFunc(func(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error) {
		t.Fatal("removal reached the update adapter")
		return lifecycle.RunResult{}, nil
	}))
	removal, err := capability.Removal(t.Context(), execution.Block)
	if err != nil || !removal.TakesNoAction || len(removal.Impacts) != 0 || len(removal.Effects) == 0 {
		t.Fatalf("the removal declares %+v, %v", removal, err)
	}
	for _, effect := range removal.Effects {
		if effect.Location != "machine/witness/root" || effect.Disposition.Reason != reconciliation.RetainedOperatorHost {
			t.Fatalf("the removal declares the effect %+v", effect)
		}
	}
	if result, err := capability.Destroy(t.Context(), execution); result.Outcome != reconciliation.OutcomeFailed || len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != "engine.request-defect" {
		t.Fatalf("destroy of a declared removal = %+v, %v", result, err)
	}
	if observation, err := capability.ObserveRemoval(t.Context(), execution); observation.Effect != reconciliation.EffectUnknown || len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != "engine.request-defect" {
		t.Fatalf("removal observation of a declared removal = %+v, %v", observation, err)
	}
}

func updateExecution(t *testing.T) lifecycle.Execution {
	t.Helper()
	id := Identity{Block: blockID("witness"), Context: "example", Object: "witness"}
	request := Request{Identity: id, Policy: PolicyWithinRelease, Release: "9.8", Version: Version,
		Placement: machine.Placement{Connection: machine.ConnectionSSH, Port: 22, Address: "192.0.2.234", User: "root",
			KnownHostsRef: "witness-host-key", PrivateKeyRef: "witness-admin", Machine: id.Object}}
	data, err := reconciliation.Freeze(request, "provided OS update test")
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

func TestEveryCapabilityDeadlineCoversItsFrozenBudgets(t *testing.T) {
	execution := updateExecution(t)
	capability := New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
		// The role gives the update 30 minutes, Ansible reboot up to two
		// 5-minute waits and final verification 90 seconds.
		minimum := 40*time.Minute + 90*time.Second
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
