package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func contextUpdatePlan() contexts.UpdatePlan {
	return contexts.UpdatePlan{
		Context: "lab", InputDirectory: "/srv/inputs/lab", FilesCopied: 15,
		Counts: compilation.Counts{FilesSeen: 14, ObjectsDecoded: 13},
		Diagnostics: []diagnostics.Diagnostic{
			{
				Severity: "warning", Code: "api.selection", Message: "cluster root is excluded by the Environment selection",
				Source: &diagnostics.SourceLocation{Path: "/srv/inputs/lab/clusters/ocp-02/cluster.yaml", Document: 1, Line: 4, Column: 9},
			},
			{
				Severity: "warning", Code: "lifecycle.state",
				Message:     "context lab holds a completed apply, and apply refuses changed desired state until what that apply owns is taken back; importing the original files again does not undo this update, because they become a new revision apply refuses the same way",
				Remediation: "take it back with bootwright destroy --context lab, then run bootwright apply --context lab",
			},
		},
	}
}

func TestContextUpdatePlanNamesTheSingleInputFile(t *testing.T) {
	var out, errOut bytes.Buffer
	plan := contexts.UpdatePlan{
		Context: "lab", InputDirectory: "/srv/inputs/lab", InputFile: "/srv/inputs/lab/environment.yaml",
		FilesCopied: 1, Counts: compilation.Counts{FilesSeen: 1, ObjectsDecoded: 2},
	}
	if err := NewContextPlanPresenter(&out, &errOut).PresentUpdate(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	matchesTextGolden(t, "context-update-file-plan", out.Bytes())
	if errOut.Len() != 0 {
		t.Fatal(errOut.String())
	}
}

// The update plan names the input directory and counts on standard output and
// every warning on standard error, where the prompt follows it.
func TestTheContextUpdatePlanNamesItsInputCountsAndWarnings(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := NewContextPlanPresenter(&out, &errOut).PresentUpdate(context.Background(), contextUpdatePlan()); err != nil {
		t.Fatal(err)
	}
	matchesTextGolden(t, "context-update-plan", out.Bytes())
	want := "warning api.selection /srv/inputs/lab/clusters/ocp-02/cluster.yaml:4:9 cluster root is excluded by the Environment selection " +
		"warning lifecycle.state context lab holds a completed apply, and apply refuses changed desired state until what that apply owns is taken back; importing the original files again does not undo this update, because they become a new revision apply refuses the same way Next: take it back with bootwright destroy --context lab, then run bootwright apply --context lab"
	if strings.Join(strings.Fields(errOut.String()), " ") != want {
		t.Fatalf("standard error = %q, want %q", errOut.String(), want)
	}

}

// The deletion plan names the revision, the keyring and the reservations it
// removes and, for abandoned objects, status as their inventory or why they
// cannot be listed.
func TestTheContextDeletionPlanNamesWhatItRemovesAndAbandons(t *testing.T) {
	plan := contexts.DeletionPlan{
		Context: "retired", Mode: contexts.Ready, Revision: "rev-3b8d0f5a9c1e4d7b2a6f8c0e1d3b5a7f",
		Reservations: []string{"libvirt-domain:bootwright-lab-rhel-01", "media:rhel-9.iso", "socket:192.0.2.1:8000"},
		Exclusive:    []string{"libvirt-domain:bootwright-lab-rhel-01", "socket:192.0.2.1:8000"}, Abandons: contexts.AbandonsOwned,
		Owned:     []contexts.OwnedObject{{Kind: "Machine", Name: "rhel-01", Life: "retained"}, {Kind: "OpenShiftCluster", Name: "sno", Life: "realized"}},
		WorkAreas: []contexts.WorkArea{{Kind: "cluster", Object: "sno", Machine: "controller"}, {Kind: "machine", Object: "rhel-01", Machine: "controller"}},
	}
	var out, errOut bytes.Buffer
	if err := NewContextPlanPresenter(&out, &errOut).PresentDeletion(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	matchesTextGolden(t, "context-delete-plan", out.Bytes())
	if errOut.Len() != 0 {
		t.Fatalf("standard error = %q", errOut.String())
	}
	for _, test := range []struct {
		plan       contexts.DeletionPlan
		revisions  string
		owned      string
		reservings string
	}{
		{contexts.DeletionPlan{Context: "edge", Mode: contexts.Initializing, Abandons: contexts.AbandonsNone}, "none", "none", "none"},
		{contexts.DeletionPlan{Context: "lost", Mode: contexts.Ready, Revision: "rev-1", Reservations: []string{"unit:lost"}, Abandons: contexts.AbandonsUnlisted, Reason: "its mutation evidence cannot be read"},
			"selected rev-1", "cannot be listed: its mutation evidence cannot be read", "unit:lost"},
	} {
		out.Reset()
		if err := NewContextPlanPresenter(&out, &errOut).PresentDeletion(context.Background(), test.plan); err != nil {
			t.Fatal(err)
		}
		for _, line := range []string{"  Input revisions  " + test.revisions + "\n", "  Owned objects    " + test.owned + "\n", "  Reservations     " + test.reservings + "\n"} {
			if !bytes.Contains(out.Bytes(), []byte(line)) {
				t.Fatalf("the plan of %s lacks %q:\n%s", test.plan.Context, line, out.String())
			}
		}
	}
}

func TestTheDeletionPlanPrintsWhatTheLastDestroyLeft(t *testing.T) {
	plan := contexts.DeletionPlan{Context: "lab", Mode: contexts.Ready, Revision: "rev-1", Abandons: contexts.AbandonsNone, Remains: reconciliation.Remains{
		{Machine: "rhel-01", Lines: []reconciliation.RemainsLine{
			{Object: "the installed cluster ocp-01 on its nodes' disks", Location: "cluster/ocp-01", Why: "released, left as it is"},
			{Object: "serial:LAB-RHEL-01-D01", Location: "machine/rhel-01/disk/serial:LAB-RHEL-01-D01", Why: reconciliation.RemainsCleared},
		}},
		{Place: "controller", Lines: []reconciliation.RemainsLine{{Object: "the installed system of rhel-01", Location: "controller", Why: "outlives this context"}}},
	}}
	var out, errOut bytes.Buffer
	if err := NewContextPlanPresenter(&out, &errOut).PresentDeletion(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	matchesTextGolden(t, "context-delete-plan-remains", out.Bytes())
	plan.Remains = nil
	out.Reset()
	if err := NewContextPlanPresenter(&out, &errOut).PresentDeletion(context.Background(), plan); err != nil || strings.Contains(out.String(), lastRemainsTitle) {
		t.Fatalf("a plan with no Remains prints %q (%v)", out.String(), err)
	}
	plan.RemainsUnread = true
	out.Reset()
	if err := NewContextPlanPresenter(&out, &errOut).PresentDeletion(context.Background(), plan); err != nil || !strings.Contains(out.String(), lastRemainsTitle) ||
		!strings.Contains(out.String(), "What the last destroy left could not be read; bootwright status --context lab --history") {
		t.Fatalf("a plan whose Remains could not be read prints %q (%v)", out.String(), err)
	}
}

// A plan that did not reach the operator must not be followed by its prompt,
// and a canceled one writes nothing.
func TestTheContextPlanRefusesWhenItCannotBeWritten(t *testing.T) {
	for name, out := range map[string]io.Writer{
		"a failed write": failingWriter{}, "a short write": failingWriter{short: true}, "no output": nil,
	} {
		t.Run(name, func(t *testing.T) {
			if err := NewContextPlanPresenter(out, io.Discard).PresentUpdate(context.Background(), contextUpdatePlan()); err == nil {
				t.Fatal("an unwritten update plan was reported as presented")
			}
			if err := NewContextPlanPresenter(out, io.Discard).PresentDeletion(context.Background(), contexts.DeletionPlan{Context: "lab"}); err == nil {
				t.Fatal("an unwritten deletion plan was reported as presented")
			}
		})
	}
	if err := NewContextPlanPresenter(io.Discard, failingWriter{}).PresentUpdate(context.Background(), contextUpdatePlan()); err == nil {
		t.Fatal("unwritten warnings were reported as presented")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	var out, errOut bytes.Buffer
	if err := NewContextPlanPresenter(&out, &errOut).PresentUpdate(canceled, contextUpdatePlan()); !errors.Is(err, context.Canceled) || out.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("canceled plan = %v, wrote %q and %q", err, out.String(), errOut.String())
	}
}

// An update whose plan showed its warnings reports its result without
// repeating them; one that showed no plan reports them once.
func TestAPresentedUpdateResultDoesNotRepeatItsWarnings(t *testing.T) {
	for _, presented := range []bool{false, true} {
		result := &contexts.AdmissionResult{
			Context: contexts.Summary{Name: "lab", Mode: contexts.Ready, Current: true, Configured: true},
			Counts:  compilation.Counts{FilesSeen: 14, ObjectsDecoded: 13}, FilesCopied: 15, InputChanged: true,
			Diagnostics: contextUpdatePlan().Diagnostics, Presented: presented,
		}
		var out, errOut bytes.Buffer
		if err := writeAdmission(&out, &errOut, true, result); err != nil {
			t.Fatal(err)
		}
		if (errOut.Len() == 0) != presented || !bytes.HasPrefix(out.Bytes(), []byte("  ✓ Context updated\n")) {
			t.Fatalf("presented %t: stdout %q, stderr %q", presented, out.String(), errOut.String())
		}
	}
}

func TestTheContextUpdateWarningOverAnAddedBindingNamesNoDestroyGolden(t *testing.T) {
	plan := contextUpdatePlan()
	plan.Diagnostics = []diagnostics.Diagnostic{contexts.AddedInputWarning("lab", "op-6f1c2a9e0b7d4c3f8a5e2d1b0c9f8e7a")}
	var errOut bytes.Buffer
	if err := NewContextPlanPresenter(io.Discard, &errOut).PresentUpdate(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	matchesTextGolden(t, "context-update-adds-warning", errOut.Bytes())
	diff := diffInput(&lifecycle.DiffResult{Context: lifecycle.ContextIdentity{Name: "lab"}, Input: "changed", Adds: true, Operation: lifecycle.DiffOperation{Apply: "op-6f1c2a9e0b7d4c3f8a5e2d1b0c9f8e7a"}})
	if printed := strings.Join(strings.Fields(errOut.String()), " "); !strings.Contains(printed, diff+";") || strings.Contains(printed, "destroy") {
		t.Fatalf("the warning %q does not print diff's Input sentence %q, or names a destroy", errOut.String(), diff)
	}
}
