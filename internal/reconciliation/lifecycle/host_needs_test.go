package lifecycle

import (
	"context"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func hostColumn(plan reconciliation.Plan, id string) []reconciliation.HostNeed {
	block, _ := plan.Block(id)
	if block.Inverse == nil {
		return nil
	}
	return block.Inverse.Hosts
}

func TestAnUnorderedOnAndOffNeedRefusesPlanPowerConflict(t *testing.T) {
	t.Parallel()
	definitions := []reconciliation.BlockDefinition{
		stagedDefinition("host", reconciliation.StageSubstrates),
		onMachine(stagedDefinition("machine", reconciliation.StageMachines, "host"), "rhel-01"),
		stagedDefinition("storage", reconciliation.StageClusters, "host"),
	}
	h, _ := retiringHarness(t, definitions, []string{"rhel-01"})
	applied := completeApply(t, h)
	for name, run := range map[string]func() error{
		"dry run": func() error {
			_, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName})
			return err
		},
		"destroy": func() error { _, err := destroy(h); return err },
	} {
		err := run()
		if firstCode(err) != "plan.power-conflict" {
			t.Fatalf("%s of an unordered on and off need = %v", name, diagnostics.Of(err))
		}
		if message := diagnostics.Of(err)[0].Message; !strings.Contains(message, "storage") || !strings.Contains(message, "machine") || !strings.Contains(message, "Machine/rhel-01") {
			t.Fatalf("%s refusal = %q, want both steps and the Machine named", name, message)
		}
	}
	if current := currentOperation(t, h); current != applied || len(h.capability.destroys) != 0 {
		t.Fatalf("a power conflict registered %s or removed %v", current, h.capability.destroys)
	}
	h, _ = retiringHarness(t, hostedDefinitions(onMachine(stagedDefinition("machine-z", reconciliation.StageMachines, "host"), "rhel-02")), []string{"rhel-01", "rhel-02"})
	completeApply(t, h)
	if _, err := destroy(h); firstCode(err) != "plan.power-conflict" || !strings.Contains(diagnostics.Of(err)[0].Message, "Machine/rhel-02") || len(h.capability.destroys) != 0 {
		t.Fatalf("an effect running on a host another step removes in no order = %v, removed %v", diagnostics.Of(err), h.capability.destroys)
	}
}

func TestTwoOnNeedsOnOneMachineNeverConflict(t *testing.T) {
	t.Parallel()
	plan, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{
		stagedDefinition("first", reconciliation.StageClusters), stagedDefinition("second", reconciliation.StageClusters),
		stagedDefinition("machine", reconciliation.StageMachines, "first", "second"), stagedDefinition("other", reconciliation.StageMachines),
	})
	if err != nil {
		t.Fatal(err)
	}
	on, off := reconciliation.HostNeed{Machine: "m", Power: reconciliation.PowerOn}, reconciliation.HostNeed{Machine: "m", Power: reconciliation.PowerOff}
	for name, power := range map[string]map[string][]reconciliation.HostNeed{
		"two unordered on needs":            {"first": {on}, "second": {on}},
		"an off need after both on needs":   {"first": {on}, "second": {on}, "machine": {off}},
		"an off and an on need in one step": {"other": {off, on}},
	} {
		if err := refusePowerConflict(plan, power, map[string]string{"machine": "m"}); err != nil {
			t.Errorf("%s refuse %v", name, diagnostics.Of(err))
		}
	}
	if err := refusePowerConflict(plan, map[string][]reconciliation.HostNeed{"first": {on}, "other": {off}}, nil); firstCode(err) != "plan.power-conflict" {
		t.Fatalf("an unordered on and off need = %v", diagnostics.Of(err))
	}
}

func TestAnOnNeedAfterItsMachineIsDeletedRefusesPlanPowerConflict(t *testing.T) {
	t.Parallel()
	plan, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{
		stagedDefinition("machine", reconciliation.StageMachines), stagedDefinition("late", reconciliation.StageClusters, "machine"),
	})
	if err != nil {
		t.Fatal(err)
	}
	power := map[string][]reconciliation.HostNeed{
		"machine": {{Machine: "m", Power: reconciliation.PowerOff}}, "late": {{Machine: "m", Power: reconciliation.PowerOn}}}
	err = refusePowerConflict(plan, power, map[string]string{"machine": "m"})
	if firstCode(err) != "plan.power-conflict" || !strings.Contains(diagnostics.Of(err)[0].Message, "after the step machine deletes or erases it") {
		t.Fatalf("an on need ordered after its Machine's deletion = %v", diagnostics.Of(err))
	}
	if err := refusePowerConflict(plan, power, nil); err != nil {
		t.Fatalf("an on need ordered after an off need that keeps its Machine = %v", diagnostics.Of(err))
	}
}

func stripColumn(t *testing.T, h *harness, id string, strip func(*reconciliation.Inverse)) {
	t.Helper()
	target, digest := path.Join(id, "plan.json"), ""
	republish(t, h, target, target, func(plan *reconciliation.Plan) {
		for index := range plan.Blocks {
			if plan.Blocks[index].Inverse != nil {
				strip(plan.Blocks[index].Inverse)
				if !plan.Blocks[index].Inverse.Stated() {
					plan.Blocks[index].Inverse = nil
				}
			}
		}
		var err error
		if digest, err = plan.Digest(); err != nil {
			t.Fatal(err)
		}
	})
	changeOperation(t, h, id, func(operation *operationstore.Operation) { operation.PlanDigest = digest })
}

func TestARecomputedHostColumnThatDiffersRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	for name, arrange := range map[string]func(*testing.T, *harness, *retiringTestCapability, string){
		"a step this build takes back before the stop": func(_ *testing.T, _ *harness, c *retiringTestCapability, _ string) {
			c.preStop = map[string]bool{"installation": true}
		},
		"a removal an earlier build registered without its power needs": func(t *testing.T, h *harness, _ *retiringTestCapability, id string) {
			stripColumn(t, h, id, func(inverse *reconciliation.Inverse) { inverse.Hosts = nil })
		},
		"a removal an earlier build registered without its influence": func(t *testing.T, h *harness, _ *retiringTestCapability, id string) {
			stripColumn(t, h, id, func(inverse *reconciliation.Inverse) { inverse.Influence = nil })
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, capability := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			requireFired(t, func() error { _, err := destroy(h); return err }())
			registered, _ := durableOperation(t, h)
			if frozen := frozenPlan(t, h, registered.ID); !slices.Contains(hostColumn(frozen, "machine"), reconciliation.HostNeed{Machine: "rhel-01", Power: reconciliation.PowerOff}) {
				t.Fatalf("the removal froze %v for machine, want it off on rhel-01", hostColumn(frozen, "machine"))
			}
			arrange(t, h, capability, registered.ID)
			registered, _ = durableOperation(t, h)
			calls := len(h.capability.calls)
			_, err := destroy(h)
			if firstCode(err) != "destroy.inverse-moved" || len(h.capability.calls) != calls {
				t.Fatalf("a moved host column = %v after calls %v", diagnostics.Of(err), h.capability.calls[calls:])
			}
			reported := diagnostics.Of(err)[0]
			if !strings.Contains(reported.Message, "the step ") || !strings.Contains(reported.Remediation, registered.ID) || !strings.Contains(reported.Remediation, registeredWith(registered.Executable)) {
				t.Fatalf("refusal = %+v, want the step, the removal and its registering build named", reported)
			}
			if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName}); firstCode(err) != "destroy.inverse-moved" {
				t.Fatalf("the dry run of a moved host column = %v", diagnostics.Of(err))
			}
			if after, _ := durableOperation(t, h); after.ID != registered.ID || after.State != registered.State {
				t.Fatalf("the refusal changed the removal from %+v to %+v", registered, after)
			}
		})
	}
}

func TestARetiredStepNeedsNoPowerAndItsMachineNeedsOff(t *testing.T) {
	t.Parallel()
	h, _ := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	requireFired(t, func() error { _, err := destroy(h); return err }())
	removal, _ := durableOperation(t, h)
	frozen := frozenPlan(t, h, removal.ID)
	if storage := hostColumn(frozen, "storage"); len(storage) != 0 {
		t.Fatalf("the retired storage step froze %v, want no power need", storage)
	}
	if block, _ := frozen.Block("storage"); block.Inverse == nil || !slices.Equal(block.Inverse.Influence, []string{"rhel-01"}) {
		t.Fatalf("the storage step froze influence %+v, want rhel-01", block.Inverse)
	}
	if machine := hostColumn(frozen, "machine"); !slices.Equal(machine, []reconciliation.HostNeed{{Machine: "rhel-01", Power: reconciliation.PowerOff}}) {
		t.Fatalf("the machine step froze %v, want rhel-01 off", machine)
	}
}

func TestAStagedDestroysKeptPowerIsTheProjectionOfItsFrozenColumn(t *testing.T) {
	t.Parallel()
	moved := map[string]func(*operationstore.Operation){
		"a kept on Machine recorded off": func(operation *operationstore.Operation) {
			operation.Stage.KeptPower[0].Power = operationstore.PoweredOff
		},
		"a managed kept Machine recorded reachable": func(operation *operationstore.Operation) {
			operation.Stage.KeptPower[0].Power = operationstore.Reachable
		},
		"an extra recorded Machine": func(operation *operationstore.Operation) {
			operation.Stage.KeptPower = append(operation.Stage.KeptPower, operationstore.KeptPower{Block: "zz", Machine: "zz", Power: operationstore.Reachable})
		},
	}
	for name, continued := range map[string]Command{
		"the staged destroy continued":  {Floor: string(reconciliation.StageClusters)},
		"a plain destroy continuing it": {},
	} {
		for change, mutate := range moved {
			t.Run(name+", "+change, func(t *testing.T) {
				cluster := keptOnlineHarness(t, keptOnlineOptions{})
				h := cluster.h
				cluster.failApply(t)
				cluster.storage.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
				if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(reconciliation.StageClusters)}, SkipConfirmation: true}); err == nil {
					t.Fatal("a staged destroy whose step is unknown completed")
				}
				removal, frozen := currentRecord(t, h)
				storage := hostColumn(frozen, "storage")
				for _, machine := range []string{"node-1", "provided-1"} {
					if !slices.Contains(storage, reconciliation.HostNeed{Machine: machine, Power: reconciliation.PowerOn}) {
						t.Fatalf("the staged destroy froze %v for storage, want %s on", storage, machine)
					}
				}
				want := []operationstore.KeptPower{{Block: "node-1", Machine: "node-1", Power: operationstore.PoweredOn}, {Block: "provided-1", Machine: "provided-1", Power: operationstore.Reachable}}
				if !slices.Equal(removal.Stage.KeptPower, want) {
					t.Fatalf("the staged destroy recorded kept power %v, want %v", removal.Stage.KeptPower, want)
				}
				changeOperation(t, h, removal.ID, mutate)
				cluster.machine.on["node-1"] = false
				cluster.storage.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
				before := untouchedOf(h)
				_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Command: continued, SkipConfirmation: true})
				reported := diagnostics.Of(err)
				if firstCode(err) != "destroy.inverse-moved" || !strings.Contains(reported[0].Message, "Machine/node-1") || !strings.Contains(reported[0].Remediation, removal.ID) {
					t.Fatalf("a continuation whose kept power is not its column's projection returned %v", reported)
				}
				before.require(t, h)
				if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName, Command: continued}); firstCode(err) != "destroy.inverse-moved" {
					t.Fatalf("the dry run of a moved kept power = %v (%v)", diagnostics.Of(err), err)
				}
			})
		}
	}
}

func TestAFailedRemovalWithoutItsHostColumnIsReplacedByOneThatFreezesIt(t *testing.T) {
	t.Parallel()
	h, _ := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	requireFired(t, func() error { _, err := destroy(h); return err }())
	failed, _ := durableOperation(t, h)
	stripColumn(t, h, failed.ID, func(inverse *reconciliation.Inverse) { inverse.Hosts, inverse.Influence = nil, nil })
	if failed.State != reconciliation.OperationFailed || len(hostColumn(frozenPlan(t, h, failed.ID), "machine")) != 0 {
		t.Fatalf("seeded removal = %+v", failed)
	}
	result, err := destroy(h)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || result.Receipt.Operation == failed.ID {
		t.Fatalf("replacement = %+v (%v)", result, err)
	}
	if column := hostColumn(frozenPlan(t, h, result.Receipt.Operation), "machine"); !slices.Contains(column, reconciliation.HostNeed{Machine: "rhel-01", Power: reconciliation.PowerOff}) {
		t.Fatalf("the replacement froze %v for machine, want it off on rhel-01", column)
	}
}
