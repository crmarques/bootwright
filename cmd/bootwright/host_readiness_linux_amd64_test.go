package main

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestTheMirrorHostPlansRegistryBeforeTimeAndAfterHostname(t *testing.T) {
	t.Parallel()
	const fixture = "lab-rhel-mirror-host"
	state, _ := compileAcceptance(t, corpusSources(t, fixture))
	objects := state.Effective().Objects()
	for index, object := range objects {
		if object.Kind() == api.Machine && object.Name() == "mirror" {
			objects[index] = object.WithSpec(object.Spec().WithPath(api.MapValue(), "os", "provided", "hostname"))
		}
	}
	catalog := api.NewCatalog(objects)
	state = compilation.NewState(catalog, catalog, nil)
	planned, err := planOffline(t, state, fixture)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	readiness := machine.HostReadinessOf(planned.Definitions)["mirror"]
	var order []string
	for _, step := range readiness.Steps {
		order = append(order, step.Provision.Family)
	}
	if readiness.Machine != "mirror" || !slices.Equal(order, []string{machine.HardwareFamily, machine.ProvidedHostnameFamily, machine.ProvidedTimeFamily}) {
		t.Fatalf("mirror readiness = %+v", readiness)
	}
	time := readiness.Steps[2]
	ntp := reconciliation.ObjectRef{Kind: "NTPServer", Object: "lab-ntp", Family: infrastructureservices.ManagedServiceFamily}
	if time.Field != "spec.os.provided.ntp" || !slices.Contains(time.Sources, ntp) {
		t.Fatalf("mirror time sources = %+v", time)
	}
	const registry = "registry-mirror-registry"
	var traced bool
	for _, edge := range planned.Origins {
		if edge.Block == registry && edge.Dependency == "os-hostname-mirror" {
			traced = slices.ContainsFunc(edge.Origins, func(origin string) bool {
				return strings.HasPrefix(origin, lifecycle.OriginHostReadiness+" ")
			})
		}
	}
	if !traced {
		t.Error("the hostname edge has no host readiness origin")
	}
	for id, prerequisite := range map[string]string{
		registry:         "os-hostname-mirror",
		"ntp-lab-ntp":    registry,
		"os-time-mirror": "ntp-lab-ntp",
	} {
		block, found := planned.Plan.Block(id)
		if !found || !slices.Contains(block.Dependencies, prerequisite) {
			t.Errorf("%s waits for %v, missing %s", id, block.Dependencies, prerequisite)
		}
	}
}

func TestRegistrationAndClaimPrecedeDirectFirewallPreparation(t *testing.T) {
	t.Parallel()
	const fixture, host = "env-ha-shape", "ceph-dc3-arbiter"
	state, _ := compileAcceptance(t, corpusSources(t, fixture))
	plan, err := productionPlan(t, state, fixture)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	id := hostfirewall.FirewallPreparationBlockID(host)
	block, found := plan.Block(id)
	if !found {
		t.Fatalf("no firewall preparation for %s", host)
	}
	for _, prerequisite := range []string{"machine-hardware-" + host, "os-registration-" + host} {
		if !slices.Contains(block.Dependencies, prerequisite) {
			t.Errorf("%s waits for %v, missing %s", id, block.Dependencies, prerequisite)
		}
	}
}
