package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// retiredField is the refusal a later build's compiler gives a revision that
// still holds a field the build retired.
var retiredField = diagnostics.NewFailure("input.unknown-field", "field spec.retired is not part of this build's API", "")

func uncompiled(h *harness) {
	h.service = h.service.reconfigured(func(c *TestConfig) { c.Compiler = testCompiler{err: retiredField} })
}

func TestStatusKeepsMachineDeclarationsWhenProgressCannotBeProved(t *testing.T) {
	const block = "artifact-server-lab"
	for _, test := range []struct {
		name      string
		change    func(*harness, string)
		wantState string
	}{
		{name: "pristine", wantState: machine.LifecycleNotApplied},
		{name: "unreadable host facts", wantState: machine.LifecycleUnknown, change: func(h *harness, _ string) {
			h.capability.factsErr = errors.New("cannot decode fixture host facts")
		}},
		{name: "lost operation index", wantState: machine.LifecycleUnknown, change: func(h *harness, _ string) {
			lose(h, "index.json")
		}},
		{name: "lost completed block", wantState: machine.LifecycleUnknown, change: func(h *harness, operation string) {
			lose(h, path.Join(operation, "blocks", block)+"/")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t, block)
			h.reconfigure(func(c *TestConfig) {
				objects := c.Compiler.(testCompiler).state.Effective().Objects()
				catalog := api.NewCatalog(append(objects, api.NewObject(api.Machine, "node", api.Value{}, api.MapValue())))
				c.Compiler = testCompiler{state: compilation.NewState(catalog, catalog, nil)}
			})
			if test.change != nil {
				test.change(h, completeApply(t, h))
			}
			status, err := h.service.Status(t.Context(), StatusRequest{ContextName: testContextName})
			if err != nil || len(status.Machines) != 1 || !status.Machines[0].Declared ||
				status.Machines[0].Lifecycle != test.wantState {
				t.Fatalf("status = %+v, %v, want declared Machine with %s", status, err, test.wantState)
			}
			if test.name == "unreadable host facts" && (status.Lifecycle == nil || status.Lifecycle.State != "done" ||
				!slices.ContainsFunc(status.Warnings, func(w diagnostics.Diagnostic) bool {
					return w.Severity == "warning" && strings.Contains(w.Message, "cannot decode fixture host facts")
				})) {
				t.Fatalf("status lost the frozen operation or diagnostic: %+v", status)
			}
			if _, err := h.service.MachineProgress(t.Context(), testContextName); (err != nil) != (test.change != nil) {
				t.Fatalf("Machine listing evidence returned %v", err)
			}
		})
	}
}

// Status over a revision this build no longer compiles still reads the
// operation, its records and its next steps, and names the revision's damage
// with the removal that plans from the frozen plan and the build that
// registered the operation; idle, it names the update, and a fresh apply
// refuses with the compiler's diagnostics.
func TestStatusReadsARevisionThatNoLongerCompiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("over an incomplete operation", func(t *testing.T) {
		h := newPlannedHarness(t, chainedDefinitions())
		applyChained(t, h, map[string]Result{"charlie": {Outcome: reconciliation.OutcomeFailed}})
		uncompiled(h)
		status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
		if err != nil {
			t.Fatalf("status over a revision that no longer compiles failed: %#v", diagnostics.Of(err))
		}
		if status.Lifecycle == nil || status.Lifecycle.Verb != string(reconciliation.Apply) || len(status.Lifecycle.Blocks) == 0 || !slices.Equal(status.NextSteps, []string{"bootwright destroy --context lab"}) {
			t.Fatalf("status lost the operation or offers a step that compiles the input: %+v next %q", status.Lifecycle, status.NextSteps)
		}
		if status.Desired.Revision == "" || status.Desired.Environment != "" || len(status.Clusters) != 0 {
			t.Fatalf("status kept the desired summaries of a revision it cannot compile: %+v", status.Desired)
		}
		if len(status.Damaged) != 1 {
			t.Fatalf("status names damage %+v", status.Damaged)
		}
		damage := status.Damaged[0]
		if damage.Scope != contexts.RevisionDamage || damage.Subject != status.Desired.Revision || damage.Code != "input.unknown-field" ||
			!strings.Contains(damage.Message, "field spec.retired is not part of this build's API") ||
			!strings.Contains(damage.Exit, "bootwright destroy --context lab") || !strings.Contains(damage.Exit, status.Lifecycle.Executable) {
			t.Fatalf("the revision's damage = %+v", damage)
		}
	})
	t.Run("idle", func(t *testing.T) {
		h := newPlannedHarness(t, chainedDefinitions())
		uncompiled(h)
		status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
		if err != nil {
			t.Fatalf("status over a revision that no longer compiles failed: %#v", diagnostics.Of(err))
		}
		update := "bootwright context update --name lab --input-dir <dir>"
		if len(status.Damaged) != 1 || status.Damaged[0].Exit != "replace its input with "+update || !slices.Equal(status.NextSteps, []string{update}) {
			t.Fatalf("idle status names damage %+v and steps %q", status.Damaged, status.NextSteps)
		}
		_, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
		if reported := diagnostics.Of(err); len(reported) == 0 || !slices.ContainsFunc(reported, func(d diagnostics.Diagnostic) bool { return d.Code == "input.unknown-field" }) {
			t.Fatalf("the apply over the revision = %v %#v, want the compiler's refusal", err, reported)
		}
	})
	t.Run("idle beside an interrupted registration", func(t *testing.T) {
		h := interruptedRegistration(t)
		uncompiled(h)
		status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
		destroy := "bootwright destroy --context lab"
		if err != nil || len(status.Damaged) != 1 || status.Damaged[0].Exit != "run "+destroy+", then replace its input with bootwright context update --name lab --input-dir <dir>" || !slices.Equal(status.NextSteps, []string{destroy}) {
			t.Fatalf("status names damage %+v and steps %q (%v)", status.Damaged, status.NextSteps, err)
		}
	})
	t.Run("idle beside unindexed records", func(t *testing.T) {
		h := newHarness(t, "alpha")
		completeApply(t, h)
		lose(h, "index.json")
		uncompiled(h)
		deletion := "bootwright context delete --name lab --purge --allow-orphans"
		status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
		if err != nil || len(status.Damaged) != 1 || !slices.Equal(status.NextSteps, []string{deletion}) || status.Damaged[0].Exit != "delete it with "+deletion {
			t.Fatalf("status names damage %+v and steps %q (%v)", status.Damaged, status.NextSteps, err)
		}
	})
	t.Run("a cancelled compile still fails", func(t *testing.T) {
		h := newPlannedHarness(t, chainedDefinitions())
		h.service = h.service.reconfigured(func(c *TestConfig) { c.Compiler = testCompiler{err: context.Canceled} })
		if _, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName}); !errors.Is(err, context.Canceled) {
			t.Fatalf("status over a cancelled compile = %v", err)
		}
	})
}

func TestUnreadableSelectionStillListsEveryHeldObjectBeforeDeletion(t *testing.T) {
	names := make([]string, 65)
	for index := range names {
		names[index] = fmt.Sprintf("object-%02d", index+1)
	}
	h := newHarness(t, names...)
	completeApply(t, h)
	uncompiled(h)
	status, err := h.service.Status(t.Context(), StatusRequest{ContextName: testContextName})
	if err != nil || status == nil || len(status.Damaged) != 1 || status.Damaged[0].Scope != contexts.RevisionDamage ||
		len(status.Owned) != len(names) || len(status.Clusters) != 0 || len(status.StorageClusters) != 0 {
		t.Fatalf("status over an unreadable selection omitted the owned inventory: %+v (%v)", status, diagnostics.Of(err))
	}
	for index, object := range status.Owned {
		if object.Name != names[index] || !object.DeclarationUnreadable || object.Life != reconciliation.LifeRealized {
			t.Errorf("owned row %d = %+v", index, object)
		}
	}
}
