package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestPublicInspectionReportsUnknownWithoutBlockingPurePreview(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	calls := 0
	h.reconfigure(func(c *TestConfig) {
		c.Options.Admissions = []Admission{{ID: "listener-firewall", Point: AdmitInvocation, Check: admissionFunc(func(_ context.Context, request AdmissionRequest) ([]PlanCheck, error) {
			calls++
			if request.ContextName != testContextName || len(request.Plan.Blocks) != 1 || len(request.Starting) != 1 || !request.DryRun {
				t.Fatal("inspection lost its complete plan and selection")
			}
			return []PlanCheck{{ID: "listener-firewall", Status: "open", Summary: "runtime firewall admits the socket"}}, nil
		})}}
	})
	result, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || calls != 1 || result.Checks[0].Status != "open" {
		t.Fatal(result, err, calls)
	}
	if len(h.workspace.area.files) != 0 || len(h.binder.bound) != 0 || len(h.capability.applies) != 0 {
		t.Fatal("public inspection created lifecycle effects")
	}
}

func TestListenerAdmissionRefusesBeforeRegistrationAndRechecksExclusive(t *testing.T) {
	t.Parallel()
	for _, reject := range []int{1, 2} {
		h := newHarness(t, "artifact-server-lab")
		calls := 0
		refused := errors.New("listener firewall closed")
		h.reconfigure(func(c *TestConfig) {
			c.Options.Admissions = plantedRow(func(_ context.Context, request AdmissionRequest) error {
				calls++
				if request.ContextName != testContextName || len(request.Plan.Blocks) != 1 || len(request.Starting) != 1 || request.DryRun {
					t.Fatal("listener admission lost frozen plan")
				}
				if calls == reject {
					return refused
				}
				return nil
			})
		})
		if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); !errors.Is(err, refused) {
			t.Fatal(err)
		}
		index, err := h.service.options.Operations(h.workspace.area, h.workspace.logArea).Index(context.Background())
		if err != nil || index.Current != "" || len(h.capability.applies) != 0 || calls != reject {
			t.Fatalf("index=%+v effects=%v calls=%d err=%v", index, h.capability.applies, calls, err)
		}
	}
}

func TestBlockAdmissionRefusesBeforeTheEffectAndCanBeRetried(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	refused := failure("preflight.failed", "live prerequisite disappeared", "restore the prerequisite and retry")
	calls := 0
	h.reconfigure(func(c *TestConfig) {
		c.Options.Admissions = []Admission{{ID: "block-firewall", Point: AdmitAttempt, Check: admissionFunc(func(_ context.Context, request AdmissionRequest) ([]PlanCheck, error) {
			calls++
			if len(request.Plan.Blocks) != 1 || request.Block.ID != "artifact-server-lab" {
				t.Fatal("lost frozen block")
			}
			return nil, refused
		})}}
	})
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("live admission passed")
	} else if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "preflight.failed" {
		t.Fatal(reported)
	}
	if calls != 1 || len(h.capability.applies) != 0 {
		t.Fatal("effect crossed failed live admission")
	}
	h.reconfigure(func(c *TestConfig) { c.Options.Admissions = nil })
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if len(h.capability.applies) != 1 {
		t.Fatal("refused pending block did not retry")
	}
}
