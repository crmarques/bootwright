package vsphere

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestTheVSphereMachineExplainsEachEvidenceItsObservationReadsUnknown(t *testing.T) {
	r, e, obs := fixture(t)
	with := func(change func(*Evidence)) json.RawMessage {
		evidence := obs
		evidence.Disks = append([]Disk(nil), obs.Disks...)
		if change != nil {
			change(&evidence)
		}
		data, _ := json.Marshal(evidence)
		return data
	}
	subject := "the vSphere VM " + r.Folder + "/" + r.Name + " on vCenter " + r.Server
	for _, tc := range []struct {
		name     string
		verb     reconciliation.Verb
		evidence json.RawMessage
		cause    lifecycle.UnknownKind
		explains bool
	}{
		{name: "nothing answered", verb: reconciliation.Apply, cause: lifecycle.UnknownUnanswered, explains: true},
		{name: "undecodable", verb: reconciliation.Apply, evidence: json.RawMessage(`"x"`), cause: lifecycle.UnknownUndecodable, explains: true},
		{name: "another request", verb: reconciliation.Apply, evidence: with(func(o *Evidence) { o.Request = strings.Repeat("b", 64) }), cause: lifecycle.UnknownForeign, explains: true},
		{name: "a foreign VM", verb: reconciliation.Apply, evidence: with(func(o *Evidence) { o.Foreign = true }), cause: lifecycle.UnknownForeign, explains: true},
		{name: "an unanswered vCenter", verb: reconciliation.Apply, evidence: with(func(o *Evidence) { o.Answered = false }), cause: lifecycle.UnknownUnanswered, explains: true},
		{name: "an unidentified vCenter", verb: reconciliation.Apply, evidence: with(func(o *Evidence) { o.VCenterUUID = "x" }), cause: lifecycle.UnknownContradictory, explains: true},
		{name: "a drifted marker", verb: reconciliation.Apply, evidence: with(func(o *Evidence) { o.Owner = r.Owner + "-other:" + operationID }), cause: lifecycle.UnknownDriftedFrozen, explains: true},
		{name: "a drifted power state", verb: reconciliation.Apply, evidence: with(func(o *Evidence) { o.Postcondition, o.Power = false, "poweredOn" }), cause: lifecycle.UnknownDriftedFrozen, explains: true},
		{name: "a disk set short of the request", verb: reconciliation.Apply, evidence: with(func(o *Evidence) { o.Disks = o.Disks[:1] }), cause: lifecycle.UnknownDriftedFrozen, explains: true},
		{name: "removal of an unproved VM", verb: reconciliation.Destroy, evidence: with(func(o *Evidence) { o.Owner = "" }), cause: lifecycle.UnknownDriftedFrozen, explains: true},
		{name: "present", verb: reconciliation.Apply, evidence: with(nil)},
		{name: "partial", verb: reconciliation.Apply, evidence: with(func(o *Evidence) { o.Postcondition = false })},
		{name: "absent", verb: reconciliation.Destroy, evidence: with(func(o *Evidence) {
			*o = Evidence{Request: obs.Request, Answered: true, Postcondition: true, Absent: true, VCenterUUID: obs.VCenterUUID, Disks: []Disk{}}
		})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, explains := MachineCapability{}.Unresolved(tc.verb, e.Block, tc.evidence, nil)
			if explains != tc.explains || got.Cause != tc.cause {
				t.Fatalf("%+v explains=%v, want %s explains=%v", got, explains, tc.cause, tc.explains)
			}
			if explains && (got.Subject != subject || !strings.Contains(got.Reason, subject) || got.Remedy == "") {
				t.Fatalf("subject, reason or remedy: %+v", got)
			}
		})
	}
	if _, explains := (MachineCapability{}).Unresolved(reconciliation.Apply, reconciliation.Block{}, nil, nil); explains {
		t.Fatal("an undecodable request was explained")
	}
	reasons := map[string]bool{}
	for _, evidence := range []json.RawMessage{nil, json.RawMessage(`"x"`), with(func(o *Evidence) { o.Foreign = true }), with(func(o *Evidence) { o.Answered = false }), with(func(o *Evidence) { o.Owner = r.Owner + "-other:" + operationID }), with(func(o *Evidence) { o.Disks = o.Disks[:1] })} {
		got, _ := MachineCapability{}.Unresolved(reconciliation.Apply, e.Block, evidence, nil)
		reasons[got.Reason] = true
	}
	if len(reasons) != 6 {
		t.Fatalf("reasons collapse: %v", reasons)
	}
}

func TestTheVSphereObservationHandsRefusedEvidenceToTheEngine(t *testing.T) {
	_, e, obs := fixture(t)
	for name, change := range map[string]func(*Evidence){
		"a foreign VM":           func(o *Evidence) { o.Foreign = true },
		"an unanswered vCenter":  func(o *Evidence) { o.Answered = false },
		"another request":        func(o *Evidence) { o.Request = strings.Repeat("b", 64) },
		"an unidentified server": func(o *Evidence) { o.VCenterUUID = "x" },
	} {
		runner := &fakeRunner{e: obs}
		change(&runner.e)
		wire, _ := json.Marshal(runner.e)
		c := NewMachine(runner)
		got, err := c.Observe(t.Context(), e)
		if err != nil || got.Effect != reconciliation.EffectUnknown || string(got.Evidence) != string(wire) {
			t.Errorf("%s: Observe %+v %v", name, got, err)
		}
		e.PreviousEvidence, _ = json.Marshal(obs)
		got, err = c.ObserveRemoval(t.Context(), e)
		e.PreviousEvidence = nil
		if err != nil || got.Effect != reconciliation.EffectUnknown || string(got.Evidence) != string(wire) {
			t.Errorf("%s: ObserveRemoval %+v %v", name, got, err)
		}
	}
	t.Run("a receipt that differs from the original stays a failure", func(t *testing.T) {
		held, _ := json.Marshal(obs)
		e.PreviousEvidence = held
		runner := &fakeRunner{e: obs}
		runner.e.MoRef = "vm-19"
		if _, err := NewMachine(runner).Observe(t.Context(), e); err == nil {
			t.Fatal("a substituted VM read as observed")
		}
	})
}
