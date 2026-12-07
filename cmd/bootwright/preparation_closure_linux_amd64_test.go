//go:build linux && amd64

package main

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices/mirrorfill"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A managed artifact mirror's fill and the clients mirrored from it are in
// the closure of a discovery that waits for the mirror's server, so the
// preparation fills the mirror before it boots inventory; it runs no
// installation and nothing of the cluster.
func TestThePreparationHoldsTheMirrorFillItsDiscoveryWaitsFor(t *testing.T) {
	t.Parallel()
	state := preparationInputs(t)["lab-physical+managed-mirror-discovery"]
	resolver, options, identity, scope := automaticPreparation(t, "lab-physical+managed-mirror-discovery", state)
	if scope == nil || !slices.Equal(scope.Targets, []string{"metal-discovery"}) {
		t.Fatalf("the automatic preparation scope is %+v", scope)
	}
	prepared, err := lifecycle.PlanPreparationOffline(context.Background(), resolver, options, identity, state, nil, *scope)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	for _, id := range []string{"mirror-files-lab-physical", "controller-mirrored-clients", "os-disk-discovery-metal-discovery"} {
		if _, found := prepared.Plan.Block(id); !found {
			t.Errorf("the preparation does not hold %s", id)
		}
	}
	for _, block := range prepared.Plan.Blocks {
		if strings.HasPrefix(block.ID, "os-install-") || strings.HasPrefix(block.ID, "cluster-") || block.Object == "physical-01" {
			t.Errorf("the preparation runs %s", block.ID)
		}
	}
}

// A capability in the closure that cannot plan for any reason other than the
// missing inventory refuses the preparation as it refuses the full apply,
// instead of leaving its blocks out.
func TestAPreparationRefusesWhatTheFullApplyRefuses(t *testing.T) {
	t.Parallel()
	state := preparationInputs(t)["lab-physical+managed-mirror-discovery"]
	resolver, options, identity, scope := automaticPreparation(t, "lab-physical+managed-mirror-discovery", state)
	planted := plantedResolver{CapabilityResolver: resolver, kind: "ArtifactServer", implementation: mirrorfill.FilesImplementation}
	if _, err := lifecycle.PlanPreparationOffline(context.Background(), planted, options, identity, state, nil, *scope); err == nil || !strings.Contains(err.Error(), "planted plan failure") {
		t.Fatalf("a failing mirror fill prepares: %v", err)
	}
}

// A discovery that waits for a service on a provided Machine holds that
// Machine's own provided-OS steps the service waits for, its update among
// them, and installs nothing.
func TestAPreparationHoldsTheProvidedHostStepsItsServiceWaitsFor(t *testing.T) {
	t.Parallel()
	overlay, err := filepath.Abs(filepath.Join("testdata", "preparation-overlays", "service-on-provided-host"))
	if err != nil {
		t.Fatal(err)
	}
	example := exampleCopyWithout(t, "lab-baremetal", filepath.Join("infra", "components", "ntp.yaml"))
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{example, overlay})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	state, _ := compileAcceptance(t, sources)
	resolver, options, identity, scope := automaticPreparation(t, "service-on-provided-host", state)
	if scope == nil || !slices.Equal(scope.Targets, []string{"metal-discovery"}) {
		t.Fatalf("the automatic preparation scope is %+v", scope)
	}
	prepared, err := lifecycle.PlanPreparationOffline(context.Background(), resolver, options, identity, state, nil, *scope)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	var held []string
	for _, block := range prepared.Plan.Blocks {
		if block.Object == "witness" || block.Object == "lab-ntp" {
			held = append(held, block.ID)
		}
		if strings.HasPrefix(block.ID, "os-install-") {
			t.Errorf("the preparation installs through %s", block.ID)
		}
	}
	if !slices.Equal(held, []string{"machine-hardware-witness", "os-update-witness", "ntp-lab-ntp"}) {
		t.Errorf("the preparation holds %v of the provided host and its service", held)
	}
	if service, _ := prepared.Plan.Block("ntp-lab-ntp"); !slices.Contains(service.Dependencies, "os-update-witness") {
		t.Errorf("the service waits for %v, not its host's update", service.Dependencies)
	}
}

// pendingAgentNodes composes lab-physical with physical-01, and each further
// overlay's Machines, as Agent nodes whose Linux root preflight still awaits
// its identity.
func pendingAgentNodes(t *testing.T, overlays ...string) *compilation.State {
	t.Helper()
	omitted := []string{filepath.Join("infra", "machines", "physical-01.yaml")}
	paths := []string{}
	for _, name := range append([]string{"agent-node-pending"}, overlays...) {
		overlay, err := filepath.Abs(filepath.Join("testdata", "preparation-overlays", name))
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, overlay)
		switch name {
		case "agent-node-pending-second":
			omitted = append(omitted, filepath.Join("infra", "machines", "physical-02.yaml"))
		case "agent-node-pending-port":
			omitted = append(omitted, filepath.Join("clusters", "physical", "cluster.yaml"))
		}
	}
	sources, err := (inputfs.Reader{}).Read(context.Background(), append([]string{exampleCopyWithout(t, "lab-physical", omitted...)}, paths...))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	state, _ := compileAcceptance(t, sources)
	return state
}

// prepareAgentNodes plans the --stage controller discovery of the targets.
func prepareAgentNodes(t *testing.T, state *compilation.State, targets ...string) ([]string, error) {
	t.Helper()
	resolver := inventoriedCapabilities(t)
	options := offlineOptions()
	options.Preparations = discoveryPreparations(resolver)
	identity := lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: "agent-node-pending", Incarnation: "example-incarnation"}
	_, err := lifecycle.PlanOffline(context.Background(), resolver, options, identity, state, nil)
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "plan.object-unsupported" {
		t.Fatalf("the full apply of pending Agent nodes refuses %+v", reported)
	}
	scope := reconciliation.PreparationScope{Kind: options.Preparations[0].Kind, Command: "machine discover", Targets: targets, PreparePrerequisites: true}
	prepared, err := lifecycle.PlanPreparationOffline(context.Background(), resolver, options, identity, state, nil, scope)
	var ids []string
	for _, block := range prepared.Plan.Blocks {
		ids = append(ids, block.ID)
	}
	return ids, err
}

// The Agent-node inventory journey: an Agent node whose Linux root preflight
// still awaits its identity prepares its discovery with --stage controller,
// whichever pending nodes it names and in any order, because the cluster's
// refusal of pending identities alone is the inventory the preparation
// supplies; the full apply still refuses it.
func TestAPendingAgentNodePreparesItsInventory(t *testing.T) {
	t.Parallel()
	prerequisites := []string{"controller-prerequisites", "artifact-server-lab-artifacts", "dns-lab-dns"}
	ids, err := prepareAgentNodes(t, pendingAgentNodes(t), "physical-01")
	if err != nil || !slices.Equal(ids, append(slices.Clone(prerequisites), "machine-physical-01", "os-disk-inventory-physical-01")) {
		t.Fatalf("the pending Agent node prepares %v: %+v", ids, diagnostics.Of(err))
	}
	two := pendingAgentNodes(t, "agent-node-pending-second")
	for _, targets := range [][]string{{"physical-01"}, {"physical-02"}, {"physical-01", "physical-02"}} {
		ids, err := prepareAgentNodes(t, two, targets...)
		if err != nil {
			t.Errorf("two pending nodes, targets %v: %+v", targets, diagnostics.Of(err))
			continue
		}
		for _, target := range targets {
			if !slices.Contains(ids, "os-disk-inventory-"+target) {
				t.Errorf("two pending nodes, targets %v prepare %v", targets, ids)
			}
		}
	}
}

// A pending Agent node sets aside only the refusal of pending identities: a
// cluster that also declares what the installer cannot serve still refuses
// the preparation as it refuses the full apply.
func TestAPendingAgentNodeMasksNoOtherClusterRefusal(t *testing.T) {
	t.Parallel()
	_, err := prepareAgentNodes(t, pendingAgentNodes(t, "agent-node-pending-port"), "physical-01")
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "plan.object-unsupported" || !strings.Contains(reported[0].Message, "Machine/physical-01 declares a Linux root preflight") {
		t.Fatalf("a pending node beside an unserved API port prepares or refuses otherwise: %+v", reported)
	}
}

// installedHostServer composes lab-baremetal with a Machine whose root disk is
// discovered and its NTP server placed on metal-01, which Bootwright installs.
func installedHostServer(t *testing.T) *compilation.State {
	t.Helper()
	discovery, err := filepath.Abs(filepath.Join("testdata", "preparation-overlays", "service-on-installed-host"))
	if err != nil {
		t.Fatal(err)
	}
	example := exampleCopyWithout(t, "lab-baremetal", filepath.Join("infra", "components", "ntp.yaml"), filepath.Join("infra", "machines", "metal-01.yaml"))
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{example, discovery})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	state, _ := compileAcceptance(t, sources)
	return state
}

// A discovery that waits for a service placed on a Machine that needs
// installation refuses before it plans, naming the block that needs it, the
// service, the Machine and the exit; the exit, the service on the controller,
// prepares.
func TestAPreparationNeedingAnInstalledHostsServerRefusesWithItsExit(t *testing.T) {
	t.Parallel()
	state := installedHostServer(t)
	resolver, options, identity, scope := automaticPreparation(t, "service-on-installed-host", state)
	if scope == nil || !slices.Equal(scope.Targets, []string{"metal-discovery"}) {
		t.Fatalf("the automatic preparation scope is %+v", scope)
	}
	_, err := lifecycle.PlanPreparationOffline(context.Background(), resolver, options, identity, state, nil, *scope)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "prepare.refused" {
		t.Fatalf("the preparation refuses %+v", reported)
	}
	for _, named := range []string{"ntp-lab-ntp", "NTPServer/lab-ntp", "Machine/metal-01 from os-install"} {
		if !strings.Contains(reported[0].Message, named) {
			t.Errorf("the refusal %q does not name %s", reported[0].Message, named)
		}
	}
	if !strings.Contains(reported[0].Remediation, "place NTPServer/lab-ntp on the controller Machine") || !strings.Contains(reported[0].Remediation, "apply") {
		t.Errorf("the refusal names the exit %q", reported[0].Remediation)
	}
	exit := preparationInputs(t)["lab-baremetal+discovery"]
	resolver, options, identity, scope = automaticPreparation(t, "lab-baremetal+discovery", exit)
	if scope == nil {
		t.Fatal("the exit input needs no preparation")
	}
	if _, err := lifecycle.PlanPreparationOffline(context.Background(), resolver, options, identity, exit, nil, *scope); err != nil {
		t.Fatalf("the exit, the server on the controller, refuses %v", diagnostics.Of(err))
	}
}
