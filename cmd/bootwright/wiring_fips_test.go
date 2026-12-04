package main

import (
	"context"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type fipsWiringHost struct {
	prerequisites.HostInspector
	enabled bool
}

func (h fipsWiringHost) FIPSMode(context.Context) (bool, error) { return h.enabled, nil }

func TestFIPSHostRefusesBeforePlanEffectsAndApplyClaims(t *testing.T) {
	t.Parallel()
	catalog := api.NewCatalog([]api.Object{api.NewObject(api.OpenShiftCluster, "fixture", api.Value{}, api.MapValue().WithPath(api.BoolValue(true), "security", "fips", "enabled"))})
	for _, enabled := range []bool{false, true} {
		row := fipsAdmission{host: fipsWiringHost{enabled: enabled}}
		_, planErr := row.Admit(t.Context(), lifecycle.AdmissionRequest{ContextName: "fixture", Catalog: catalog, DryRun: true})
		_, applyErr := row.Admit(t.Context(), lifecycle.AdmissionRequest{ContextName: "fixture", Catalog: catalog})
		if enabled != (planErr == nil) || enabled != (applyErr == nil) {
			t.Fatalf("a host whose FIPS mode is %t admits the dry run with %v and apply with %v", enabled, planErr, applyErr)
		}
	}
}
