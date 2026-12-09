package libvirt

import (
	"context"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestTwoProviderHostBlocksOnOneHostRunOneAtATime(t *testing.T) {
	second := api.NewObject(api.InfraProvider, "lab-libvirt-b", api.Value{}, provider().Spec())
	catalog := catalogOf(controller(), provider(), second, networkConfig(), guest("rhel-01"))
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil), Controller: "controller",
		Context: lifecycle.ContextIdentity{Name: testContext}}
	planned, err := NewHost(nil).Plan(context.Background(), input)
	if err != nil || len(planned.Definitions) != 2 {
		t.Fatalf("plan = %+v (%v)", planned.Definitions, err)
	}
	want := []string{reconciliation.HostConfigKey("controller")}
	for _, definition := range planned.Definitions {
		if !slices.Equal(definition.Exclusive, want) {
			t.Fatalf("%s holds %v, want the host's configuration key %v", definition.ID, definition.Exclusive, want)
		}
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, planned.Definitions)
	if err != nil {
		t.Fatal(err)
	}
	if schedule := reconciliation.ScheduleOf(plan, nil); schedule.Widest != 1 {
		t.Fatalf("two provider hosts on one Machine run %d at once", schedule.Widest)
	}
	for _, reservation := range planned.Reservations {
		if slices.Contains(reservation.Keys, want[0]) {
			t.Fatalf("the in-plan host configuration key %s is reserved across contexts: %+v", want[0], reservation)
		}
	}
}

// Two contexts whose providers share one host Machine both plan: host-config
// serializes provider-host blocks within one plan only and is no host
// reservation, so neither registration refuses the other. The second context's
// provider uses the first one's bridge, and that use refuses the first
// context's release, naming the using provider and the staged destroy that
// releases it.
func TestTwoContextsOnOneLibvirtHostBothPlan(t *testing.T) {
	planContext := func(name string, catalog api.Catalog) lifecycle.CapabilityPlan {
		t.Helper()
		plan, err := NewHost(nil).Plan(context.Background(), lifecycle.PlanInput{Verb: reconciliation.Apply,
			State: compilation.NewState(catalog, catalog, nil), Controller: "controller", Context: lifecycle.ContextIdentity{Name: name}})
		if err != nil || len(plan.Definitions) != 1 {
			t.Fatalf("%s: host plan = %+v (%v)", name, plan, err)
		}
		if !slices.Equal(plan.Definitions[0].Exclusive, []string{reconciliation.HostConfigKey("controller")}) {
			t.Fatalf("%s: the provider host holds %v, want the host-config key of its host", name, plan.Definitions[0].Exclusive)
		}
		for _, claim := range plan.Reservations {
			if slices.ContainsFunc(claim.Keys, func(key string) bool { return strings.Contains(key, "host-config") }) {
				t.Fatalf("%s: host-config became a host reservation: %+v", name, claim)
			}
		}
		return plan
	}
	alpha := planContext("alpha", labCatalog())
	bravo := planContext("bravo", catalogOf(controller(), provider(externalAttachments("virbr-lab")), networkConfig(),
		managedNetwork("bravo-guests", "virbr-bravo", "203.0.113.1/24")))
	if found := infrastructureservices.Conflicts(alpha.Reservations, bravo.Reservations); len(found) != 0 {
		t.Fatalf("the second context's registration conflicts: %+v", found)
	}
	held := append(slices.Clone(alpha.Reservations), bravo.Reservations...)
	reported := diagnostics.Of(infrastructureservices.ReleaseFailure(held, "alpha", "", ""))
	if len(reported) != 1 || !strings.Contains(reported[0].Message, "context bravo still uses bridge virbr-lab") ||
		!strings.Contains(reported[0].Message, "through InfraProvider/lab-libvirt") ||
		!strings.HasPrefix(reported[0].Remediation, "run bootwright destroy --context bravo --from-stage substrates first") {
		t.Fatalf("alpha's release under bravo's provider use reported %+v", reported)
	}
}
