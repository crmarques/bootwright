package ceph

import (
	"context"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func bypassCatalog(objects ...api.Object) api.Catalog {
	services := append(signOnServices(), auxiliaryService("prometheus", "", api.Value{}), auxiliaryService("grafana", "", requestMap("port", 3100)))
	catalog := delegatedCatalog(services, nil, append([]api.Object{signOnProvider(true)}, objects...)...)
	return withAuthoredImages(catalog, "keepalived", "nginx", "oauth2_proxy", "prometheus", "grafana")
}

func bypassPlan(catalog api.Catalog, verb reconciliation.Verb) (lifecycle.CapabilityPlan, error) {
	input := signOnInput(catalog)
	input.Verb = verb
	return NewSignOn(nil).Plan(context.Background(), input)
}

// B1829, audit 010 WP1.9: until the bypassable listeners are restricted, a
// plan prints each serving Machine's open ports as a row it never stores and
// names the suspension that closes them.
func TestASignOnPlanPrintsEveryBypassablePortOfEachServingMachineAndStoresNone(t *testing.T) {
	plan, err := bypassPlan(bypassCatalog(signOnObject()), reconciliation.Apply)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	machines := []string{}
	for _, warning := range plan.Warnings {
		if warning.Severity != "warning" || warning.Code != "ceph.sign-on-bypass-open" ||
			warning.Remediation != "bootwright cluster sign-on suspend --context synthetic --name example closes the bypass on an applied cluster, at the cost of single sign-on" ||
			!strings.Contains(warning.Message, "to every client in its firewall zone without sign-on") || !strings.Contains(warning.Message, "Bootwright restricts none of these ports yet") {
			t.Fatalf("a bypass row reads %+v", warning)
		}
		name, _, _ := strings.Cut(strings.TrimPrefix(warning.Message[strings.Index(warning.Message, "Machine/"):], "Machine/"), " ")
		machines = append(machines, name)
	}
	if !slices.Equal(machines, []string{"node-1", "node-2", "node-3"}) {
		t.Fatalf("the bypass rows name %q", machines)
	}
	all := ""
	for _, warning := range plan.Warnings {
		if !strings.Contains(warning.Message, "8443 (the MGR dashboard), 9283 (the prometheus manager module)") {
			t.Fatalf("a manager host's row omits its manager ports: %s", warning.Message)
		}
		all += warning.Message
	}
	if !strings.Contains(all, "9095 (Prometheus)") || !strings.Contains(all, "3100 (Grafana)") || strings.Contains(all, "Alertmanager") {
		t.Fatalf("the rows name the monitoring ports wrongly: %s", all)
	}
	for _, impact := range plan.Definitions[0].Impacts {
		if strings.Contains(impact, "9283") {
			t.Fatalf("a bypass row was stored as an impact: %s", impact)
		}
	}
	if !slices.Contains(plan.Definitions[0].Impacts, signOnPortImpact) {
		t.Fatalf("the plan lost the dashboard impact: %q", plan.Definitions[0].Impacts)
	}
}

func TestOnlyAnApplyPlanOfASignOnShowsTheBypassRows(t *testing.T) {
	plan, err := bypassPlan(bypassCatalog(signOnObject()), reconciliation.Destroy)
	if err != nil || len(plan.Warnings) != 0 {
		t.Fatalf("a removal plan shows %+v: %v", plan.Warnings, diagnostics.Of(err))
	}
	plan, err = bypassPlan(bypassCatalog(), reconciliation.Apply)
	if err != nil || len(plan.Warnings) != 0 {
		t.Fatalf("a cluster without a sign-on shows %+v: %v", plan.Warnings, diagnostics.Of(err))
	}
}
