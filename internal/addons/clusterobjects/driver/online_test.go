package driver

import (
	"strings"
	"testing"

	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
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

func TestANamespaceReceiptConsumesDataLossAndNamesEverythingInIt(t *testing.T) {
	program := co.Program{Steps: []co.Step{
		{Kind: "create", Create: &co.ObjectEntry{Ref: namespace}},
		{Kind: "place", Place: &co.PlacementEntry{SecretPlacement: co.SecretPlacement{Namespace: "operator", Name: "pull"}}},
	}}
	removal := OnlineRemoval(program, "cluster/c", "add-on p", "delete", nil)
	if !removal.Reads || len(removal.Consumes) != 1 || removal.Consumes[0] != reconciliation.AuthorizationDataLoss {
		t.Fatalf("a namespace removal consumes %v", removal.Consumes)
	}
	if !strings.Contains(strings.Join(removal.Impacts, "\n"), "delete namespace operator and everything in it") {
		t.Fatalf("impacts %v do not name the namespace's contents", removal.Impacts)
	}
	program.Steps = program.Steps[1:]
	if removal := OnlineRemoval(program, "cluster/c", "add-on p", "delete", nil); len(removal.Consumes) != 0 {
		t.Fatalf("a removal of no namespace consumes %v", removal.Consumes)
	}
}
