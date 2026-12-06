package lifecycle

import (
	"context"
	"errors"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type siteFixtureCompiler struct{}

type canceledSiteCompiler struct{ cancel context.CancelFunc }

func (c canceledSiteCompiler) Compile(ctx context.Context, _ desiredstate.Sources) (*compilation.State, *compilation.Report, error) {
	c.cancel()
	return nil, nil, ctx.Err()
}

func (siteFixtureCompiler) Compile(_ context.Context, sources desiredstate.Sources) (*compilation.State, *compilation.Report, error) {
	site := string(sources.Files[0].Bytes())
	node := api.NewObject(api.Machine, "node", api.Value{}, api.MapValue(api.FieldValue{Name: "site", Value: api.StringValue(site)}))
	catalog := api.NewCatalog([]api.Object{node})
	return compilation.NewState(catalog, catalog, nil), &compilation.Report{}, nil
}

func TestDestroySiteLabelsReadTheFrozenApplyRevision(t *testing.T) {
	h := newHarness(t, "artifact-server-lab")
	frozen := desiredstate.Sources{Files: []desiredstate.SourceFile{desiredstate.NewSourceFile("machine.yaml", []byte("original-site"))}}
	h.workspace.inputs = frozen
	applied := completeApply(t, h)
	original := h.workspace.revision
	h.workspace.revisions = map[string]desiredstate.Sources{original: frozen}
	h.workspace.revision = "changed-revision"
	h.workspace.inputs = desiredstate.Sources{Files: []desiredstate.SourceFile{desiredstate.NewSourceFile("machine.yaml", []byte("changed-site"))}}
	calls := 0
	h.reconfigure(func(c *TestConfig) { c.Compiler = countingCompiler{inner: siteFixtureCompiler{}, calls: &calls} })
	ctx := t.Context()
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		decision := h.service.serving(command{}).decider(nil)
		if _, err := decision.sources.compile(ctx, view); err != nil {
			t.Fatal(err)
		}
		destroy := operationPlan{verb: reconciliation.Destroy, source: applied}
		if got := decision.planSites(ctx, view, destroy, false); got != nil || calls != 1 {
			t.Fatalf("entry power acquired a site from the changed input or recompiled it: %v after %d compilations", got, calls)
		}
		if got := decision.planSites(ctx, view, destroy, true); got["node"] != "original-site" || calls != 2 {
			t.Fatalf("preview used %v after %d compilations, want the frozen site's value", got, calls)
		}
		if got := decision.planSites(ctx, view, destroy, false); got["node"] != "original-site" || calls != 2 {
			t.Fatalf("entry power used %v after %d compilations, want the already-compiled frozen site", got, calls)
		}
		engine := h.service.serving(command{})
		_, previewed, _, err := engine.preview(ctx, engine.decider(nil), view, reconciliation.Destroy, reconciliation.Selection{})
		if err != nil || previewed.sites["node"] != "original-site" || calls != 3 {
			t.Fatalf("preview readiness received %v after %d compilations, %v", previewed.sites, calls, err)
		}
		marked := operationPlan{
			verb: reconciliation.Apply, finalize: true,
			operation: operationstore.Operation{
				Verb: reconciliation.Destroy, Source: applied, Revision: view.Identity().Revision, InputDigest: digestOf(view.Inputs()),
			},
		}
		if got := decision.planSites(ctx, view, marked, true); got["node"] != "original-site" || calls != 3 {
			t.Fatalf("opposite-verb finalization used %v after %d compilations", got, calls)
		}
		h.workspace.revisions[original] = view.Inputs()
		if got := decision.planSites(ctx, view, destroy, true); got != nil || calls != 3 {
			t.Fatalf("preview trusted replacement bytes under an old revision ID: %v after %d compilations", got, calls)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDestroyPreviewRespectsCancellationWhileReadingSites(t *testing.T) {
	h := newHarness(t, "artifact-server-lab")
	completeApply(t, h)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h.reconfigure(func(c *TestConfig) { c.Compiler = canceledSiteCompiler{cancel: cancel} })
	result, err := h.service.Plan(ctx, PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy})
	if result != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("preview returned %+v, %v, want context canceled", result, err)
	}
}
