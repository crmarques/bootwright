package lifecycle

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type recordingPlanner struct {
	decisionPlanner
	planned, admitted []*reconciliation.PreparationScope
	refuse            error
	selections        []reconciliation.Selection
}

func (p *recordingPlanner) pendable(ctx context.Context, view View, state *compilation.State, selection reconciliation.Selection, explicit bool, owned []reconciliation.BlockDefinition) ([]string, error) {
	p.selections = append(p.selections, selection)
	return p.decisionPlanner.pendable(ctx, view, state, selection, explicit, owned)
}

func (p *recordingPlanner) planFrom(ctx context.Context, view View, state *compilation.State, scope *reconciliation.PreparationScope, pendable []string) (reconciliation.Plan, capabilityBinding, error) {
	p.planned = append(p.planned, scope)
	return p.decisionPlanner.planFrom(ctx, view, state, scope, pendable)
}

func (p *recordingPlanner) refuseUnsupported(state *compilation.State, scope *reconciliation.PreparationScope) error {
	p.admitted = append(p.admitted, scope)
	if p.refuse != nil {
		return p.refuse
	}
	return p.decisionPlanner.refuseUnsupported(state, scope)
}

func decideThrough(t *testing.T, h *harness, d decider) (operationPlan, error) {
	t.Helper()
	ctx := context.Background()
	var decided operationPlan
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) (err error) {
		decided, err = d.decide(ctx, view, reconciliation.Apply, reconciliation.Selection{})
		return err
	})
	return decided, err
}

func TestTheDecisionHandsItsPreparationScopeToEveryPlanningPort(t *testing.T) {
	t.Parallel()
	h := prepareHarness(t, "inventory")
	scope, err := h.service.requestedPreparation(requestPreparation())
	if err != nil {
		t.Fatal(err)
	}
	for name, given := range map[string]*reconciliation.PreparationScope{"an ordinary apply": nil, "a preparation": scope} {
		t.Run(name, func(t *testing.T) {
			planner := &recordingPlanner{decisionPlanner: h.service.serving(command{})}
			d := h.service.serving(command{}).decider(given)
			d.planner = planner
			decided, err := decideThrough(t, h, d)
			if err != nil || !decided.fresh {
				t.Fatalf("decision = %+v (%v), want a fresh apply", decided, err)
			}
			if len(planner.planned) != 1 || planner.planned[0] != given || len(planner.admitted) != 1 || planner.admitted[0] != given {
				t.Fatalf("the planner saw scopes %v and %v, want %v once each", planner.planned, planner.admitted, given)
			}
			if !reflect.DeepEqual(decided.plan.Preparation, given) {
				t.Fatalf("the frozen plan records preparation %+v, want %+v", decided.plan.Preparation, given)
			}
		})
	}
}

func TestTheDecisionRefusesWhatItsPlanningPortRefusesBeforePlanning(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "machine")
	refused := errors.New("the planning port refuses")
	planner := &recordingPlanner{decisionPlanner: h.service.serving(command{}), refuse: refused}
	d := h.service.serving(command{}).decider(nil)
	d.planner = planner
	if decided, err := decideThrough(t, h, d); !errors.Is(err, refused) || decided.fresh {
		t.Fatalf("decision = %+v (%v), want the planning port's refusal", decided, err)
	}
	if len(planner.planned) != 0 {
		t.Fatalf("the decision planned %d times after its refusal", len(planner.planned))
	}
}

func TestTheDecisionAfterADueFinalizationPlansWithItsSelection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newAdditiveFixture(t)
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.workspace.evidence = evidenceBytes(t, reconciliation.Apply, reconciliation.OperationRunning)
	planner := &recordingPlanner{decisionPlanner: f.service.serving(command{})}
	d := f.service.serving(command{}).decider(nil)
	d.planner = planner
	selection := reconciliation.Selection{Clusters: []string{"cluster"}}
	err := f.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		marked, err := d.decide(ctx, view, reconciliation.Apply, selection)
		if err != nil || !marked.finalize {
			t.Fatalf("the first decision = %+v (%v), want a due finalization", marked, err)
		}
		_, err = d.afterFinalization(ctx, view, reconciliation.Apply, selection, marked)
		if code := firstCode(err); err != nil && code != "apply.target-ownership-missing" {
			t.Fatalf("the decision after the finalization refused %s", code)
		}
		return nil
	})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(planner.selections) == 0 || !slices.ContainsFunc(planner.selections, func(given reconciliation.Selection) bool { return slices.Equal(given.Clusters, selection.Clusters) }) ||
		slices.ContainsFunc(planner.selections, func(given reconciliation.Selection) bool { return !slices.Equal(given.Clusters, selection.Clusters) }) {
		t.Fatalf("the decisions read the pendable Machines of selections %+v, want only %+v", planner.selections, selection)
	}
}
