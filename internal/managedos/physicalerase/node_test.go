package physicalerase

import (
	"context"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/installationtest"
	"github.com/crmarques/bootwright/internal/managedos/installfixtures"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var testClusterInstall = ClusterInstall{Block: func(cluster string) string { return "cluster-install-" + cluster }, Implementation: "cluster-install-agent-v1"}

func clusterNodeCatalog(imageRef bool) api.Catalog {
	machine := eraseMachine()
	base := labCatalog(metalProvider(), machine, sshKeySecret(api.MapValue(field("generated", api.MapValue()))))
	image := installfixtures.BootImage()
	image = image.WithSpec(image.Spec().With("checksum", api.StringValue(installationtest.BootDigest)))
	objects := slices.DeleteFunc(base.Objects(), func(o api.Object) bool { return o.Kind() == api.MachineImage && o.Name() == image.Name() })
	profile, _ := base.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(machine))
	selection := profile.Spec().Get("installer", "anaconda", "redfishVirtualMedia", "artifactServerEndpoint")
	for index, object := range objects {
		if object.Kind() != api.Machine || object.Name() != machine.Name() {
			continue
		}
		spec := object.Spec().With("os", api.MapValue(field("clusterInstalled", api.MapValue())))
		if imageRef {
			spec = spec.WithPath(api.StringValue(image.Name()), "hardware", "eraseImageRef")
		}
		objects[index] = object.WithSpec(spec)
	}
	agent := api.MapValue().WithPath(selection, "redfishVirtualMedia", "artifactServerEndpoint")
	objects = append(objects, image, api.NewObject(api.OpenShiftCluster, "edge", api.Value{}, api.MapValue(
		field("install", api.MapValue(field("agent", agent))),
		field("nodes", api.ListValue(api.MapValue(field("machineRef", api.StringValue(machine.Name()))))),
	)))
	return api.NewCatalog(objects)
}

func plannedNode(t *testing.T, capability Capability, catalog api.Catalog) (lifecycle.CapabilityPlan, error) {
	t.Helper()
	input := planInput(reconciliation.Destroy)
	input.State = compilation.NewState(catalog, catalog, nil)
	return capability.WithMedia(labMedia()).Plan(context.Background(), input)
}

func TestAClusterNodesEraseBootsItsPinnedImageOnTheBootNetworkOfItsDeclaredNetwork(t *testing.T) {
	plan, err := plannedNode(t, New(nil).WithClusterInstall(testClusterInstall), clusterNodeCatalog(true))
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v (%v)", plan.Definitions, diagnostics.Of(err))
	}
	definition := plan.Definitions[0]
	request, err := DecodeEraseRequest(definition.Request)
	if err != nil {
		t.Fatal(err)
	}
	if request.Original != (EraseOriginal{Block: "cluster-install-edge", Implementation: testClusterInstall.Implementation, Installer: OriginalAgent}) {
		t.Fatalf("original = %+v", request.Original)
	}
	if request.Source.BootMedia.SHA256 != installationtest.BootDigest || request.Source.FleetKeyRef == "" || len(request.Source.InstallerArguments) == 0 {
		t.Fatalf("source = %+v", request.Source)
	}
	if reason := installation.ValidateBootNetwork(request.Network); reason != "" || request.Network.Address != request.Source.Address || request.Source.Address == "" {
		t.Fatalf("network = %+v (%s)", request.Network, reason)
	}
	if !strings.Contains(request.Publication.Path, "/private/os-erase/machines/"+definition.Object+"/") || !strings.HasPrefix(request.Publication.URL, "https://") {
		t.Fatalf("publication = %+v", request.Publication)
	}
	removal, err := New(nil).Removal(context.Background(), reconciliation.Block{BlockDefinition: definition})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if consumes := reconciliation.ConsumedBy(removal.Effects); request.Root.Disposition != RootErased || !slices.Equal(consumes, []string{reconciliation.AuthorizationDataLoss}) {
		t.Fatalf("root = %+v, consumes %v", request.Root, consumes)
	}
	if !slices.ContainsFunc(definition.Requires, func(ref reconciliation.ObjectRef) bool { return ref.Kind == "ArtifactServer" }) {
		t.Fatalf("requires = %+v", definition.Requires)
	}
}

func TestAClusterNodeEraseRefusesWithoutItsImageOrTheClusterInstallContract(t *testing.T) {
	if _, err := plannedNode(t, New(nil).WithClusterInstall(testClusterInstall), clusterNodeCatalog(false)); err == nil {
		t.Fatal("a cluster node with no erase image planned an erase")
	}
	if _, err := plannedNode(t, New(nil), clusterNodeCatalog(true)); err == nil {
		t.Fatal("a cluster node erase planned with no cluster installation contract")
	}
}

func TestAClusterNodeEraseReadsItsClusterInstallationsRecords(t *testing.T) {
	plan, err := plannedNode(t, New(nil).WithClusterInstall(testClusterInstall), clusterNodeCatalog(true))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	request, _ := DecodeEraseRequest(plan.Definitions[0].Request)
	cluster := func(state reconciliation.BlockState, evidence string, implementation string) []lifecycle.BlockEvidence {
		definition := reconciliation.BlockDefinition{ID: "cluster-install-edge", Kind: string(api.OpenShiftCluster), Object: "edge", Implementation: implementation, Request: []byte(`{"version":"x"}`)}
		digest, _ := reconciliation.RequestDigest(definition)
		record := lifecycle.BlockEvidence{Kind: definition.Kind, Object: "edge", Implementation: implementation, Verb: reconciliation.Apply, State: state, Block: reconciliation.Block{BlockDefinition: definition, RequestDigest: digest}}
		if evidence != "" {
			record.Evidence = []byte(evidence)
		}
		return []lifecycle.BlockEvidence{record}
	}
	for name, test := range map[string]struct {
		records []lifecycle.BlockEvidence
		started bool
		refused bool
	}{
		"never attempted":           {cluster(reconciliation.BlockPending, "", testClusterInstall.Implementation), false, false},
		"attempted":                 {prepared(cluster(reconciliation.BlockFailed, `{"booted":true}`, testClusterInstall.Implementation)), true, false},
		"another installer's block": {cluster(reconciliation.BlockDone, `{}`, "cluster-install-other-v1"), false, true},
		"no record":                 {nil, false, true},
	} {
		started, err := New(nil).WithClusterInstall(testClusterInstall).installationStarted(lifecycle.Execution{OriginalRemovalDependents: test.records}, request)
		if (err != nil) != test.refused || started != test.started {
			t.Errorf("%s: started %v (%v)", name, started, err)
		}
	}
	if wwn, err := installedRootWWN(lifecycle.Execution{OriginalRemovalDependents: cluster(reconciliation.BlockDone, `{}`, testClusterInstall.Implementation)}, request); err != nil || wwn != "" {
		t.Fatalf("a cluster node's recorded root WWN = %q (%v)", wwn, err)
	}
}

func prepared(records []lifecycle.BlockEvidence) []lifecycle.BlockEvidence {
	records[0].Prepared = true
	return records
}

func TestAClusterNodeWhoseInstallNeverInsertedMediaFreezesNothingToErase(t *testing.T) {
	plan, err := plannedNode(t, New(nil).WithClusterInstall(testClusterInstall), clusterNodeCatalog(true))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	request, _ := DecodeEraseRequest(plan.Definitions[0].Request)
	original := func(state reconciliation.BlockState, codes []string, evidence string, prepared bool) lifecycle.BlockEvidence {
		definition := reconciliation.BlockDefinition{ID: "cluster-install-edge", Kind: string(api.OpenShiftCluster), Object: "edge", Implementation: testClusterInstall.Implementation, Request: []byte(`{"version":"x"}`)}
		digest, _ := reconciliation.RequestDigest(definition)
		record := lifecycle.BlockEvidence{Kind: definition.Kind, Object: "edge", Implementation: definition.Implementation, Verb: reconciliation.Apply, State: state,
			Attempts: len(codes), FailureCodes: codes, Prepared: prepared, Block: reconciliation.Block{BlockDefinition: definition, RequestDigest: digest}}
		if evidence != "" {
			record.Evidence = []byte(evidence)
		}
		return record
	}
	unhanded, handed := `{"unhanded":true}`, `{"unhanded":false}`
	var read []string
	install := testClusterInstall
	install.NoneHanded = func(evidence []byte, digest string) bool {
		read = append(read, digest)
		return string(evidence) == unhanded
	}
	capability := New(nil).WithClusterInstall(install)
	for name, test := range map[string]struct {
		original lifecycle.BlockEvidence
		started  bool
		reads    bool
	}{
		"a pre-boot refusal":                        {original(reconciliation.BlockFailed, []string{"preboot.hardware-mismatch"}, "", false), false, false},
		"a refused registration, twice":             {original(reconciliation.BlockFailed, []string{"openshift.registration", "openshift.registration"}, "", false), false, false},
		"an attempt stopped before its boot":        {original(reconciliation.BlockUnknown, []string{""}, unhanded, false), false, true},
		"a recorded boot":                           {original(reconciliation.BlockFailed, []string{"preboot.hardware-mismatch"}, "", true), true, false},
		"a completed install":                       {original(reconciliation.BlockDone, []string{""}, unhanded, false), true, false},
		"evidence that a node may have been handed": {original(reconciliation.BlockFailed, []string{""}, handed, false), true, true},
	} {
		read = nil
		started, err := capability.installationStarted(lifecycle.Execution{OriginalRemovalDependents: []lifecycle.BlockEvidence{test.original}}, request)
		if err != nil || started != test.started || (len(read) != 0) != test.reads || test.reads && read[0] != test.original.Block.RequestDigest {
			t.Errorf("%s: started %v (%v) reading %v, want %v", name, started, err, read, test.started)
		}
		canonical, _ := request.Canonical()
		block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: canonical}, RequestDigest: strings.Repeat("a", 64)}
		if frozen := recordsNoAction(capability, block, lifecycle.RemovalRecords{Dependents: []lifecycle.BlockEvidence{test.original}}); frozen == test.started {
			t.Errorf("%s: froze nothing to erase = %v", name, frozen)
		}
	}
	if started, _ := New(nil).WithClusterInstall(testClusterInstall).installationStarted(lifecycle.Execution{OriginalRemovalDependents: []lifecycle.BlockEvidence{
		original(reconciliation.BlockFailed, []string{""}, unhanded, false)}}, request); !started {
		t.Error("an erase with no reader of the installation's evidence read it as no node handed")
	}
}
