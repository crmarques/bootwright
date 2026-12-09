package vsphere

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type scriptedRunner struct {
	answers []Evidence
	calls   []lifecycle.RunRequest
}

func (s *scriptedRunner) Run(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
	s.calls = append(s.calls, r)
	answer := s.answers[0]
	if len(s.answers) > 1 {
		s.answers = s.answers[1:]
	}
	data, _ := json.Marshal(answer)
	return lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: data}, nil
}

func intentOf(r Request) Intent {
	return Intent{Block: r.Identity.Block, Datacenter: "datacenter-3", EventSince: EventSince{Key: 4200, Time: "2026-01-02T12:03:05Z"}, Folder: "group-v7",
		Name: r.Name, Owner: r.Owner + ":" + operationID, Source: "create", VCenterUUID: "00000000-0000-4000-a000-000000000001"}
}

func TestTheApplyPublishesItsIntentBeforeItsFirstVCenterCall(t *testing.T) {
	r, e, obs := fixture(t)
	e.Attempt = 1
	var recorded []json.RawMessage
	e.Prepare = func(_ context.Context, data json.RawMessage) error {
		recorded = append(recorded, data)
		return nil
	}
	runner := &scriptedRunner{answers: []Evidence{obs}}
	if _, err := NewMachine(runner).Apply(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	call := runner.calls[0]
	if call.Prepare == nil || !call.PrepareRequired {
		t.Fatalf("the first apply does not require its intent before a changed completion: %+v", call)
	}
	if err := call.Prepare(t.Context(), mustJSON(t, intentOf(r))); err != nil || len(recorded) != 1 {
		t.Fatalf("a valid intent was not recorded: %v", err)
	}
	foreign := intentOf(r)
	foreign.Owner = r.Owner + ":another-apply"
	for _, bad := range []any{foreign, Intent{}, map[string]any{"name": r.Name, "extra": true}} {
		if err := call.Prepare(t.Context(), mustJSON(t, bad)); err == nil || len(recorded) != 1 {
			t.Fatalf("intent %+v was recorded", bad)
		}
	}
	e.ApplyPreparations = []json.RawMessage{mustJSON(t, intentOf(r))}
	e.PreviousEvidence = mustJSON(t, obs)
	for _, operation := range []func(context.Context, lifecycle.Execution) (lifecycle.Result, error){NewMachine(runner).Apply, NewMachine(runner).Destroy} {
		calls := len(runner.calls)
		_, _ = operation(t.Context(), e)
		if call := runner.calls[calls]; call.PrepareRequired || call.Operation == "destroy" && call.Prepare != nil ||
			call.MaterialValues["intents"] != string(mustJSON(t, []Intent{intentOf(r)})) {
			t.Fatalf("%s run: required %v, intents %s", call.Operation, call.PrepareRequired, call.MaterialValues["intents"])
		}
	}
	e.ApplyPreparations = []json.RawMessage{mustJSON(t, foreign)}
	calls := len(runner.calls)
	if _, err := NewMachine(runner).Apply(t.Context(), e); err == nil || len(runner.calls) != calls {
		t.Fatalf("a foreign recorded intent reached the adapter: %v", err)
	}
}

// C03-F01: an apply killed after its intent and before any evidence leaves a
// destroy only the intent; it still finds, proves and removes the VM.
func TestARemovalFromTheIntentAloneTakesBackTheVM(t *testing.T) {
	r, e, obs := fixture(t)
	creating := obs
	creating.Postcondition = false
	absent := Evidence{Request: obs.Request, VCenterUUID: obs.VCenterUUID, VMHome: obs.VMHome, StagingDatastoreRef: obs.StagingDatastoreRef,
		Answered: true, Absent: true, Postcondition: true, Disks: []Disk{}}
	runner := &scriptedRunner{answers: []Evidence{creating, absent}}
	capability := NewMachine(runner)
	fresh := lifecycle.Execution{Context: e.Context, ApplyOperation: e.ApplyOperation, ApplyRegistered: e.ApplyRegistered, Block: e.Block,
		ApplyPreparations: []json.RawMessage{mustJSON(t, intentOf(r))}}
	observed, err := capability.ObserveRemoval(t.Context(), fresh)
	if err != nil || observed.Effect != reconciliation.EffectPartial || runner.calls[0].Operation != "observe" || runner.calls[0].MaterialValues["pinned"] != "{}" {
		t.Fatalf("the removal reading from the intent alone: %+v (%v)", observed, err)
	}
	fresh.PreviousEvidence = observed.Evidence
	if _, err := capability.Destroy(t.Context(), fresh); err != nil || runner.calls[1].Operation != "destroy" || runner.calls[1].MaterialValues["pinned"] != string(observed.Evidence) {
		t.Fatalf("the VM found from the intent was not removed: %v", diagnostics.Of(err))
	}
	fresh.ApplyPreparations, fresh.PreviousEvidence = nil, nil
	if _, err := capability.ObserveRemoval(t.Context(), fresh); err == nil || len(runner.calls) != 2 {
		t.Fatalf("a removal with neither evidence nor intent read vCenter: %v", err)
	}
}

func TestTheRemovalUnfinishedReadingAcceptsOwnedCreatingEvidence(t *testing.T) {
	r, e, obs := fixture(t)
	creating := obs
	creating.Postcondition = false
	reading := MachineCapability{}.mutation().Reading(r, e.Block.RequestDigest)
	if effect, err := lifecycle.ReadEffect(reading, reconciliation.Destroy, mustJSON(t, creating)); err != nil || effect != reconciliation.EffectPartial {
		t.Fatalf("owned creating evidence reads %s (%v)", effect, err)
	}
	creating.Owner = "another:" + operationID
	if effect, _ := lifecycle.ReadEffect(reading, reconciliation.Destroy, mustJSON(t, creating)); effect != reconciliation.EffectUnknown {
		t.Fatalf("a creating VM of another owner reads %s", effect)
	}
}

func TestAnInFlightCreationKeepsTheRemovalUnknown(t *testing.T) {
	r, e, obs := fixture(t)
	inFlight := Evidence{Request: obs.Request, VCenterUUID: obs.VCenterUUID, Answered: true, InFlight: true, Disks: []Disk{}}
	runner := &scriptedRunner{answers: []Evidence{inFlight}}
	fresh := lifecycle.Execution{Context: e.Context, ApplyOperation: e.ApplyOperation, ApplyRegistered: e.ApplyRegistered, Block: e.Block,
		ApplyPreparations: []json.RawMessage{mustJSON(t, intentOf(r))}}
	for _, observe := range []func(context.Context, lifecycle.Execution) (lifecycle.Observation, error){NewMachine(runner).ObserveRemoval, NewMachine(runner).Observe} {
		observed, _ := observe(t.Context(), fresh)
		if observed.Effect != reconciliation.EffectUnknown || observed.Unknown == nil || observed.Unknown.Kind != lifecycle.UnknownInFlight {
			t.Fatalf("an in-flight creation reads %+v", observed)
		}
	}
	if q, err := NewMachine(runner).Quiescent(t.Context(), lifecycle.Probe{ApplyOperation: e.ApplyOperation, Context: e.Context, Block: e.Block}); err != nil || q.State != lifecycle.Unproved {
		t.Fatalf("an in-flight creation is quiescent: %+v", q)
	}
	if explained, ok := (MachineCapability{}).Unresolved(reconciliation.Destroy, e.Block, mustJSON(t, inFlight), nil); !ok || !strings.Contains(explained.Reason, "in flight") {
		t.Fatalf("in-flight evidence explained as %+v", explained)
	}
}

func TestARefusedApplyAfterIdentityRecordsItsLastProvedEvidence(t *testing.T) {
	_, e, obs := fixture(t)
	refused := obs
	refused.Postcondition, refused.Refusal = false, "VM interface binding drifted"
	runner := &scriptedRunner{answers: []Evidence{refused}}
	result, err := NewMachine(runner).Apply(t.Context(), e)
	found := diagnostics.Of(err)
	if len(found) != 1 || found[0].Code != unproved.Code || !strings.Contains(found[0].Message, "interface binding drifted") || result.Outcome != reconciliation.OutcomeUnknown {
		t.Fatalf("a refusal after identity: %+v (%s)", found, result.Outcome)
	}
	held, err := decode(result.Evidence, e.Block.RequestDigest)
	if err != nil || held.Refusal != "" || !held.Owned || held.MoRef != obs.MoRef || len(held.Disks) != 2 {
		t.Fatalf("the attempt did not record the last proved VM: %s (%v)", result.Evidence, err)
	}
	unprovable := refused
	unprovable.Disks = nil
	runner.answers = []Evidence{unprovable}
	if result, err := NewMachine(runner).Apply(t.Context(), e); err == nil || len(result.Evidence) != 0 {
		t.Fatalf("an unproved disk set was recorded: %s", result.Evidence)
	}
	runner.answers = []Evidence{refused}
	observed, err := NewMachine(runner).Observe(t.Context(), e)
	if err != nil || observed.Effect != reconciliation.EffectPartial {
		t.Fatalf("an observation refused after identity reads %+v (%v)", observed, err)
	}
	ready := e
	ready.PreviousEvidence = mustJSON(t, obs)
	runner.answers = []Evidence{refused}
	if result, err := NewMachine(runner).Apply(t.Context(), ready); err == nil || len(result.Evidence) != 0 {
		t.Fatalf("a refusal over a ready receipt replaced it with creating evidence: %s (%v)", result.Evidence, err)
	}
}

func TestEveryRecordedIntentReachesTheAdapterAsTheEarliestOne(t *testing.T) {
	r, e, _ := fixture(t)
	var preparations []json.RawMessage
	for key := int64(5000); key >= 4200; key -= 8 {
		intent := intentOf(r)
		intent.EventSince.Key = key
		preparations = append(preparations, mustJSON(t, intent))
	}
	intents, err := recordedIntents(preparations, r, e.ApplyOperation)
	if err != nil || len(intents) != 1 || intents[0] != intentOf(r) {
		t.Fatalf("101 attempts' intents hand %+v (%v)", intents, err)
	}
	moved := intentOf(r)
	moved.VCenterUUID = "00000000-0000-4000-a000-000000000002"
	if _, err := recordedIntents(append(preparations, mustJSON(t, moved)), r, e.ApplyOperation); err == nil {
		t.Fatal("intents naming two vCenters were folded into one")
	}
	if intents, err := recordedIntents(nil, r, e.ApplyOperation); err != nil || len(intents) != 0 {
		t.Fatalf("no intent hands %+v (%v)", intents, err)
	}
}

func TestTheQuiescenceProbeReadsTheApplysIntent(t *testing.T) {
	r, e, obs := fixture(t)
	inFlight := Evidence{Request: obs.Request, VCenterUUID: obs.VCenterUUID, Answered: true, InFlight: true, Disks: []Disk{}}
	runner := &scriptedRunner{answers: []Evidence{inFlight}}
	probe := lifecycle.Probe{ApplyOperation: e.ApplyOperation, Context: e.Context, Block: e.Block, ApplyPreparations: []json.RawMessage{mustJSON(t, intentOf(r))}}
	if _, err := NewMachine(runner).Quiescent(t.Context(), probe); err != nil || runner.calls[0].MaterialValues["intents"] != string(mustJSON(t, []Intent{intentOf(r)})) {
		t.Fatalf("the probe handed intents %q (%v)", runner.calls[0].MaterialValues["intents"], err)
	}
}

func TestAnUnreadHistoryNamesItsStop(t *testing.T) {
	r, e, _ := fixture(t)
	runner := &scriptedRunner{answers: []Evidence{{}}}
	e.ApplyPreparations = []json.RawMessage{mustJSON(t, intentOf(r))}
	_, _ = NewMachine(runner).Observe(t.Context(), e)
	found := diagnostics.Of(runner.calls[0].Refusals["history-unread"])
	if len(found) != 1 || found[0].Code != historyUnread.Code || !strings.Contains(found[0].Remediation, "System.View") {
		t.Fatalf("the unread history refusal is %+v", found)
	}
}

func TestAMachineNoApplyCreatedIsQuiescentWithoutAVCenterRead(t *testing.T) {
	_, e, obs := fixture(t)
	runner := &scriptedRunner{answers: []Evidence{obs}}
	q, err := NewMachine(runner).StartPower(t.Context(), lifecycle.Probe{Admission: true, Context: e.Context, Block: e.Block})
	if err != nil || q.State != lifecycle.Quiescent || len(runner.calls) != 0 {
		t.Fatalf("the entry power read of a Machine no apply created = %+v (%v), %d vCenter runs", q, err, len(runner.calls))
	}
}
