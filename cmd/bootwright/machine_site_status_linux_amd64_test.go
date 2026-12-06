package main

import (
	"fmt"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle/lifecycletest"
)

func TestStatusShowsDeclaredSitesOfTheMultidcPlatform(t *testing.T) {
	state, _ := compileAcceptance(t, admissibleExampleSources(t, false))
	fixture := lifecycletest.New(nil)
	fixture.Declare(state.Effective().OfKind(api.Machine)...)
	result, err := fixture.Service.Status(t.Context(), lifecycle.StatusRequest{ContextName: lifecycletest.ContextName})
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	for _, row := range result.Machines {
		fmt.Fprintf(&output, "%s|%s|%s\n", row.Name, row.Site, row.Lifecycle)
	}
	matchesTextGolden(t, "machine-sites-multidc-platform", []byte(output.String()))
}
