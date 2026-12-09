package driver

import (
	"errors"
	"strings"
	"testing"

	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func receiptEvidence(t *testing.T, receipts ...co.Receipt) []byte {
	return encoded(t, Evidence{Evidence: co.Evidence{Receipts: receipts, OLM: []co.OLMFacts{}, Dependents: []co.DependentFacts{}, Checks: []co.CheckResult{}, Observations: []co.ObjectObservation{}}, Postcondition: true, Request: "digest", Version: evidenceVersion})
}

var namespace = co.Ref{APIVersion: "v1", Kind: "Namespace", Name: "operator"}

func TestAnAddonWithoutRecordedUIDsRefusesOnlineRemoval(t *testing.T) {
	created := co.Receipt{Ref: namespace, UID: "uid", DesiredDigest: "d", Disposition: "created", Basis: co.Created}
	marked, missing := created, created
	marked.Basis, missing.UID = co.MarkRecovered, ""
	for name, test := range map[string]struct {
		records lifecycle.RemovalRecords
		reason  string
	}{
		"a created receipt":      {lifecycle.RemovalRecords{State: reconciliation.BlockDone, Previous: receiptEvidence(t, created)}, ""},
		"no evidence":            {lifecycle.RemovalRecords{State: reconciliation.BlockDone}, ""},
		"a mark-recovered one":   {lifecycle.RemovalRecords{State: reconciliation.BlockDone, Previous: receiptEvidence(t, created, marked)}, "no recorded uid proves ownership of Namespace operator"},
		"a receipt without uid":  {lifecycle.RemovalRecords{State: reconciliation.BlockDone, Previous: receiptEvidence(t, missing)}, "no recorded uid proves ownership of Namespace operator"},
		"an unsettled apply":     {lifecycle.RemovalRecords{State: reconciliation.BlockUnknown, Previous: receiptEvidence(t, created)}, "its last apply did not settle"},
		"another request's data": {lifecycle.RemovalRecords{State: reconciliation.BlockDone, Previous: []byte(`{}`)}, "its recorded evidence cannot be read"},
	} {
		answer := KeptRefusal(test.records, "digest", evidenceVersion)
		if test.reason == "" && answer.Verdict != lifecycle.KeptAdmitted || test.reason != "" && (answer.Verdict != lifecycle.KeptRefused || !strings.HasPrefix(answer.Reason, test.reason)) {
			t.Errorf("%s: %+v, want %q", name, answer, test.reason)
		}
	}
}

func TestAnOnlineRemovalIsCompletedOnlyWhenEveryReceiptReadsGone(t *testing.T) {
	config := co.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "operator", Name: "settings", Namespaced: true}
	receipts := []co.Receipt{{Ref: namespace, UID: "a"}, {Ref: config, UID: "b"}}
	removal := func(postcondition, unknown bool, removed ...co.Ref) []byte {
		return encoded(t, Evidence{Evidence: co.Evidence{Receipts: []co.Receipt{}, OLM: []co.OLMFacts{}, Dependents: []co.DependentFacts{}, Checks: []co.CheckResult{}, Observations: []co.ObjectObservation{}, Unknown: unknown},
			Postcondition: postcondition, Removed: removed, Retired: true, Request: "digest", Version: evidenceVersion})
	}
	for name, test := range map[string]struct {
		data []byte
		want reconciliation.EffectState
	}{
		"every receipt gone":     {removal(true, false, namespace, config), reconciliation.EffectCompleted},
		"one receipt left":       {removal(false, false, config), reconciliation.EffectPartial},
		"none gone":              {removal(false, false), reconciliation.EffectNoEffect},
		"an unread object":       {removal(false, true, config), reconciliation.EffectUnknown},
		"gone without the proof": {removal(false, false, namespace, config), reconciliation.EffectPartial},
		"an apply's evidence":    {receiptEvidence(t), reconciliation.EffectUnknown},
	} {
		if got, _ := Removed(test.data, receipts, "digest", evidenceVersion); got != test.want {
			t.Errorf("%s = %s, want %s", name, got, test.want)
		}
	}
	if _, err := DecodeEvidence(encoded(t, Evidence{Evidence: co.Evidence{}, Removed: []co.Ref{namespace}, Request: "digest", Version: evidenceVersion}), "digest", evidenceVersion); err == nil {
		t.Fatal("an apply's evidence that names removed objects was admitted")
	}
}

func TestARevertATargetDidNotEnactEndsInItsNamedStop(t *testing.T) {
	policy := co.Ref{APIVersion: "nmstate.io/v1", Kind: "NodeNetworkConfigurationPolicy", Name: "bootwright-node-1"}
	enactment := co.Ref{APIVersion: "nmstate.io/v1beta1", Kind: "NodeNetworkConfigurationEnactment", Name: "node-1.bootwright-node-1"}
	evidence := func(unenacted *co.Unenacted) []byte {
		return encoded(t, Evidence{Evidence: co.Evidence{Receipts: []co.Receipt{}, OLM: []co.OLMFacts{}, Dependents: []co.DependentFacts{}, Checks: []co.CheckResult{}, Observations: []co.ObjectObservation{}, Unenacted: unenacted},
			Retired: true, Request: "digest", Version: evidenceVersion})
	}
	execution := lifecycle.Execution{Block: reconciliation.Block{RequestDigest: "digest"}}
	ran := clusterobjectsRemovalUnproved.Fail("adapter failed", "")
	_, err := Destroyed(execution, lifecycle.RunResult{Evidence: evidence(&co.Unenacted{Object: policy, Enactment: enactment, Subject: "node node-1", Reason: "failure condition Failing (FailedToConfigure)"})}, ran, evidenceVersion)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "clusterobjects.revert-unenacted" || !strings.Contains(reported[0].Message, "node node-1") ||
		!strings.Contains(reported[0].Message, "FailedToConfigure") || !strings.Contains(reported[0].Remediation, "NodeNetworkConfigurationEnactment node-1.bootwright-node-1") {
		t.Fatalf("a revert a node did not enact ends in %+v", reported)
	}
	if _, err := Destroyed(execution, lifecycle.RunResult{Evidence: evidence(nil)}, ran, evidenceVersion); err != ran {
		t.Fatalf("a removal that failed for another cause ends in %v", err)
	}
	if _, err := DecodeEvidence(evidence(&co.Unenacted{Object: policy, Enactment: enactment, Subject: "node node-1; rm", Reason: "x"}), "digest", evidenceVersion); err == nil {
		t.Fatal("evidence naming an unsafe subject was admitted")
	}
}

func TestANamespaceReceiptConsumesDataLossAndNamesEverythingInIt(t *testing.T) {
	program := co.Program{Steps: []co.Step{
		{Kind: "create", Create: &co.ObjectEntry{Ref: namespace}},
		{Kind: "place", Place: &co.PlacementEntry{SecretPlacement: co.SecretPlacement{Namespace: "operator", Name: "pull"}}},
	}}
	removal := OnlineRemoval(program, "cluster/c", "add-on p", "delete", nil)
	if consumed := reconciliation.ConsumedBy(removal.Effects); !removal.Reads || len(consumed) != 1 || consumed[0] != reconciliation.AuthorizationDataLoss {
		t.Fatalf("a namespace removal consumes %v", consumed)
	}
	if !strings.Contains(strings.Join(removal.Impacts, "\n"), "delete namespace operator and everything in it") {
		t.Fatalf("impacts %v do not name the namespace's contents", removal.Impacts)
	}
	program.Steps = program.Steps[1:]
	if consumed := reconciliation.ConsumedBy(OnlineRemoval(program, "cluster/c", "add-on p", "delete", nil).Effects); len(consumed) != 0 {
		t.Fatalf("a removal of no namespace consumes %v", consumed)
	}
}

func TestARevertWhoseTargetLeftEndsInItsNamedStop(t *testing.T) {
	policy := co.Ref{APIVersion: "nmstate.io/v1", Kind: "NodeNetworkConfigurationPolicy", Name: "bootwright-node-1"}
	enactment := co.Ref{APIVersion: "nmstate.io/v1beta1", Kind: "NodeNetworkConfigurationEnactment", Name: "node-1.bootwright-node-1"}
	evidence := func(unenacted *co.Unenacted, retriggered []co.Ref) []byte {
		return encoded(t, Evidence{Evidence: co.Evidence{Receipts: []co.Receipt{}, OLM: []co.OLMFacts{}, Dependents: []co.DependentFacts{}, Checks: []co.CheckResult{}, Observations: []co.ObjectObservation{}, Unenacted: unenacted, Retriggered: retriggered},
			Retired: true, Request: "digest", Version: evidenceVersion})
	}
	execution := lifecycle.Execution{Block: reconciliation.Block{RequestDigest: "digest"}}
	ran := clusterobjectsRemovalUnproved.Fail("adapter failed", "")
	left := &co.Unenacted{Object: policy, Enactment: enactment, Subject: "node node-1", Reason: "failure condition Ignored (NoMatchingNode)", Unmatched: true}
	_, err := Destroyed(execution, lifecycle.RunResult{Evidence: evidence(left, nil)}, ran, evidenceVersion)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "clusterobjects.revert-unmatched" || !strings.Contains(reported[0].Message, "node node-1 no longer matches NodeNetworkConfigurationPolicy bootwright-node-1") ||
		!strings.Contains(reported[0].Remediation, "delete NodeNetworkConfigurationPolicy bootwright-node-1 yourself") {
		t.Fatalf("a revert whose node left the cluster ends in %+v", reported)
	}
	failed := &co.Unenacted{Object: policy, Enactment: enactment, Subject: "node node-1", Reason: "failure condition Failing"}
	_, err = Destroyed(execution, lifecycle.RunResult{Evidence: evidence(failed, []co.Ref{policy})}, ran, evidenceVersion)
	if reported = diagnostics.Of(err); len(reported) != 1 || !strings.Contains(reported[0].Remediation, "apply the revert again") {
		t.Fatalf("a revert failing after its retrigger ends in %+v", reported)
	}
	if _, err := DecodeEvidence(evidence(nil, []co.Ref{{APIVersion: "nmstate.io/v1", Kind: "Node; rm", Name: "x"}}), "digest", evidenceVersion); err == nil {
		t.Fatal("evidence naming an unsafe retriggered object was admitted")
	}
}

func TestRemovalReportsOnlyWhatTheFrozenReceiptsProve(t *testing.T) {
	created := co.Receipt{Ref: namespace, UID: "uid", DesiredDigest: "d", Disposition: "created", Basis: co.Created}
	execution := lifecycle.Execution{Block: reconciliation.Block{RequestDigest: "digest"}, PreviousEvidence: receiptEvidence(t, created)}
	result := func(postcondition bool, gone ...co.Ref) lifecycle.RunResult {
		return lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: encoded(t, Evidence{
			Evidence:      co.Evidence{Receipts: []co.Receipt{}, OLM: []co.OLMFacts{}, Dependents: []co.DependentFacts{}, Checks: []co.CheckResult{}, Observations: []co.ObjectObservation{}},
			Postcondition: postcondition, Removed: gone, Retired: true, Request: "digest", Version: evidenceVersion,
		})}
	}
	settled := result(true, namespace)
	if removed, err := Destroyed(execution, settled, nil, evidenceVersion); err != nil || removed.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("proved removal = %+v (%v)", removed, err)
	}
	for _, run := range []lifecycle.RunResult{result(false), {Outcome: reconciliation.OutcomeUnknown, Evidence: settled.Evidence}} {
		removed, err := Destroyed(execution, run, nil, evidenceVersion)
		if removed.Outcome != reconciliation.OutcomeUnknown || err == nil {
			t.Fatalf("unproved removal = %+v (%v)", removed, err)
		}
	}
	if seen, err := RemovalObserved(execution, settled, nil, evidenceVersion); err != nil || seen.Effect != reconciliation.EffectCompleted {
		t.Fatalf("proved observation = %+v (%v)", seen, err)
	}
	cause := errors.New("adapter unavailable")
	if seen, err := RemovalObserved(execution, settled, cause, evidenceVersion); !errors.Is(err, cause) || seen.Effect != reconciliation.EffectUnknown {
		t.Fatalf("unavailable observation = %+v (%v)", seen, err)
	}
	execution.PreviousEvidence = []byte(`{}`)
	if seen, err := RemovalObserved(execution, settled, nil, evidenceVersion); err != nil || seen.Effect != reconciliation.EffectUnknown {
		t.Fatalf("unreadable apply proof yielded %+v (%v)", seen, err)
	}
}
