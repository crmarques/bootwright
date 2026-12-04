//go:build linux && amd64

package main

import (
	"context"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	environmentpreflight "github.com/crmarques/bootwright/internal/environment/preflight"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type previewController struct {
	report *prerequisites.Report
	calls  int
}

func (c *previewController) Check(_ context.Context, request prerequisites.CheckRequest) (*prerequisites.Report, error) {
	c.calls++
	if !request.SkipListeners || !request.Quiet {
		return nil, diagnostics.NewFailure("preflight.failed", "the dry run asked for the listener checks", "")
	}
	return c.report, diagnostics.NewFailure("preflight.failed", "required controller prerequisites are not ready", "")
}

type refusingMirror struct{ calls *int }

func (m refusingMirror) ProbeMirror(context.Context, string, api.Catalog) ([]environmentpreflight.MirrorFile, error) {
	*m.calls++
	return nil, nil
}

func previewRequest(dryRun bool, catalog api.Catalog, starting ...reconciliation.Block) lifecycle.AdmissionRequest {
	return lifecycle.AdmissionRequest{ContextName: "lab", Catalog: catalog, Starting: starting, DryRun: dryRun}
}

// The controller row shows the controller prerequisites a dry run checked: a
// context prerequisite the apply prepares is pending, a host one refuses with
// the preflight stop; apply runs nothing for it.
func TestTheDryRunShowsTheControllerPrerequisitesAsRows(t *testing.T) {
	for _, tc := range []struct {
		next, scope, status, code string
	}{
		{"bootwright apply --context lab --stage controller", prerequisites.ContextScope, "pending", ""},
		{"bootwright install", prerequisites.HostScope, "failed", "preflight.failed"},
	} {
		checker := &previewController{report: &prerequisites.Report{Next: tc.next, Checks: []prerequisites.Check{
			{ID: "target-tools", Required: "qualified tools", Observed: "missing", Status: "not-ready", Scope: tc.scope}}}}
		row := controllerPreview{service: environmentpreflight.Service{Controller: checker}}
		rows, err := row.Admit(context.Background(), previewRequest(true, api.Catalog{}))
		codes := refusalCodes(err)
		if len(rows) != 1 || rows[0].ID != "controller.target-tools" || rows[0].Status != tc.status || (tc.code == "") != (err == nil) || tc.code != "" && codes[0] != tc.code {
			t.Fatalf("%s: rows %+v (%v)", tc.scope, rows, codes)
		}
		if rows, err := row.Admit(context.Background(), previewRequest(false, api.Catalog{})); len(rows) != 0 || err != nil || checker.calls != 1 {
			t.Fatalf("apply ran the controller row: %+v (%v), %d calls", rows, err, checker.calls)
		}
	}
}

// A mirror behind a trust bundle Secret is deferred in the dry run, which
// binds no credential, and never probed; one without it is probed.
func TestTheDryRunDefersAMirrorReadUnderItsTrustBundle(t *testing.T) {
	mirror := func(trust string) api.Catalog {
		spec := api.MapValue().WithPath(api.StringValue("https://mirror.example.test/tools"), "mirror", "artifacts", "url")
		if trust != "" {
			spec = spec.WithPath(api.StringValue(trust), "mirror", "artifacts", "trustBundleRef")
		}
		return api.NewCatalog([]api.Object{api.NewObject(api.Environment, "lab", api.Value{}, spec)})
	}
	calls := 0
	row := mirrorPreview{service: environmentpreflight.Service{Mirror: refusingMirror{calls: &calls}}}
	rows, err := row.Admit(context.Background(), previewRequest(true, mirror("mirror-ca")))
	if err != nil || calls != 0 || len(rows) != 1 || rows[0].Status != lifecycle.CheckDeferred || rows[0].ID != mirrorCheckID {
		t.Fatalf("a trusted mirror in the dry run: %+v (%v), %d probes", rows, err, calls)
	}
	if _, err := row.Admit(context.Background(), previewRequest(true, mirror(""))); err != nil || calls != 1 {
		t.Fatalf("a mirror without a trust bundle was probed %d times (%v)", calls, err)
	}
}

// A storage cluster whose steps wait for nothing shows one deferred row: its
// host checks read each host over SSH, which a dry run never does.
func TestTheDryRunDefersTheStorageHostChecks(t *testing.T) {
	catalog := api.NewCatalog([]api.Object{api.NewObject(api.CephCluster, "store", api.Value{}, api.MapValue())})
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "store", Stage: reconciliation.StageClusters, Kind: string(api.CephCluster), Object: "store"}}
	rows, err := clusterPreview{}.Admit(context.Background(), previewRequest(true, catalog, block))
	if err != nil || len(rows) != 1 || rows[0].ID != "storage.guests" || rows[0].Status != lifecycle.CheckDeferred {
		t.Fatalf("the storage cluster rows are %+v (%v)", rows, err)
	}
	if rows, err := (clusterPreview{}).Admit(context.Background(), previewRequest(false, catalog, block)); len(rows) != 0 || err != nil {
		t.Fatalf("apply ran the cluster row: %+v (%v)", rows, err)
	}
}
