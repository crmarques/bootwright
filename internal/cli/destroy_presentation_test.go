package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A destroy's plan closes by naming the Machines it proves stopped after the
// prompt, before the authorization it requires, so the operator stops them
// before confirming.
func TestADestroyPlanTextNamesTheMachinesToStopFirst(t *testing.T) {
	result := previewResult()
	result.Verb, result.Receipt.Next = "destroy", "destroy"
	result.Steps = []lifecycle.PlanStep{
		{ID: "machine-rhel-01", Description: "remove the machine rhel-01", Stage: "machines", State: "pending", Consumes: []string{"data-loss"}},
		{ID: "machine-rhel-02", Description: "remove the machine rhel-02", Stage: "machines", State: "pending"},
	}
	result.PowerOff = []string{"rhel-01", "rhel-02"}
	result.AuthorizationSteps = []int{1}
	var out bytes.Buffer
	if err := writeLifecyclePlan(&out, result); err != nil {
		t.Fatal(err)
	}
	if want := "\n    Power off before running  rhel-01, rhel-02\n    Requires                  --authorize data-loss (step 1)\noperation: "; !strings.Contains(out.String(), want) {
		t.Fatalf("plan text = %q, missing %q", out.String(), want)
	}
	out.Reset()
	if err := writeLifecyclePlan(&out, previewResult()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Power off before running") {
		t.Fatalf("a plan that stops nothing named Machines to stop: %q", out.String())
	}
}

// Each destroy step states its inverse beside its impacts: what it keeps, the
// steps it leaves with and why it has nothing to take back, in text and JSON.
func TestADestroyPlanStatesEachStepsInverse(t *testing.T) {
	result := previewResult()
	result.Verb = "destroy"
	result.Steps = []lifecycle.PlanStep{
		{ID: "ceph-cluster-lab", Description: "remove Ceph cluster lab", Stage: "storage", State: "pending", Impacts: []string{"remove Ceph cluster lab"}, LeavesWith: []string{"machine-rhel-01", "machine-rhel-02"},
			Survivors: []lifecycle.Survivor{{Machine: "arbiter"}, {Machine: "witness", RemovedBy: "ceph-cluster-lab"}}},
		{ID: "os-hostname-rhel-01", Description: "retain the hostname of rhel-01", Stage: "machines", State: "pending", Retains: []string{"the hostname of rhel-01"}},
		{ID: "substrate-host-kv", Description: "release the proof of the host cluster", Stage: "machines", State: "pending", Nothing: "its apply only proved the host cluster"},
		{ID: "machine-bm-01", Description: "release bm-01", Stage: "machines", State: "pending", Retains: []string{"bm-01, which its operator owns"}, Basis: "declared"},
	}
	var out bytes.Buffer
	if err := writeLifecyclePlan(&out, result); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"      remove Ceph cluster lab\n      leaves with machine-rhel-01, machine-rhel-02\n      on surviving arbiter (left)\n      on surviving witness (removed by ceph-cluster-lab)\n", "      keeps the hostname of rhel-01\n", "      nothing to take back: its apply only proved the host cluster\n", "      keeps bm-01, which its operator owns\n      settled by declaration: runs no adapter, lends nothing\n"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("plan text = %q, missing %q", out.String(), want)
		}
	}
	encoded, err := json.Marshal(displayPlanSteps(result.Steps))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"leavesWith":["machine-rhel-01","machine-rhel-02"]`, `"retains":["the hostname of rhel-01"]`, `"nothing":"its apply only proved the host cluster"`, `"survivors":[{"machine":"arbiter"},{"machine":"witness","removedBy":"ceph-cluster-lab"}]`} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("plan steps = %s, missing %s", encoded, want)
		}
	}
	if encoded, err = json.Marshal(displayPlanSteps(previewResult().Steps)); err != nil || strings.Contains(string(encoded), "retains") || strings.Contains(string(encoded), "leavesWith") || strings.Contains(string(encoded), "nothing") || strings.Contains(string(encoded), "survivors") {
		t.Fatalf("a step stating no inverse encodes %s (%v)", encoded, err)
	}
}

func TestDestroyPlanNamesStopAfterOnlineCleanup(t *testing.T) {
	result := previewResult()
	result.Verb = "destroy"
	result.PowerOffAfterOnline = []string{"rhel-01", "rhel-02", "rhel-03"}
	var out bytes.Buffer
	if err := writeLifecyclePlan(&out, result); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "Bootwright powers on and off again") || !strings.Contains(text, "rhel-01, rhel-02, rhel-03") || strings.Contains(text, "storage cleanup") || strings.Contains(text, "Power off before running") {
		t.Fatalf("wrong stop boundary: %s", out.String())
	}
}

// Destroy's help says what it removes, whatever its apply reached, and what it
// needs before it runs: the Machines stopped and, for a plan that deletes
// disks, the data-loss authorization.
func TestDestroyHelpStatesWhatItRemovesAndItsPrerequisites(t *testing.T) {
	for _, args := range [][]string{{"help", "destroy"}, {"destroy", "--help"}} {
		code, out, errOut, _ := runRecorded(args)
		help := strings.Join(strings.Fields(out), " ")
		for _, want := range []string{"whether that apply completed or not", "a failed destroy is replaced by a fresh removal", "bootwright machine stop", "Bootwright powers on and off again", "--authorize data-loss"} {
			if code != 0 || errOut != "" || !strings.Contains(help, want) {
				t.Fatalf("%v = %d, stderr %q; help %q lacks %q", args, code, errOut, out, want)
			}
		}
	}
}

// A destroy that widens an unfinished staged destroy opens by naming it and
// the lower floor it widens to, in text and JSON; no widening reaches the
// whole context. A continuation of a staged destroy says that only once it
// ends does a destroy without --from-stage take back the whole context.
func TestADestroyPlanNamesTheStagedDestroyItWidens(t *testing.T) {
	result := previewResult()
	result.Verb, result.Receipt.Next, result.Continuation = "destroy", "continue-destroy", true
	result.Widens, result.Scope = &lifecycle.Widening{Operation: "op-1", From: "clusters"}, &lifecycle.StagedScope{Floor: "substrates"}
	var out bytes.Buffer
	if err := writeLifecyclePlan(&out, result); err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"this destroy widens the unfinished staged destroy op-1 from the clusters stage to the substrates stage Plan",
		"Afterwards once this staged destroy ends, a destroy without --from-stage takes back the whole context",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("plan text = %q, missing %q", out.String(), want)
		}
	}
	encoded, err := json.Marshal(displayPlan(result))
	if err != nil || !strings.Contains(string(encoded), `"widens":{"operation":"op-1","from":"clusters","fromClusters":[]}`) {
		t.Fatalf("plan JSON = %s (%v)", encoded, err)
	}
}

// A destroy that settles over a staged destroy that has ended says the
// context still holds what that staged destroy kept, and how to remove the
// whole context, rather than that nothing is left to remove.
func TestASettledDestroyOverAnEndedStagedDestroyNamesTheWholeDestroy(t *testing.T) {
	for recovered, want := range map[string]string{
		lifecycle.RecoveredFinalization: "Completed the staged destroy op-1; repeat bootwright destroy --context lab to remove the whole context.",
		"":                              "Nothing more to remove at this floor: the staged destroy op-1 already ended; repeat bootwright destroy --context lab to remove the whole context.",
	} {
		result := &lifecycle.OperationResult{Context: lifecycle.ContextIdentity{Name: "lab"}, Verb: "destroy", Settled: true, Recovered: recovered,
			Scope: &lifecycle.StagedScope{Floor: "clusters"}, Receipt: lifecycle.Receipt{Operation: "op-1", Verb: "destroy", State: "done", Next: "apply"}}
		var out bytes.Buffer
		if err := writeLifecycleOperation(&out, result); err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(out.String()), " ")
		if !strings.Contains(text, want) || strings.Contains(text, "Nothing to remove") || !strings.Contains(text, "next: apply") {
			t.Fatalf("settled text = %q, missing %q", out.String(), want)
		}
	}
}

func TestTheHistoryNamesAStepSettledByDeclaration(t *testing.T) {
	history := &lifecycle.History{Operations: []lifecycle.HistoryOperation{{ID: "op-1", Verb: "destroy", State: "done",
		Blocks: []lifecycle.HistoryBlock{{ID: "machine-bm-01", State: "done", Basis: "declared"}, {ID: "install", State: "done"}}}}}
	var out bytes.Buffer
	if err := writeHistory(&out, "status", lifecycle.ContextIdentity{Name: "example"}, history, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if strings.Count(text, "settled by declaration: runs no adapter, lends nothing") != 1 || !strings.Contains(text, "machine-bm-01 done\n      settled by declaration") {
		t.Fatalf("history text = %q", text)
	}
	out.Reset()
	if err := writeHistory(&out, "status", lifecycle.ContextIdentity{Name: "example"}, history, true); err != nil || strings.Contains(out.String(), "declared") || strings.Contains(out.String(), "basis") {
		t.Fatalf("history JSON = %s (%v)", out.String(), err)
	}
}

func TestARemovalStepShowsItsPhase(t *testing.T) {
	result := previewResult()
	result.Verb = "destroy"
	result.Steps = []lifecycle.PlanStep{
		{ID: "unregister", Description: "unregister the Machine", Phase: reconciliation.PhasePreStop},
		{ID: "cleanup", Description: "remove owned guest resources", Phase: reconciliation.PhaseOnline},
		{ID: "gate", Kind: reconciliation.StopGateKind, Description: "stop Machines and prove them off"},
		{ID: "machine", Description: "remove the Machine", Phase: reconciliation.PhaseDeferredStop},
	}
	var out bytes.Buffer
	if err := writeLifecyclePlan(&out, result); err != nil {
		t.Fatal(err)
	}
	for _, phrase := range []string{"before Machines stop", "while hosts run", "stop Machines and prove them off", "after Machines stop"} {
		if strings.Count(out.String(), phrase) != 1 {
			t.Errorf("removal plan must name %q once:\n%s", phrase, out.String())
		}
	}
	for index, step := range displayPlan(result).Steps {
		if want := result.Steps[index].Phase; step.Phase != want {
			t.Errorf("structured step %s phase = %q, want %q", step.ID, step.Phase, want)
		}
	}
}

// Review finding 6: an apply preview states, under each proof a window holds,
// that its effects may run again up to the renewal budget, in text and JSON.
func TestAnApplyPreviewStatesEachProofsRenewals(t *testing.T) {
	result := previewResult()
	result.Steps = []lifecycle.PlanStep{
		{ID: "os-disk-discovery-node-01", Description: "prove the root disk of node-01", Stage: "machines", State: "pending", Impacts: []string{"boot node-01 from the discovery image"},
			Renewal: &lifecycle.ProofRenewal{Before: "cluster-install-edge", Times: 2}},
	}
	var out bytes.Buffer
	if err := writeLifecyclePlan(&out, result); err != nil {
		t.Fatal(err)
	}
	if want := "      boot node-01 from the discovery image\n      may run again up to 2 times, repeating the effects above, if its proof expires before\n      cluster-install-edge uses it\n"; !strings.Contains(out.String(), want) {
		t.Fatalf("plan text = %q, missing %q", out.String(), want)
	}
	encoded, err := json.Marshal(displayPlanSteps(result.Steps))
	if err != nil || !strings.Contains(string(encoded), `"proofRenewal":{"before":"cluster-install-edge","times":2}`) {
		t.Fatalf("plan steps = %s (%v)", encoded, err)
	}
	if encoded, err = json.Marshal(displayPlanSteps(previewResult().Steps)); err != nil || strings.Contains(string(encoded), "proofRenewal") {
		t.Fatalf("a step no window holds encodes %s (%v)", encoded, err)
	}
}
