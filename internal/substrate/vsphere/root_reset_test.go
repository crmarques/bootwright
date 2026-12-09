package vsphere

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const resetRemoval = "op-cccccccccccccccccccccccccccccccc"

func resetFixture(t *testing.T) (lifecycle.RootReset, Request, Evidence) {
	t.Helper()
	r, e, held := fixture(t)
	r.Template = ""
	data, err := r.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	e.Block.Request, e.Block.ContentDigest, e.PreviousEvidence = data, ContentDigest(), mustMarshal(held)
	return lifecycle.RootReset{Execution: e, Removal: resetRemoval, Step: "machines"}, r, held
}

func resealedFrom(held Evidence, mark string) Evidence {
	observed := held
	observed.Disks = slices.Clone(held.Disks)
	observed.Disks[0] = Disk{Name: "root", Key: 2002, Backing: RootResetBacking(held.VMHome, mark), UUID: strings.Repeat("c", 32), Datastore: held.Disks[0].Datastore}
	observed.RootReset = mark
	return observed
}

func recordedFrom(held Evidence, mark string) []byte {
	after := held
	after.Disks, after.RootReset = resealedFrom(held, mark).Disks, mark
	return mustMarshal(after)
}

func TestTheRootResetFileIsDerivedFromTheMarkInsideTheVMHome(t *testing.T) {
	first, other := RootResetBacking("[store] node/node.vmx", resetRemoval+"/machines"), RootResetBacking("[store] node/node.vmx", resetRemoval+"/other")
	if !strings.HasPrefix(first, "[store] node/root-") || !strings.HasSuffix(first, ".vmdk") || len(first) != len("[store] node/root-.vmdk")+32 || first == other {
		t.Fatalf("the root reset files read %q and %q", first, other)
	}
	if shared := RootResetBacking("[ds] node/node.vmx", "op-"+strings.Repeat("a", 32)+"/machines"); shared != "[ds] node/root-c503831ddd1cec10a6201551aa483d5e.vmdk" {
		t.Fatalf("the root reset file %q differs from the one the adapter creates", shared)
	}
	if RootResetBacking("node.vmx", resetRemoval+"/machines") != "" {
		t.Fatal("a VM home without a folder names a root reset file")
	}
}

// Only the Machine's evidence the engine recorded makes a reset root the
// Machine's own; a VM that claims a reset through its own options, with a
// well-formed mark and a reseal of its receipt, is a changed disk.
func TestAVMsOwnClaimOfARootResetIsNeverOwnership(t *testing.T) {
	reset, r, held := resetFixture(t)
	mark := reset.Removal + "/" + reset.Step
	owner := r.Owner + ":" + operationID
	for name, claimed := range map[string]Evidence{
		"sealed mark":  resealedFrom(held, mark),
		"pending mark": func() Evidence { e := resealedFrom(held, mark); e.RootReset = mark + ":pending"; return e }(),
		"foreign file": func() Evidence {
			e := resealedFrom(held, mark)
			e.Disks[0].Backing = "[store] other/other.vmdk"
			return e
		}(),
	} {
		if sameReceipt(r, held, claimed, owner) == nil {
			t.Errorf("a VM claiming a root reset with a %s passes as the Machine's own", name)
		}
	}
	recorded, err := decode(recordedFrom(held, mark), held.Request)
	if err != nil {
		t.Fatal(err)
	}
	if err := sameReceipt(r, recorded, resealedFrom(held, mark), owner); err != nil {
		t.Fatalf("the root reset the engine recorded is not the Machine's own: %v", err)
	}
	execution := reset.Execution
	execution.PreviousEvidence = recordedFrom(held, mark)
	if observed, err := NewMachine(&fakeRunner{e: resealedFrom(held, mark)}).Observe(t.Context(), execution); err != nil || observed.Effect == reconciliation.EffectUnknown {
		t.Fatalf("the observation of a recorded reset Machine = %+v (%v)", observed, err)
	}
}

func TestARootResetRefusesAMachineOfAnotherContract(t *testing.T) {
	reset, _, _ := resetFixture(t)
	capability := NewMachine(&fakeRunner{})
	if refusal := capability.RootResetRefusal(reset.Block); refusal != "" {
		t.Fatalf("this build's Machine refuses its root reset: %s", refusal)
	}
	other := reset
	other.Block.ContentDigest = strings.Repeat("e", 64)
	if capability.RootResetRefusal(other.Block) == "" {
		t.Fatal("a Machine of another contract is admitted to the root reset")
	}
	runner := &fakeRunner{}
	if _, _, err := NewMachine(runner).ResetRootDisk(t.Context(), other); err == nil || len(runner.calls) != 0 {
		t.Fatalf("the reset of another contract's Machine ran %d times (%v)", len(runner.calls), err)
	}
	cloned, templated, _ := fixture(t)
	cloned.Template = "/dc/vm/templates/linux"
	data, err := cloned.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	templated.Block.Request, templated.Block.ContentDigest = data, ContentDigest()
	if !strings.Contains(capability.RootResetRefusal(templated.Block), "template") {
		t.Fatal("a Machine cloned from a template is admitted to a blank root")
	}
}

func TestTheRootResetEffectNeedsTheMarkThePowerOffAndTheResealedRoot(t *testing.T) {
	reset, r, held := resetFixture(t)
	mark := reset.Removal + "/" + reset.Step
	if effect := RootResetEffect(resealedFrom(held, mark), r, held, mark); effect != reconciliation.EffectCompleted {
		t.Fatalf("a resealed root under the mark reads %s", effect)
	}
	cases := map[string]struct {
		change func(*Evidence)
		want   reconciliation.EffectState
	}{
		"another step":      {func(e *Evidence) { e.RootReset = resetRemoval + "/other" }, reconciliation.EffectNoEffect},
		"pending":           {func(e *Evidence) { e.RootReset = mark + ":pending" }, reconciliation.EffectNoEffect},
		"running":           {func(e *Evidence) { e.Power = "poweredOn" }, reconciliation.EffectNoEffect},
		"unsealed":          {func(e *Evidence) { e.Postcondition = false }, reconciliation.EffectNoEffect},
		"old root":          {func(e *Evidence) { e.Disks[0] = held.Disks[0] }, reconciliation.EffectNoEffect},
		"foreign file":      {func(e *Evidence) { e.Disks[0].Backing = "[store] other/other.vmdk" }, reconciliation.EffectNoEffect},
		"another step file": {func(e *Evidence) { e.Disks[0].Backing = RootResetBacking(held.VMHome, resetRemoval+"/other") }, reconciliation.EffectNoEffect},
		"changed data disk": {func(e *Evidence) { e.Disks[1].Key = 2009 }, reconciliation.EffectNoEffect},
		"another VM":        {func(e *Evidence) { e.InstanceUUID = "00000000-0000-4000-a000-000000000009" }, reconciliation.EffectUnknown},
		"unanswered":        {func(e *Evidence) { e.Answered = false }, reconciliation.EffectUnknown},
		"another owner":     {func(e *Evidence) { e.Owner = r.Owner + ":op-other" }, reconciliation.EffectUnknown},
	}
	for name, tc := range cases {
		observed := resealedFrom(held, mark)
		tc.change(&observed)
		if effect := RootResetEffect(observed, r, held, mark); effect != tc.want {
			t.Errorf("%s reads %s, want %s", name, effect, tc.want)
		}
	}
}

func TestARootResetRunsTheMachineUnderItsMarkWithTheApplyReceipt(t *testing.T) {
	reset, _, held := resetFixture(t)
	mark := reset.Removal + "/" + reset.Step
	var published [][]byte
	reset.Record = func(_ context.Context, evidence json.RawMessage) error {
		published = append(published, evidence)
		return nil
	}
	runner := &fakeRunner{e: resealedFrom(held, mark)}
	outcome, effect, err := NewMachine(runner).ResetRootDisk(t.Context(), reset)
	if err != nil || effect != reconciliation.EffectCompleted || outcome != reconciliation.OutcomeChanged || len(runner.calls) != 1 {
		t.Fatalf("the reset = %s %s (%v), %d runs", outcome, effect, err, len(runner.calls))
	}
	if len(published) != 1 || string(published[0]) != string(recordedFrom(held, mark)) {
		t.Fatalf("the reset recorded %s, want the Machine's evidence after it", published)
	}
	run := runner.calls[0]
	if run.Operation != RootResetOperation || run.MaterialValues["rootReset"] != reset.Removal || run.MaterialValues["rootResetStep"] != reset.Step ||
		run.MaterialValues["pinned"] != string(reset.PreviousEvidence) || run.MaterialValues["operation"] != operationID {
		t.Fatalf("the reset ran %s with %v", run.Operation, run.MaterialValues)
	}
	recorded := reset
	recorded.Recorded = published[0]
	if effect, err := NewMachine(runner).ObserveRootDisk(t.Context(), recorded); err != nil || effect != reconciliation.EffectCompleted || runner.calls[1].Operation != "observe" || len(published) != 1 {
		t.Fatalf("the reading of the recorded reset = %s (%v), %d records", effect, err, len(published))
	}
	if outcome, effect, err := NewMachine(runner).ResetRootDisk(t.Context(), recorded); err != nil || effect != reconciliation.EffectCompleted ||
		outcome != reconciliation.OutcomeUnchanged || runner.calls[2].Operation != "observe" || len(published) != 1 {
		t.Fatalf("repeating the recorded reset = %s %s (%v), %d records", outcome, effect, err, len(published))
	}
	swapped := recorded
	swapped.Recorded = recordedFrom(held, reset.Removal+"/other")
	if _, effect, err := NewMachine(runner).ResetRootDisk(t.Context(), swapped); err == nil || effect == reconciliation.EffectCompleted || len(published) != 1 {
		t.Fatalf("a root other than the one the step recorded reads %s (%v)", effect, err)
	}
	runner.calls = runner.calls[:2]
	creating := reset
	unready := held
	unready.Postcondition = false
	creating.PreviousEvidence = mustMarshal(unready)
	if _, _, err := NewMachine(runner).ResetRootDisk(t.Context(), creating); err == nil || len(runner.calls) != 2 {
		t.Fatalf("a Machine its apply never proved ready had its root reset (%v)", err)
	}
}

func TestTheMachineContractNamesItsRootReset(t *testing.T) {
	contract := MachineCapability{}.Contract()
	if !slices.Contains(contract.Faces, capability.RootReset) || contract.NoRootReset != "" ||
		contract.RootReset != (capability.Identity{Implementation: RootResetImplementation, ContentDigest: RootResetContentDigest()}) {
		t.Fatalf("the vSphere Machine contract = %+v", contract)
	}
}
