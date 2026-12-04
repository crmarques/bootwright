package lifecycle

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

type heldPowerReader struct {
	*powerMachine
	held      map[string]secrets.Material
	lentNames []string
}

func (m *heldPowerReader) StartPower(ctx context.Context, probe Probe) (Quiescence, error) {
	m.held = probe.Material
	m.lentNames = slices.Sorted(maps.Keys(probe.Material))
	return m.powerMachine.StartPower(ctx, probe)
}

func unknownMachineRun(t *testing.T) (*harness, *heldPowerReader, invocation, reconciliation.Block) {
	t.Helper()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	reader := &heldPowerReader{powerMachine: &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Quiescent}}
	reader.secrets = []string{"bmc"}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: reader, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	})
	id := "machine-first-v1-node-a"
	reader.outcomeFor = map[string]Result{id: {Outcome: reconciliation.OutcomeUnknown, Evidence: attemptReceipt}}
	if err := applyOnce(h); err == nil {
		t.Fatal("an apply whose attempt was lost completed")
	}
	reader.outcomeFor = nil
	reader.observations = []Observation{{Effect: reconciliation.EffectUnknown, Evidence: refusedReading}}
	if err := applyOnce(h); err == nil {
		t.Fatal("an apply whose observation was refused completed")
	}
	operation, _ := durableOperation(t, h)
	plan, err := recordsOf(h).ReadPlan(context.Background(), operation.ID)
	if err != nil || len(plan.Blocks) != 1 || plan.Blocks[0].ID != id {
		t.Fatalf("the plan = %+v (%v)", plan, err)
	}
	opened := map[string]map[string]secrets.Material{"bind": {"bmc": versionedValue("password"), "other": versionedValue("unrelated")}}
	run := invocation{
		store: h.service.options.Operations(h.workspace.area, h.workspace.logArea), operation: operation,
		material: stepMaterial{opened: opened, base: "bind", capabilities: h.service.capabilities},
	}
	return h, reader, run, plan.Blocks[0]
}

func TestARecordedMachinePowerReadIsHandedNoEvidenceFromAnUnknownResolution(t *testing.T) {
	t.Parallel()
	h, reader, run, block := unknownMachineRun(t)
	reader.readings = nil
	proof, state, err := h.service.recordedMachinePower(context.Background(), run, Execution{Context: testContextName}, block)
	if err != nil || !state.Settled() || len(reader.readings) != 1 {
		t.Fatalf("the recorded power read = %+v, %v, %d readings", state, err, len(reader.readings))
	}
	if string(proof.Evidence) != string(refusedReading) {
		t.Fatalf("the proof carries %s, want the reading that explains the block", proof.Evidence)
	}
	if handed := reader.readings[0].PreviousEvidence; len(handed) != 0 {
		t.Fatalf("the power read was handed %s from a resolution left unknown", handed)
	}
}

func TestARecordedMachinePowerReadIsLentOnlyItsDeclaredSecretsAndClearsThemOnReturn(t *testing.T) {
	t.Parallel()
	h, reader, run, block := unknownMachineRun(t)
	if _, _, err := h.service.recordedMachinePower(context.Background(), run, Execution{Context: testContextName, Launch: prerequisites.PythonLaunch{}}, block); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(reader.lentNames, []string{"bmc"}) {
		t.Fatalf("the power read was lent %v, want only bmc", reader.lentNames)
	}
	if len(reader.held) != 0 {
		t.Fatalf("the lent map still holds %v after the read returned", slices.Sorted(maps.Keys(reader.held)))
	}
}

func TestAnAdminCredentialExecutionIsHandedNoEvidenceFromAnUnknownResolution(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, capability := adminHarness(t)
	id := "credential-cluster"
	h.capability.outcomeFor = map[string]Result{id: {Outcome: reconciliation.OutcomeUnknown, Evidence: attemptReceipt}}
	if err := applyOnce(h); err == nil {
		t.Fatal("an apply whose attempt was lost completed")
	}
	h.capability.outcomeFor = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown, Evidence: refusedReading}}
	if err := applyOnce(h); err == nil {
		t.Fatal("an apply whose observation was refused completed")
	}
	operation, _ := durableOperation(t, h)
	plan, err := recordsOf(h).ReadPlan(ctx, operation.ID)
	if err != nil || len(plan.Blocks) != 1 || plan.Blocks[0].ID != id {
		t.Fatalf("the plan = %+v (%v)", plan, err)
	}
	var execution Execution
	err = h.workspace.MutateLifecycle(ctx, testContextName, func(tx Transaction) error {
		var built error
		execution, built = h.service.AdminCredentials().adminCredentialExecution(ctx, tx, credentialBasis{operation: operation, plan: plan},
			loginBasis{login: consoleLogin, block: plan.Blocks[0], updater: capability}, map[string]secrets.Material{}, prerequisites.PythonLaunch{})
		return built
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(execution.PreviousEvidence) != 0 {
		t.Fatalf("the credential execution was handed %s from a resolution left unknown", execution.PreviousEvidence)
	}
}
