package diskdiscovery

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/installationtest"
	"github.com/crmarques/bootwright/internal/managedos/installfixtures"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const agentNode = "metal-01"

func preflightRoot(identity bool) api.Value {
	root := api.MapValue(field("linuxPreflight", api.MapValue(field("imageRef", api.StringValue(installfixtures.BootImage().Name())), field("sshPort", api.IntegerValue("2222")))))
	if identity {
		root = root.With("wwn", api.StringValue("0x5000000000000001")).With("serialNumber", api.StringValue("EXAMPLE-RAID")).With("sizeBytes", api.IntegerValue("1073741824"))
	}
	return root
}

func agentNodeCatalog(t *testing.T, root api.Value) api.Catalog {
	t.Helper()
	base := discoveryCatalog()
	image := installfixtures.BootImage()
	image = image.WithSpec(image.Spec().With("checksum", api.StringValue(installationtest.BootDigest)))
	objects := slices.DeleteFunc(base.Objects(), func(o api.Object) bool { return o.Kind() == api.MachineImage && o.Name() == image.Name() })
	found := false
	for index, object := range objects {
		if object.Kind() != api.Machine || object.Name() != agentNode {
			continue
		}
		profile, _ := base.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(object))
		selection := profile.Spec().Get("installer", "anaconda", "redfishVirtualMedia", "artifactServerEndpoint")
		spec := object.Spec().With("os", api.MapValue(field("clusterInstalled", api.MapValue())))
		objects[index] = object.WithSpec(spec.WithPath(root, "hardware", "rootDisk"))
		agent := api.MapValue().WithPath(selection, "redfishVirtualMedia", "artifactServerEndpoint")
		objects = append(objects, api.NewObject(api.OpenShiftCluster, "edge", api.Value{}, api.MapValue(
			field("install", api.MapValue(field("agent", agent))),
			field("nodes", api.ListValue(api.MapValue(field("machineRef", api.StringValue(object.Name()))))),
		)))
		found = true
	}
	if !found {
		t.Fatalf("the discovery catalog has no %s", agentNode)
	}
	return api.NewCatalog(append(objects, image))
}

func agentPlanInput(catalog api.Catalog, scope *reconciliation.PreparationScope, evidence func(context.Context, string, string) ([]lifecycle.BlockEvidence, error)) lifecycle.PlanInput {
	return lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: testContext}, Controller: "controller",
		State: compilation.NewState(catalog, catalog, nil), Preparation: scope, AppliedEvidence: evidence}
}

func inventoryScope() *reconciliation.PreparationScope {
	return &reconciliation.PreparationScope{Kind: DiscoveryPreparation, Command: "machine discover", Targets: []string{agentNode}}
}

func TestAgentNodeInventoriesBeforeItsRootIdentityIsDeclared(t *testing.T) {
	catalog := agentNodeCatalog(t, preflightRoot(false))
	plan, err := New(nil).WithMedia(labMedia()).Plan(context.Background(), agentPlanInput(catalog, inventoryScope(), nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Definitions) != 1 || plan.Definitions[0].ID != InventoryBlockID(agentNode) || plan.Definitions[0].Stage != reconciliation.StageMachines {
		t.Fatalf("inventory blocks = %+v", plan.Definitions)
	}
	r, err := DecodeDiscoveryRequest(plan.Definitions[0].Request)
	if err != nil || r.Agent != nil || r.Inventory != InventoryBoot || r.BootMedia.SHA256 != installationtest.BootDigest || r.SSH.Port != 2222 || !agentInventory(r) {
		t.Fatalf("inventory request = %+v (%v)", r, err)
	}
	if strings.Contains(plan.Definitions[0].Description, "prove") || !slices.Contains(plan.Definitions[0].Impacts, "power-off "+agentNode) {
		t.Fatalf("inventory presentation = %q %v", plan.Definitions[0].Description, plan.Definitions[0].Impacts)
	}
}

func TestAnAgentApplyRefusesARootIdentityStillPending(t *testing.T) {
	catalog := agentNodeCatalog(t, preflightRoot(false))
	_, err := New(nil).WithMedia(labMedia()).Plan(context.Background(), agentPlanInput(catalog, nil, nil))
	report := diagnostics.Of(err)
	if len(report) != 1 || !strings.Contains(report[0].Remediation, "bootwright machine discover --name "+agentNode) ||
		!strings.Contains(report[0].Remediation, "bootwright machine inventory --name "+agentNode) {
		t.Fatalf("pending root identity = %+v", report)
	}
}

func TestAnAgentApplyKeepsThePreparedInventoryUnchangedBesideItsPreflight(t *testing.T) {
	owner := New(nil).WithMedia(labMedia())
	prepared, err := owner.Plan(context.Background(), agentPlanInput(agentNodeCatalog(t, preflightRoot(false)), inventoryScope(), nil))
	if err != nil || len(prepared.Definitions) != 1 {
		t.Fatalf("prepared plan = %+v (%v)", prepared.Definitions, err)
	}
	declared := agentNodeCatalog(t, preflightRoot(true))
	owned := func(_ context.Context, kind, object string) ([]lifecycle.BlockEvidence, error) {
		if kind != installation.Kind || object != agentNode {
			return nil, nil
		}
		return []lifecycle.BlockEvidence{{Implementation: DiscoveryImplementation, Object: agentNode, Block: reconciliation.Block{BlockDefinition: prepared.Definitions[0]}}}, nil
	}
	plan, err := owner.Plan(context.Background(), agentPlanInput(declared, nil, owned))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Definitions) != 2 || plan.Definitions[0].ID != InventoryBlockID(agentNode) || plan.Definitions[1].ID != DiscoveryBlockID(agentNode) ||
		plan.Definitions[1].Stage != reconciliation.StageClusters {
		t.Fatalf("apply after inventory = %+v", plan.Definitions)
	}
	if !bytes.Equal(plan.Definitions[0].Request, prepared.Definitions[0].Request) {
		t.Fatalf("declaring the root changed the prepared inventory request:\n%s\n%s", prepared.Definitions[0].Request, plan.Definitions[0].Request)
	}
	fresh, err := owner.Plan(context.Background(), agentPlanInput(declared, nil, func(context.Context, string, string) ([]lifecycle.BlockEvidence, error) { return nil, nil }))
	if err != nil || len(fresh.Definitions) != 1 || fresh.Definitions[0].ID != DiscoveryBlockID(agentNode) {
		t.Fatalf("apply without a prepared inventory = %+v (%v)", fresh.Definitions, err)
	}
	roots, _, err := owner.Roots(context.Background(), agentPlanInput(declared, nil, owned))
	if err != nil || len(roots) != 0 {
		t.Fatalf("Agent inventory entered the RHEL root proofs: %v (%v)", roots, err)
	}
}

func TestAgentNodeDiscoveryAdmitsOnlyANodeOfAnUnownedCluster(t *testing.T) {
	catalog := agentNodeCatalog(t, preflightRoot(false))
	scope := inventoryScope()
	for _, tc := range []struct {
		name  string
		owned []string
		code  string
	}{
		{name: "unowned cluster", code: "discovery.prerequisites-missing"},
		{name: "owned cluster", owned: []string{string(api.OpenShiftCluster)}, code: "discovery.machine-installed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := func(_ context.Context, kind, _ string) ([]lifecycle.BlockEvidence, error) {
				if slices.Contains(tc.owned, kind) {
					return []lifecycle.BlockEvidence{{Implementation: "cluster-media-agent-v1", State: reconciliation.BlockFailed}}, nil
				}
				return nil, nil
			}
			err := New(nil).WithMedia(labMedia()).ValidatePreparation(context.Background(), agentPlanInput(catalog, scope, evidence), *scope)
			if report := diagnostics.Of(err); len(report) != 1 || report[0].Code != tc.code {
				t.Fatalf("validation = %+v", report)
			}
		})
	}
	plain := agentNodeCatalog(t, api.MapValue(field("bootVolume", api.MapValue())))
	err := New(nil).WithMedia(labMedia()).ValidatePreparation(context.Background(), agentPlanInput(plain, scope, func(context.Context, string, string) ([]lifecycle.BlockEvidence, error) { return nil, nil }), *scope)
	if report := diagnostics.Of(err); len(report) != 1 || report[0].Code != "api.invariant" {
		t.Fatalf("an Agent node without a Linux preflight = %+v", report)
	}
}

func TestAnAgentRootRefinementAcceptsOnlyTheRecordedSoleDisk(t *testing.T) {
	before := agentNodeCatalog(t, preflightRoot(false))
	after := agentNodeCatalog(t, preflightRoot(true))
	sole := inventoryDisk("EXAMPLE-RAID", "0x5000000000000001", 1<<30)
	recorded := func(disks ...diskselection.Disk) func(string) (DiscoveryInventory, bool, error) {
		return func(name string) (DiscoveryInventory, bool, error) {
			return DiscoveryInventory{Machine: name, Source: diskselection.SourceLinux, Disks: disks}, len(disks) != 0, nil
		}
	}
	if err := New(nil).refinement(before, after, reconciliation.Plan{}, nil, recorded(sole)); err != nil {
		t.Fatal(err)
	}
	resized := sole
	resized.SizeBytes += 4096
	for name, inventory := range map[string]func(string) (DiscoveryInventory, bool, error){
		"no inventory":    recorded(),
		"other capacity":  recorded(resized),
		"additional disk": recorded(sole, inventoryDisk("EXAMPLE-OTHER", "0x5000000000000002", 1<<30)),
	} {
		err := New(nil).refinement(before, after, reconciliation.Plan{}, nil, inventory)
		if report := diagnostics.Of(err); len(report) != 1 || report[0].Code != "discovery.refinement-refused" {
			t.Fatalf("%s = %+v", name, report)
		}
	}
	moved := agentNodeCatalog(t, preflightRoot(true).WithPath(api.IntegerValue("22"), "linuxPreflight", "sshPort"))
	if err := New(nil).refinement(before, moved, reconciliation.Plan{}, nil, recorded(sole)); err == nil {
		t.Fatal("a changed inventory request was admitted after preparation")
	}
}

func TestTheExplicitInventoryAnswersBeforeAnAgentPreflight(t *testing.T) {
	record := func(agent bool, serial string) lifecycle.BlockEvidence {
		request := DiscoveryRequest{Identity: installation.Identity{Context: testContext, Object: agentNode, Block: InventoryBlockID(agentNode)}, Inventory: InventoryBoot,
			BootMedia: installation.Media{SHA256: strings.Repeat("b", 64)}, Interfaces: []installation.Interface{{MACAddress: "52:54:00:9a:1b:01"}}, Version: DiscoveryVersion}
		if agent {
			request.Identity.Block = DiscoveryBlockID(agentNode)
			request.Agent = &AgentPreflight{Cluster: "edge"}
		}
		wire, err := request.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		digest := strings.Repeat(map[bool]string{true: "c", false: "d"}[agent], 64)
		operation := "op-" + strings.Repeat(map[bool]string{true: "1", false: "2"}[agent], 32)
		report := diskselection.Report{Version: diskselection.Version, Source: diskselection.SourceLinux, Disks: []diskselection.Disk{inventoryDisk(serial, "0x5000000000000001", 1<<30)},
			Binding: diskselection.Binding{Attempt: "attempt-000001", Context: testContext, Incarnation: "example", Operation: operation, Machine: agentNode,
				UUID: "11111111-2222-3333-4444-555555555555", MACs: []string{"52:54:00:9a:1b:01"}, RequestDigest: digest, MediaSHA256: request.BootMedia.SHA256,
				ToolDigest: DiscoveryContentDigest(), Nonce: strings.Repeat("e", 64)}}
		encoded, err := report.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		evidence, err := json.Marshal(DiscoveryEvidence{Completed: true, Cleaned: true, Report: encoded, Request: digest, Version: DiscoveryVersion})
		if err != nil {
			t.Fatal(err)
		}
		return lifecycle.BlockEvidence{Operation: operation, Object: agentNode, Implementation: DiscoveryImplementation, Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: evidence,
			Block: reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: request.Identity.Block, ContentDigest: DiscoveryContentDigest(), Request: wire}, RequestDigest: digest}}
	}
	preflight, explicit := record(true, "EXAMPLE-PREFLIGHT"), record(false, "EXAMPLE-INVENTORY")
	for name, tc := range map[string]struct {
		records []lifecycle.BlockEvidence
		serial  string
	}{
		"both":           {records: []lifecycle.BlockEvidence{preflight, explicit}, serial: "EXAMPLE-INVENTORY"},
		"preflight only": {records: []lifecycle.BlockEvidence{preflight}, serial: "EXAMPLE-PREFLIGHT"},
	} {
		inventory, found, err := RecordedInventory(agentNode, tc.records)
		if err != nil || !found || len(inventory.Disks) != 1 || inventory.Disks[0].SerialNumber != tc.serial {
			t.Fatalf("%s = %+v %v (%v)", name, inventory, found, err)
		}
	}
	inventory, _, _ := RecordedInventory(agentNode, []lifecycle.BlockEvidence{explicit})
	if root := inventory.Root; root == nil || root.SerialNumber != "EXAMPLE-INVENTORY" {
		t.Fatalf("declarable root = %+v", root)
	}
	if root := declarableRoot(diskselection.SourceLinux, append(inventory.Disks, inventoryDisk("EXAMPLE-OTHER", "0x5000000000000002", 1<<30))); root != nil {
		t.Fatal("a root was offered beside another disk")
	}
}
