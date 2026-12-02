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

func bypassCatalog(management string, objects ...api.Object) api.Catalog {
	services := append(signOnServices(), auxiliaryService("prometheus", "", api.Value{}), auxiliaryService("grafana", "", requestMap("port", 3100)))
	catalog := delegatedCatalog(services, nil, append([]api.Object{signOnProvider(true)}, objects...)...)
	return withFirewalls(withAuthoredImages(catalog, "keepalived", "nginx", "oauth2_proxy", "prometheus", "grafana"), management)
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
	plan, err := bypassPlan(bypassCatalog("managed", signOnObject()), reconciliation.Apply)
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
	plan, err := bypassPlan(bypassCatalog("managed", signOnObject()), reconciliation.Destroy)
	if err != nil || len(plan.Warnings) != 0 {
		t.Fatalf("a removal plan shows %+v: %v", plan.Warnings, diagnostics.Of(err))
	}
	plan, err = bypassPlan(bypassCatalog("external"), reconciliation.Apply)
	if err != nil || len(plan.Warnings) != 0 {
		t.Fatalf("a cluster without a sign-on shows %+v: %v", plan.Warnings, diagnostics.Of(err))
	}
}

func TestASignOnOnAnOperatorOwnedFirewallRefusesAndBothExitsAreAdmitted(t *testing.T) {
	for _, management := range []string{"external", ""} {
		objects := bypassCatalog("managed", signOnObject()).Objects()
		for i, object := range objects {
			if object.Kind() == api.Machine && object.Name() == "node-2" {
				spec := object.Spec().Without("firewall")
				if management != "" {
					spec = spec.WithPath(api.StringValue(management), "firewall", "management")
				}
				objects[i] = object.WithSpec(spec)
			}
		}
		refused := api.NewCatalog(objects)
		_, err := bypassPlan(refused, reconciliation.Apply)
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Code != "ceph.sign-on-firewall-unmanaged" || !strings.Contains(reported[0].Message, "reaches Machine/node-2 use") ||
			reported[0].Remediation != "set customizations.security.firewall.enabled: true in the install profile of each installed Machine of Machine/node-2, set spec.firewall.management: managed on each provided one, or remove CephSignOn ceph-sso" {
			t.Fatalf("firewall %q: the sign-on was not refused naming its exits: %+v", management, reported)
		}
		if _, err := bypassPlan(refused, reconciliation.Destroy); err != nil {
			t.Fatalf("firewall %q: a removal was refused: %v", management, diagnostics.Of(err))
		}
	}
	if _, err := bypassPlan(bypassCatalog("managed", signOnObject()), reconciliation.Apply); err != nil {
		t.Fatalf("a sign-on on Machines whose firewall Bootwright manages was refused: %v", diagnostics.Of(err))
	}
	plan, err := bypassPlan(bypassCatalog("external"), reconciliation.Apply)
	if err != nil || len(plan.Definitions) != 0 || len(plan.Warnings) != 0 {
		t.Fatalf("a cluster without its sign-on was not admitted: %v %+v", diagnostics.Of(err), plan)
	}
}

func TestASignOnOnAnInstalledMachineWhoseProfileEnablesTheFirewallIsAdmitted(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		objects := bypassCatalog("managed", signOnObject()).Objects()
		for i, object := range objects {
			if object.Kind() == api.Machine && object.Name() == "node-2" {
				objects[i] = object.WithSpec(object.Spec().Without("firewall").WithPath(api.StringValue("rhel-firewalled"), "os", "install", "profileRef"))
			}
		}
		profile := api.NewObject(api.MachineInstallProfile, "rhel-firewalled", api.Value{},
			requestMap("customizations", requestMap("security", requestMap("firewall", requestMap("enabled", enabled)))))
		_, err := bypassPlan(api.NewCatalog(append(objects, profile)), reconciliation.Apply)
		reported := diagnostics.Of(err)
		if enabled && err != nil {
			t.Fatalf("a sign-on on an installed Machine whose profile enables the firewall was refused: %+v", reported)
		}
		if !enabled && (len(reported) != 1 || reported[0].Code != "ceph.sign-on-firewall-unmanaged") {
			t.Fatalf("a sign-on on an installed Machine whose profile leaves the firewall off was not refused: %+v", reported)
		}
	}
}
