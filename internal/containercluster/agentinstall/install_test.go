package agentinstall

import (
	"context"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

func installPlan(t *testing.T, catalog api.Catalog, verb reconciliation.Verb) lifecycle.CapabilityPlan {
	t.Helper()
	plan, err := NewInstall(nil).Plan(context.Background(), lifecycle.PlanInput{
		Verb: verb, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext},
	})
	if err != nil {
		t.Fatalf("planning: %v", err)
	}
	return plan
}

// retainedClients is a host whose controller stage published both the
// installer and the clients of one release, with the closure that stage
// selects.
func retainedClients() (prerequisites.StorageView, []prerequisites.ToolDefinition) {
	tools := []prerequisites.ToolDefinition{
		{
			Kind: "openshift-install", Compatibility: "openshift", Version: "4.21.15",
			Files: []prerequisites.ToolFile{{
				Member: "openshift-install",
				Path:   "tools/openshift-install/openshift/4.21.15/openshift-install",
			}},
		},
		{
			Kind: "openshift-clients", Compatibility: "openshift", Version: "4.21.15",
			Files: []prerequisites.ToolFile{
				{Member: "oc", Path: "tools/openshift-clients/openshift/4.21.15/oc"},
				{Member: "kubectl", Path: "tools/openshift-clients/openshift/4.21.15/kubectl"},
			},
		},
	}
	entries := make([]prerequisites.BundleEntry, 0, 3)
	for _, definition := range tools {
		for _, file := range definition.Files {
			entries = append(entries, prerequisites.BundleEntry{Path: file.Path, Executable: true})
		}
	}
	return prerequisites.StorageView{
		OpenBundle: func(_ context.Context, id string) (prerequisites.BundleArea, error) {
			if id != prerequisites.ToolsDigest(tools) {
				return nil, nil
			}
			return fakeArea{path: "/var/lib/bootwright/controller/clients/" + id, entries: entries}, nil
		},
	}, tools
}

func installExecution(t *testing.T, catalog api.Catalog, digest string) (lifecycle.Execution, InstallRequest) {
	t.Helper()
	_, requests, _, err := Requests(catalog, "controller", testContext)
	if err != nil || len(requests) != 1 {
		t.Fatalf("deriving: %v", err)
	}
	canonical, err := requests[0].Canonical()
	if err != nil {
		t.Fatal(err)
	}
	material := map[string]secrets.Material{}
	for _, reference := range requests[0].SecretReferences() {
		material[reference] = secrets.NewMaterial(nil)
	}
	return lifecycle.Execution{
		Block: reconciliation.Block{
			BlockDefinition: reconciliation.BlockDefinition{ID: InstallBlockID("sno"), Request: canonical},
			RequestDigest:   digest,
		},
		Material:   material,
		LocateTool: locatorOver(retainedClients()),
	}, requests[0]
}

// anchorIdentity is how the inspection names this build: the domain-separated
// SHA-256 of the administrator client certificate in the kubeconfig its
// installer wrote with the image, here the digest of the upstream-faithful work
// area in test_containercluster_install_inspect.py. foreignAnswer is what the
// state read records when an API answers but rejects that kubeconfig
// (roles/containercluster_install_agent/tasks/state.yml).
const (
	anchorIdentity = "17edaacca4b95042edb9ca00270c5c837fd3db4b8c1f76174c9973e40e3ce7b7"
	foreignAnswer  = "foreign"
)

func installEvidence(t *testing.T, digest string, mutate func(*InstallEvidence)) json.RawMessage {
	t.Helper()
	evidence := InstallEvidence{
		Cluster: anchorIdentity, Completed: true, Identity: anchorIdentity, Media: []string{}, Missing: []string{},
		OwnMedia: []string{}, Postcondition: true, Powered: []string{"sno-01"}, Release: "4.21.15", Request: digest,
	}
	if mutate != nil {
		mutate(&evidence)
	}
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// One block is planned per cluster. It waits for the image its own media block
// publishes, and for every node and service its installation uses.
func TestInstallPlanWaitsForItsMediaAndItsNodes(t *testing.T) {
	plan := installPlan(t, singleNodeCatalog(), reconciliation.Apply)
	if len(plan.Definitions) != 1 {
		t.Fatalf("definitions = %d", len(plan.Definitions))
	}
	definition := plan.Definitions[0]
	if definition.ID != "cluster-install-sno" || definition.Stage != reconciliation.StageClusters {
		t.Fatalf("definition = %+v", definition)
	}
	if len(definition.Dependencies) != 0 || !slices.Contains(definition.Requires, reconciliation.ObjectRef{Kind: Kind, Object: "sno", Family: MediaFamily}) {
		t.Fatalf("dependencies = %v, requires = %+v", definition.Dependencies, definition.Requires)
	}
	if !slices.Contains(definition.Requires, (reconciliation.ObjectRef{Kind: "Machine", Object: "sno-01", Family: substrate.MachineFamily})) {
		t.Fatalf("requires = %+v", definition.Requires)
	}
	for _, needed := range []reconciliation.ObjectRef{
		{Kind: "DNSServer", Object: "lab-dns", Family: "managed-service"}, {Kind: "NTPServer", Object: "lab-ntp", Family: "managed-service"},
	} {
		if !slices.Contains(definition.Requires, needed) {
			t.Fatalf("requires = %+v, missing %+v", definition.Requires, needed)
		}
	}
	if len(plan.Reservations) != 0 {
		t.Fatalf("an installation claimed host resources: %+v", plan.Reservations)
	}
	if !slices.Equal(plan.Secrets, []string{"artifact-server-tls", "lab-bmc-credentials", "lab-bmc-tls"}) {
		t.Fatalf("secrets = %v", plan.Secrets)
	}
}

// Physical installation consumes authorization to erase each node's existing
// contents. Removal only releases media and retains the installed disks.
func TestPhysicalInstallationConsumesAuthorizationAndRemovalRetainsDisks(t *testing.T) {
	virtual := installPlan(t, singleNodeCatalog(), reconciliation.Apply)
	if len(virtual.Definitions[0].Consumes) != 0 {
		t.Fatalf("virtual consumes %v", virtual.Definitions[0].Consumes)
	}
	physical := installPlan(t, physicalCatalog(), reconciliation.Apply)
	if len(reconciliation.ConsumedBy(physical.Definitions[0].Applies)) != 1 {
		t.Fatalf("physical consumes %v", physical.Definitions[0].Applies)
	}
	for _, catalog := range []api.Catalog{singleNodeCatalog(), physicalCatalog()} {
		removal := installPlan(t, catalog, reconciliation.Destroy)
		if len(removal.Definitions[0].Consumes) != 0 {
			t.Fatalf("removal consumes %v", removal.Definitions[0].Consumes)
		}
		for _, impact := range removal.Definitions[0].Impacts {
			if !strings.HasPrefix(impact, "eject-") {
				t.Fatalf("retaining destroy: %s", impact)
			}
		}
	}
}

func TestNoNodeHandedReadsAnUnmarkedAreaNoNodeRunsOrHoldsMediaFrom(t *testing.T) {
	clean := `{"absent":false,"booted":false,"cluster":"","completed":false,"identity":"","inserted":false,"media":[],"missing":[],"ownMedia":[],"postcondition":false,"powered":[],"release":"","request":"` + testDigest + `","restored":false}`
	if !NoNodeHanded([]byte(clean), testDigest) {
		t.Fatal("an unmarked area with no insert, no running node and no media reads as a node handed")
	}
	for name, changed := range map[string]string{
		"an insert record":     strings.Replace(clean, `"inserted":false`, `"inserted":true`, 1),
		"a boot mark":          strings.Replace(clean, `"booted":false`, `"booted":true`, 1),
		"a running node":       strings.Replace(clean, `"powered":[]`, `"powered":["metal-01"]`, 1),
		"presented media":      strings.Replace(clean, `"media":[]`, `"media":["metal-01"]`, 1),
		"an answering cluster": strings.Replace(clean, `"cluster":""`, `"cluster":"other"`, 1),
		"another request":      strings.Replace(clean, testDigest, strings.Repeat("b", 64), 1),
		"no insert answer":     strings.Replace(clean, `"inserted":false,`, ``, 1),
		"malformed":            `{`,
	} {
		if NoNodeHanded([]byte(changed), testDigest) {
			t.Errorf("%s reads as no node handed", name)
		}
	}
}

func TestAPhysicalClusterRetainsItsDataOnEachNodesRootSoAnEraseCoversItsOwnNode(t *testing.T) {
	data := func(catalog api.Catalog) []string {
		removal, err := NewInstall(nil).Removal(context.Background(), reconciliation.Block{BlockDefinition: installPlan(t, catalog, reconciliation.Apply).Definitions[0]})
		if err != nil {
			t.Fatal(err)
		}
		var locations []string
		for _, effect := range removal.Effects {
			if effect.Class == reconciliation.EffectData {
				locations = append(locations, effect.Location)
			}
		}
		return locations
	}
	physical, request := physicalCatalog(), installPlan(t, physicalCatalog(), reconciliation.Apply).Definitions[0].Request
	decoded, err := DecodeInstallRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, node := range decoded.Nodes {
		want = append(want, reconciliation.LocationMachine+"/"+node.Machine+"/"+reconciliation.MachineRoot)
	}
	if got := data(physical); !slices.Equal(got, want) {
		t.Fatalf("a physical cluster retains its data at %v, want each node's root %v", got, want)
	}
	if got := data(singleNodeCatalog()); len(got) != 1 || !strings.HasPrefix(got[0], reconciliation.LocationCluster+"/") {
		t.Fatalf("a virtual cluster retains its data at %v, want the cluster", got)
	}
}

// A destroy block says what the removal does and lists only effects it
// performs.
func TestInstallDestroyPlanDescribesOnlyRelease(t *testing.T) {
	plan := installPlan(t, singleNodeCatalog(), reconciliation.Destroy)
	definition := plan.Definitions[0]
	if definition.Description != "release the boot media of sno" {
		t.Fatalf("description = %q", definition.Description)
	}
	for _, impact := range definition.Impacts {
		if !strings.HasPrefix(impact, "eject-") {
			t.Fatalf("a destroy plans %q", impact)
		}
	}
	removal, err := NewInstall(nil).Removal(context.Background(), reconciliation.Block{
		BlockDefinition: installPlan(t, singleNodeCatalog(), reconciliation.Apply).Definitions[0],
	})
	if err != nil {
		t.Fatalf("removal: %v", err)
	}
	if removal.Description != definition.Description || len(reconciliation.ConsumedBy(removal.Effects)) != 0 {
		t.Fatalf("removal = %+v", removal)
	}
}

// B1860: the installation is taken back on nodes that stay only while its
// apply recorded no boot, or on nodes the take-back blanks or releases (OD18); its kept removal ejects as its removal does and
// retains no cluster, since no node was handed the image. The media's removal
// never refuses it, because its installation's answer decides.
func TestAnInstallationIsTakenBackOnKeptNodesOnlyBeforeItRecordedABoot(t *testing.T) {
	ctx := context.Background()
	block := reconciliation.Block{BlockDefinition: installPlan(t, singleNodeCatalog(), reconciliation.Apply).Definitions[0]}
	install := NewInstall(nil)
	if refusal := install.KeptHostsRefusal(block, lifecycle.RemovalRecords{State: reconciliation.BlockFailed}, lifecycle.HostsKept).Refusal(); refusal != "" {
		t.Fatalf("an installation that recorded no boot refuses %q", refusal)
	}
	booted := lifecycle.RemovalRecords{State: reconciliation.BlockFailed, Preparations: []json.RawMessage{json.RawMessage(`{"boot":true}`)}}
	if refusal := install.KeptHostsRefusal(block, booted, lifecycle.HostsKept).Refusal(); !strings.Contains(refusal, "recorded a boot") {
		t.Fatalf("an installation that recorded a boot refuses %q", refusal)
	}
	if refusal := install.KeptHostsRefusal(block, booted, lifecycle.HostsBlanked).Refusal(); refusal != "" {
		t.Fatalf("an installation that recorded a boot on nodes whose root disks are blanked refuses %q", refusal)
	}
	if refusal := install.KeptHostsRefusal(block, booted, lifecycle.HostsReleased).Refusal(); refusal != "" {
		t.Fatalf("an installation that recorded a boot on nodes the staged destroy releases refuses %q", refusal)
	}
	removal, err := install.Removal(ctx, block)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := install.KeptHostsRemoval(ctx, block)
	if err != nil || len(removal.Effects) == 0 || !slices.EqualFunc(kept.Effects, removal.Effects, reconciliation.LocatedEffect.Equal) || !slices.Equal(kept.Impacts, removal.Impacts) || kept.Description != removal.Description {
		t.Fatalf("the kept removal reads %+v beside %+v (%v)", kept, removal, err)
	}
	if refusal := NewMedia(nil, nil).KeptHostsRefusal(applyRequest(t), booted, lifecycle.HostsKept).Refusal(); refusal != "" {
		t.Fatalf("the media refuses %q", refusal)
	}
}

// A removal on kept nodes reads the work area as the no-effect check does:
// with no boot in the engine's records, an insert or boot mark there, or a
// node running, proves a node was handed the image, so both the removal and
// its resolution stop before the media's removal discards that work area.
// Unmarked, it is complete once no node presents this cluster's own image,
// whatever other image a kept node presents, and it tells the adapter so.
func TestAKeptNodeRemovalStopsWhereTheWorkAreaProvesANodeWasHandedTheImage(t *testing.T) {
	for name, test := range map[string]struct {
		mutate func(*InstallEvidence)
		proof  string
	}{
		"booted mark":    {func(e *InstallEvidence) { e.Booted = true }, "the mark a boot of its nodes writes"},
		"inserted mark":  {func(e *InstallEvidence) { e.Inserted = true }, "an insert of its image"},
		"a node running": {func(e *InstallEvidence) { e.Powered = []string{"sno-01"} }, "Machine/sno-01 runs"},
		"unmarked":       {},
	} {
		t.Run(name, func(t *testing.T) {
			execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
			execution.Context = testContext
			execution.Block.Inverse = &reconciliation.Inverse{KeptHosts: []string{"sno-01"}}
			evidence := installEvidence(t, testDigest, func(e *InstallEvidence) {
				e.Absent, e.Postcondition, e.Cluster, e.Powered = true, true, "", []string{}
				e.Media, e.OwnMedia = []string{"sno-01"}, []string{}
				if test.mutate != nil {
					test.mutate(e)
				}
			})
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: evidence}}
			result, err := NewInstall(runner).Destroy(context.Background(), execution)
			observation, observed := NewInstall(runner).ObserveRemoval(context.Background(), execution)
			if len(runner.requests) != 2 || runner.requests[0].MaterialValues["keeps"] != "hosts" || runner.requests[1].MaterialValues["keeps"] != "hosts" {
				t.Fatalf("the adapter was not told the removal keeps its nodes: %+v", runner.requests)
			}
			if test.proof == "" {
				if err != nil || result.Outcome != reconciliation.OutcomeChanged || observed != nil || observation.Effect != reconciliation.EffectCompleted {
					t.Fatalf("an unmarked kept removal reads %+v (%v) and %+v (%v)", result, err, observation, observed)
				}
				return
			}
			for _, refused := range []error{err, observed} {
				reported := diagnostics.Of(refused)
				if len(reported) == 0 || reported[0].Code != openshiftKeptNodeHanded.Code || !strings.Contains(reported[0].Message, test.proof) ||
					!strings.Contains(reported[0].Message, "proves a node was handed the image") || !strings.Contains(reported[0].Remediation, "--from-stage machines") ||
					!strings.Contains(reported[0].Remediation, "bootwright destroy --context "+testContext) {
					t.Fatalf("the kept removal over a %s returned %v", name, reported)
				}
			}
			if result.Outcome != reconciliation.OutcomeUnknown || observation.Effect != reconciliation.EffectUnknown {
				t.Fatalf("the refused kept removal reads %+v and %+v", result, observation)
			}
		})
	}
}

// B1861: a kept removal whose nodes' root disks the same removal blanks reads
// the work area's boot mark as expected, so it completes once no node presents
// this cluster's image, as the unmarked kept removal does.
func TestAKeptRemovalThatBlanksItsNodesRootDisksAdmitsABootedWorkArea(t *testing.T) {
	execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
	execution.Context = testContext
	execution.Block.Inverse = &reconciliation.Inverse{KeptHosts: []string{"sno-01"}, Blanks: []string{"sno-01"}}
	evidence := installEvidence(t, testDigest, func(e *InstallEvidence) {
		e.Absent, e.Postcondition, e.Cluster, e.Powered, e.Booted = true, true, "", []string{}, true
		e.Media, e.OwnMedia = []string{"sno-01"}, []string{}
	})
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: evidence}}
	result, err := NewInstall(runner).Destroy(context.Background(), execution)
	observation, observed := NewInstall(runner).ObserveRemoval(context.Background(), execution)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || observed != nil || observation.Effect != reconciliation.EffectCompleted {
		t.Fatalf("a blanking kept removal over a booted work area reads %+v (%v) and %+v (%v)", result, err, observation, observed)
	}
	if runner.requests[0].MaterialValues["keeps"] != "hosts" {
		t.Fatalf("the adapter was not told the removal keeps its nodes: %v", runner.requests[0].MaterialValues)
	}
}

// A removal that deletes its nodes still ejects whatever each presents, so
// another image left on one of them is no completed removal, and the adapter
// is not told it keeps them.
func TestARemovalThatDeletesItsNodesStillRequiresEveryImageEjected(t *testing.T) {
	execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: installEvidence(t, testDigest, func(e *InstallEvidence) {
		e.Absent, e.Postcondition, e.Media, e.OwnMedia, e.Booted = true, true, []string{"sno-01"}, []string{}, true
	})}}
	if _, err := NewInstall(runner).Destroy(context.Background(), execution); err == nil || diagnostics.Of(err)[0].Code == openshiftKeptNodeHanded.Code {
		t.Fatalf("a removal left another image on a node it deletes: %v", diagnostics.Of(err))
	}
	if _, keeps := runner.requests[0].MaterialValues["keeps"]; keeps {
		t.Fatalf("a removal that deletes its nodes told the adapter it keeps them: %v", runner.requests[0].MaterialValues)
	}
}

// An apply crosses the adapter with the installer and the client the
// controller stage published for the declared release, and with one bound
// controller credential per node.
func TestAnInstallationCrossesTheAdapterWithItsClientsAndCredentials(t *testing.T) {
	execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: installEvidence(t, testDigest, nil)}}
	result, err := NewInstall(runner).Apply(context.Background(), execution)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("outcome = %q", result.Outcome)
	}
	request := runner.requests[0]
	if request.Implementation != InstallImplementation || request.Operation != "apply" {
		t.Fatalf("invocation = %+v", request)
	}
	if !strings.HasSuffix(request.MaterialValues["openshiftinstall"], "/openshift-install") {
		t.Fatalf("installer = %q", request.MaterialValues["openshiftinstall"])
	}
	if !strings.HasSuffix(request.MaterialValues["oc"], "/oc") {
		t.Fatalf("client = %q", request.MaterialValues["oc"])
	}
	for _, part := range []secrets.Part{secrets.UsernamePart, secrets.PasswordPart} {
		if !slices.ContainsFunc(request.Materials, func(file lifecycle.MaterialFile) bool {
			return file.Secret == "lab-bmc-credentials" && file.Part == part
		}) {
			t.Fatalf("materials = %+v", request.Materials)
		}
	}
	anchor := lifecycle.MaterialFile{Name: "bmc-ca-sno-01", Part: secrets.CertificatePart,
		Secret: "lab-bmc-tls", Variable: "controllerCANode0"}
	if !slices.Contains(request.Materials, anchor) {
		t.Fatalf("the installation omitted the controller's TLS anchor: %+v", request.Materials)
	}
	for _, file := range request.Materials {
		if file.Secret == "lab-bmc-tls" && file.Part != secrets.CertificatePart {
			t.Fatalf("the installation received a controller serving key: %+v", file)
		}
	}
}

// A cluster whose clients the controller stage never published refuses before
// a node is booted, and names the command that publishes them.
func TestAbsentClientsRefuseBeforeBooting(t *testing.T) {
	execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
	_, selected := retainedClients()
	execution.LocateTool = locatorOver(prerequisites.StorageView{
		State:      prerequisites.HostState{},
		OpenBundle: func(context.Context, string) (prerequisites.BundleArea, error) { return nil, nil },
	}, selected)
	runner := &fakeRunner{}
	if _, err := NewInstall(runner).Apply(context.Background(), execution); err == nil {
		t.Fatal("an installation ran without the clients its release names")
	} else if code := refusalCode(t, err); code != "controller.state" {
		t.Fatalf("refusal = %s", code)
	}
	if len(runner.requests) != 0 {
		t.Fatal("the adapter was invoked without its clients")
	}
}

// Evidence that does not prove the cluster this operation installed is
// answering, whole, with its media released, is never completion.
func TestEvidenceThatProvesAnotherClusterIsRefused(t *testing.T) {
	for name, mutate := range map[string]func(*InstallEvidence){
		"an API rejects the anchor": func(e *InstallEvidence) { e.Cluster = foreignAnswer },
		"nothing answers":           func(e *InstallEvidence) { e.Cluster = "" },
		"no identity recorded":      func(e *InstallEvidence) { e.Identity, e.Cluster = "", "" },
		"another release":           func(e *InstallEvidence) { e.Release = "4.20.0" },
		"not reported completed":    func(e *InstallEvidence) { e.Completed = false },
		"a node is missing":         func(e *InstallEvidence) { e.Missing = []string{"master-0"} },
		"media still inserted":      func(e *InstallEvidence) { e.Media = []string{"sno-01"} },
		"own media still inserted": func(e *InstallEvidence) {
			e.Media, e.OwnMedia = []string{"sno-01"}, []string{"sno-01"}
		},
		"own media on a node presenting none": func(e *InstallEvidence) { e.OwnMedia = []string{"sno-01"} },
		"no postcondition":                    func(e *InstallEvidence) { e.Postcondition = false },
	} {
		t.Run(name, func(t *testing.T) {
			execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
			runner := &fakeRunner{result: lifecycle.RunResult{
				Outcome: "changed", Evidence: installEvidence(t, testDigest, mutate),
			}}
			result, err := NewInstall(runner).Apply(context.Background(), execution)
			if err == nil {
				t.Fatal("unproved evidence was accepted")
			}
			if result.Outcome != reconciliation.OutcomeUnknown {
				t.Fatalf("outcome = %q", result.Outcome)
			}
		})
	}
}

func TestTheInstallationObservationNamesTheReportedReleaseAndUnconfirmedNodes(t *testing.T) {
	execution, request := installExecution(t, singleNodeCatalog(), testDigest)
	execution.Block.Object = request.Identity.Cluster
	node := request.Nodes[0].Name
	for _, test := range []struct {
		name   string
		mutate func(*InstallEvidence)
		effect reconciliation.EffectState
		detail string
	}{
		{"release differs", func(e *InstallEvidence) { e.Release, e.Postcondition, e.Completed = "4.20.0", false, false },
			reconciliation.EffectPartial, "reported release 4.20.0"},
		{"release value fails validation", func(e *InstallEvidence) {
			e.Release, e.Postcondition, e.Completed = "unrecognized adapter output", false, false
		},
			reconciliation.EffectPartial, ""},
		{"declared node unconfirmed", func(e *InstallEvidence) { e.Missing, e.Postcondition = []string{node, "foreign-node"}, false },
			reconciliation.EffectPartial, "unconfirmed nodes " + node},
		{"only unrecognized node names", func(e *InstallEvidence) { e.Missing, e.Postcondition = []string{"foreign-node"}, false },
			reconciliation.EffectPartial, ""},
		{"an API rejected the cluster identity", func(e *InstallEvidence) { e.Cluster, e.Postcondition = foreignAnswer, false },
			reconciliation.EffectUnknown, ""},
		{"completion contradicts the observed release", func(e *InstallEvidence) { e.Release = "4.20.0" },
			reconciliation.EffectUnknown, "reported release 4.20.0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := installEvidence(t, testDigest, test.mutate)
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: data}}
			install := NewInstall(runner)
			observation, err := install.Observe(context.Background(), execution)
			if err != nil || observation.Effect != test.effect || !slices.Equal(observation.Evidence, data) {
				t.Fatalf("installation observed %+v (%v)", observation, err)
			}
			if test.effect == reconciliation.EffectPartial || test.detail == "" {
				if observation.Shortfall != test.detail || observation.Unknown != nil {
					t.Fatalf("observation did not restrict detail to %q: %+v", test.detail, observation)
				}
				return
			}
			recorded, explains := install.Unresolved(reconciliation.Apply, execution.Block, data, nil)
			if observation.Unknown == nil || !explains ||
				observation.Unknown.Kind != recorded.Cause || observation.Unknown.Unresolved().Subject != recorded.Subject ||
				observation.Unknown.Detail != test.detail || strings.Contains(recorded.Reason, test.detail) {
				t.Fatalf("live diagnosis %+v, recorded explanation %+v", observation.Unknown, recorded)
			}
		})
	}
}

func TestAnInstallationObservationKeepsReturnedOutputOutOfItsDiagnosis(t *testing.T) {
	execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
	const generated = "generated-console-password"
	material := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(generated)})
	data := installEvidence(t, testDigest, func(e *InstallEvidence) { e.Release = "4.20.0-" + generated })
	runner := &fakeRunner{result: lifecycle.RunResult{
		Outcome: "unchanged", Evidence: data, Produced: []lifecycle.Produced{{Name: "console-password", Material: material}},
	}}
	observation, err := NewInstall(runner).Observe(context.Background(), execution)
	if err != nil || observation.Effect != reconciliation.EffectUnknown || observation.Shortfall != "" ||
		observation.Unknown != nil || len(observation.Produced) != 0 {
		t.Fatal("an incomplete installation exposed returned output in its diagnosis")
	}
}

func TestUnconfirmedInstallationNodeNamesAreSortedUniqueAndBounded(t *testing.T) {
	request := InstallRequest{Nodes: []Node{{Name: "worker-e"}, {Name: "worker-d"}, {Name: "worker-c"}, {Name: "worker-b"}, {Name: "worker-a"}}}
	reported := []string{"worker-e", "worker-b", "worker-b", "worker-d", "worker-a", "worker-c"}
	if got := unconfirmedInstallNodes(request, reported); got != "unconfirmed nodes worker-a, worker-b, worker-c, worker-d, and 1 more" {
		t.Fatalf("unconfirmed nodes read %q", got)
	}
}

// An observation classifies what it found, and never converges a cluster that
// is not this operation's own.
func TestInstallObservationClassifiesWhatItFound(t *testing.T) {
	for name, expectation := range map[string]struct {
		mutate func(*InstallEvidence)
		effect reconciliation.EffectState
	}{
		"completed": {nil, reconciliation.EffectCompleted},
		"no effect": {func(e *InstallEvidence) {
			*e = InstallEvidence{Request: testDigest, Media: []string{}, Missing: []string{}, Powered: []string{}}
		}, reconciliation.EffectNoEffect},
		"ours, media not released": {func(e *InstallEvidence) {
			e.Postcondition, e.Media, e.OwnMedia = false, []string{"sno-01"}, []string{"sno-01"}
		}, reconciliation.EffectPartial},
		"ours, still installing": {func(e *InstallEvidence) {
			e.Postcondition, e.Completed, e.Media, e.OwnMedia = false, false, []string{"sno-01"}, []string{"sno-01"}
		}, reconciliation.EffectPartial},
		"ours, not reported completed, claiming its postcondition": {func(e *InstallEvidence) {
			e.Completed = false
		}, reconciliation.EffectUnknown},
		"an API rejects the anchor": {func(e *InstallEvidence) {
			e.Postcondition, e.Cluster = false, foreignAnswer
		}, reconciliation.EffectUnknown},
		"an API rejects the anchor while no node runs": {func(e *InstallEvidence) {
			*e = InstallEvidence{
				Cluster: foreignAnswer, Identity: anchorIdentity, Request: testDigest,
				Media: []string{}, Missing: []string{}, Powered: []string{},
			}
		}, reconciliation.EffectUnknown},
		"powered with nothing answering": {func(e *InstallEvidence) {
			e.Postcondition, e.Cluster, e.Identity, e.Release = false, "", "", ""
		}, reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
			runner := &fakeRunner{result: lifecycle.RunResult{
				Outcome: "unchanged", Evidence: installEvidence(t, testDigest, expectation.mutate),
			}}
			observation, err := NewInstall(runner).Observe(context.Background(), execution)
			if err != nil {
				t.Fatalf("observe: %v", err)
			}
			if observation.Effect != expectation.effect {
				t.Fatalf("effect = %q, want %q", observation.Effect, expectation.effect)
			}
		})
	}
}

// An attempt stopped during boot or the bootstrap wait, before the API
// answers, leaves this build's identity recorded, nothing answering and its
// nodes presenting the image this cluster published. That is a partial
// installation the next attempt waits for rather than boots again. Any other
// image keeps the block unknown, and so does a running node with no image,
// because either may belong to another installation.
func TestAnInstallStoppedBeforeTheAPIAnswersIsPartialOnlyOnItsOwnImage(t *testing.T) {
	booted := func(e *InstallEvidence) {
		*e = InstallEvidence{
			Booted: true, Identity: anchorIdentity, Inserted: true, Media: []string{"sno-01"}, Missing: []string{"master-0"},
			OwnMedia: []string{"sno-01"}, Powered: []string{"sno-01"}, Request: testDigest,
		}
	}
	then := func(change func(*InstallEvidence)) func(*InstallEvidence) {
		return func(e *InstallEvidence) {
			booted(e)
			change(e)
		}
	}
	for name, expectation := range map[string]struct {
		mutate func(*InstallEvidence)
		effect reconciliation.EffectState
	}{
		"its own image, running": {booted, reconciliation.EffectPartial},
		"its own image, not yet running": {then(func(e *InstallEvidence) {
			e.Powered = []string{}
		}), reconciliation.EffectPartial},
		"its own image on every node presenting one": {then(func(e *InstallEvidence) {
			e.Media, e.OwnMedia, e.Powered = []string{"sno-01", "sno-02"}, []string{"sno-01", "sno-02"}, []string{"sno-01"}
		}), reconciliation.EffectPartial},
		"a foreign image": {then(func(e *InstallEvidence) {
			e.OwnMedia = []string{}
		}), reconciliation.EffectUnknown},
		"one foreign image beside its own": {then(func(e *InstallEvidence) {
			e.Media, e.Powered = []string{"sno-01", "sno-02"}, []string{"sno-01", "sno-02"}
		}), reconciliation.EffectUnknown},
		"no image, running": {then(func(e *InstallEvidence) {
			e.Media, e.OwnMedia = []string{}, []string{}
		}), reconciliation.EffectUnknown},
		"no image, nothing running": {then(func(e *InstallEvidence) {
			e.Media, e.OwnMedia, e.Powered = []string{}, []string{}, []string{}
		}), reconciliation.EffectUnknown},
		"no image, nothing running, before the boot mark": {then(func(e *InstallEvidence) {
			e.Booted, e.Inserted, e.Media, e.OwnMedia, e.Powered = false, false, []string{}, []string{}, []string{}
		}), reconciliation.EffectNoEffect},
		"no image, nothing running, marked with no insert record": {then(func(e *InstallEvidence) {
			e.Inserted, e.Media, e.OwnMedia, e.Powered = false, []string{}, []string{}, []string{}
		}), reconciliation.EffectNoEffect},
		"its own image, no identity recorded": {then(func(e *InstallEvidence) {
			e.Identity = ""
		}), reconciliation.EffectUnknown},
		"its own image while an API rejects the anchor": {then(func(e *InstallEvidence) {
			e.Cluster = foreignAnswer
		}), reconciliation.EffectUnknown},
		"own media named on a node presenting none": {then(func(e *InstallEvidence) {
			e.Media = []string{}
		}), reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
			runner := &fakeRunner{result: lifecycle.RunResult{
				Outcome: "unchanged", Evidence: installEvidence(t, testDigest, expectation.mutate),
			}}
			observation, err := NewInstall(runner).Observe(context.Background(), execution)
			if err != nil {
				t.Fatalf("observe: %v", err)
			}
			if observation.Effect != expectation.effect {
				t.Fatalf("effect = %q, want %q", observation.Effect, expectation.effect)
			}
		})
	}
}

func TestClusterInstallObservationReadsNoEffectOnlyWhenNoNodeWasHandedTheImage(t *testing.T) {
	silent := func(booted, inserted bool) json.RawMessage {
		return installEvidence(t, testDigest, func(e *InstallEvidence) {
			*e = InstallEvidence{
				Booted: booted, Identity: anchorIdentity, Inserted: inserted, Media: []string{}, Missing: []string{"master-0"},
				OwnMedia: []string{}, Powered: []string{}, Request: testDigest,
			}
		})
	}
	recorded := []json.RawMessage{json.RawMessage(`{"identity":"` + anchorIdentity + `"}`)}
	for name, expectation := range map[string]struct {
		evidence     json.RawMessage
		preparations []json.RawMessage
		effect       reconciliation.EffectState
	}{
		"every pre-boot proof refused after the mark":           {silent(true, false), recorded, reconciliation.EffectNoEffect},
		"a marked area from an earlier apply with no insert":    {silent(true, false), nil, reconciliation.EffectNoEffect},
		"a node handed the image under a recorded boot":         {silent(true, true), recorded, reconciliation.EffectUnknown},
		"an insert record whose insert never answered":          {silent(true, true), nil, reconciliation.EffectUnknown},
		"an insert record in an area the mark left":             {silent(false, true), nil, reconciliation.EffectUnknown},
		"a recorded boot whose area no longer carries the mark": {silent(false, false), recorded, reconciliation.EffectUnknown},
		"an identity kept before the boot mark":                 {silent(false, false), nil, reconciliation.EffectNoEffect},
	} {
		t.Run(name, func(t *testing.T) {
			execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
			execution.ApplyPreparations = expectation.preparations
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: expectation.evidence}}
			observation, err := NewInstall(runner).Observe(context.Background(), execution)
			if err != nil {
				t.Fatalf("observe: %v", err)
			}
			if observation.Effect != expectation.effect {
				t.Fatalf("effect = %q, want %q", observation.Effect, expectation.effect)
			}
		})
	}
	t.Run("evidence that does not name the mark or the inserts is unreadable", func(t *testing.T) {
		whole := string(silent(true, false))
		for name, changed := range map[string]string{
			"no booted":     strings.Replace(whole, `"booted":true,`, ``, 1),
			"null booted":   strings.Replace(whole, `"booted":true`, `"booted":null`, 1),
			"no inserted":   strings.Replace(whole, `"inserted":false,`, ``, 1),
			"null inserted": strings.Replace(whole, `"inserted":false`, `"inserted":null`, 1),
			"text inserted": strings.Replace(whole, `"inserted":false`, `"inserted":"false"`, 1),
		} {
			if changed == whole {
				t.Fatalf("%s: the evidence was not changed", name)
			}
			if ValidateInstallNoEffect([]byte(changed), testDigest, false) == nil {
				t.Fatalf("%s: read as no effect", name)
			}
			execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(changed)}}
			observation, err := NewInstall(runner).Observe(context.Background(), execution)
			if err == nil && observation.Effect != reconciliation.EffectUnknown {
				t.Fatalf("%s: effect = %q", name, observation.Effect)
			}
		}
	})
	t.Run("a node holding media or running is never no effect", func(t *testing.T) {
		for name, mutate := range map[string]func(*InstallEvidence){
			"media": func(e *InstallEvidence) { e.Media, e.OwnMedia = []string{"sno-01"}, []string{"sno-01"} },
			"power": func(e *InstallEvidence) { e.Powered = []string{"sno-01"} },
		} {
			evidence := installEvidence(t, testDigest, func(e *InstallEvidence) {
				*e = InstallEvidence{Booted: true, Identity: anchorIdentity, Media: []string{}, Missing: []string{"master-0"},
					OwnMedia: []string{}, Powered: []string{}, Request: testDigest}
				mutate(e)
			})
			if ValidateInstallNoEffect(evidence, testDigest, true) == nil {
				t.Fatalf("%s: read as no effect", name)
			}
		}
	})
	t.Run("an area no node was handed the image in is not explained as booted", func(t *testing.T) {
		execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
		block := execution.Block
		block.Object = "sno"
		if _, explains := NewInstall(nil).Unresolved(reconciliation.Apply, block, silent(true, false), nil); explains {
			t.Fatal("an area no node was handed the image in is explained as booted")
		}
	})
	t.Run("the unknown names its remedy", func(t *testing.T) {
		execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
		block := execution.Block
		block.Object = "sno"
		got, explains := NewInstall(nil).Unresolved(reconciliation.Apply, block, silent(true, true), nil)
		want := lifecycle.Unresolved{
			Reason: "the installation of OpenShiftCluster sno on Machine controller recorded a boot of its nodes from its image, and now nothing answers, no node runs and no node presents media, so the cluster may be installed on nodes that are off",
			Remedy: "run bootwright destroy --context " + testContext + " before installing it again, or, if its nodes finished installing, start them with bootwright machine start --context " + testContext + " --name sno-01 so the installed cluster answers",
		}
		if !explains || !sameExplanation(got, want) {
			t.Fatalf("unresolved = %+v (%t), want %+v", got, explains, want)
		}
	})
	t.Run("an apply records its boot only with this build's identity", func(t *testing.T) {
		execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
		execution.Attempt = 1
		var kept []json.RawMessage
		execution.Prepare = func(_ context.Context, preparation json.RawMessage) error {
			kept = append(kept, preparation)
			return nil
		}
		runner := &fakeRunner{err: refusal("lifecycle.state", "stopped", "")}
		_, _ = NewInstall(runner).Apply(context.Background(), execution)
		if len(runner.requests) != 1 || runner.requests[0].Prepare == nil {
			t.Fatal("the apply offers no boot record")
		}
		prepare := runner.requests[0].Prepare
		for _, refused := range []string{`{"identity":""}`, `{"identity":"` + strings.ToUpper(anchorIdentity) + `"}`, `{"identity":"` + anchorIdentity + `","other":true}`} {
			if prepare(context.Background(), json.RawMessage(refused)) == nil {
				t.Fatalf("the boot record %s was accepted", refused)
			}
		}
		if err := prepare(context.Background(), recorded[0]); err != nil || len(kept) != 1 {
			t.Fatalf("the boot record was refused: %v", err)
		}
	})
}

// A removal proves only that no node presents this cluster's media; the
// installed cluster is retained.
func TestARemovalProvesOnlyThatTheMediaIsReleased(t *testing.T) {
	execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
	runner := &fakeRunner{result: lifecycle.RunResult{
		Outcome: "changed",
		Evidence: installEvidence(t, testDigest, func(e *InstallEvidence) {
			e.Absent, e.Postcondition, e.Media = true, true, []string{}
		}),
	}}
	if _, err := NewInstall(runner).Destroy(context.Background(), execution); err != nil {
		t.Fatalf("destroy: %v", err)
	}
	runner = &fakeRunner{result: lifecycle.RunResult{
		Outcome: "changed",
		Evidence: installEvidence(t, testDigest, func(e *InstallEvidence) {
			e.Absent, e.Postcondition, e.Media = true, false, []string{"sno-01"}
		}),
	}}
	if _, err := NewInstall(runner).Destroy(context.Background(), execution); err == nil {
		t.Fatal("a removal that left media inserted was accepted")
	}
}

// A removal ejects whatever each node presents, and a completed installation
// already presents none, so its resolution reads only the media: none
// presented is its completion whatever answers, and any image on this
// cluster's own nodes, its own or a foreign one (D27), is partial, because
// repeating the removal ejects either. A node that cannot be read fails the
// observation, and a Machine outside the cluster's nodes is none the removal
// acts on, so both stay unknown. The cluster the apply installed is kept, so
// nothing proves no effect.
func TestAnInstallRemovalObservationReadsWhatTheRemovalProves(t *testing.T) {
	for name, expectation := range map[string]struct {
		mutate func(*InstallEvidence)
		err    error
		effect reconciliation.EffectState
	}{
		"released": {func(e *InstallEvidence) {
			e.Absent, e.Postcondition, e.Media = true, true, []string{}
		}, nil, reconciliation.EffectCompleted},
		"installed": {nil, nil, reconciliation.EffectCompleted},
		"installed, not yet reported completed": {func(e *InstallEvidence) {
			e.Postcondition, e.Completed = false, false
		}, nil, reconciliation.EffectCompleted},
		"another cluster answering": {func(e *InstallEvidence) {
			e.Postcondition, e.Cluster = false, foreignAnswer
		}, nil, reconciliation.EffectCompleted},
		"its own image on one node": {func(e *InstallEvidence) {
			e.Postcondition, e.Media, e.OwnMedia = false, []string{"sno-01"}, []string{"sno-01"}
		}, nil, reconciliation.EffectPartial},
		"a foreign image on its node": {func(e *InstallEvidence) {
			e.Postcondition, e.Media, e.OwnMedia = false, []string{"sno-01"}, []string{}
		}, nil, reconciliation.EffectPartial},
		"a foreign image read with nothing of the cluster": {func(e *InstallEvidence) {
			*e = InstallEvidence{
				Identity: anchorIdentity, Media: []string{"sno-01"}, Missing: []string{"master-0"},
				OwnMedia: []string{}, Powered: []string{"sno-01"}, Request: testDigest,
			}
		}, nil, reconciliation.EffectPartial},
		"a Machine that is not one of its nodes": {func(e *InstallEvidence) {
			e.Postcondition, e.Media, e.OwnMedia = false, []string{"sno-01", "sno-02"}, []string{"sno-01"}
		}, nil, reconciliation.EffectUnknown},
		"another block's evidence": {func(e *InstallEvidence) {
			e.Request = testDigest[:63] + "0"
		}, nil, reconciliation.EffectUnknown},
		"a node that cannot be read": {nil, errors.New("the management controller could not be read"), reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
			runner := &fakeRunner{result: lifecycle.RunResult{
				Outcome: "unchanged", Evidence: installEvidence(t, testDigest, expectation.mutate),
			}, err: expectation.err}
			observation, err := NewInstall(runner).ObserveRemoval(context.Background(), execution)
			if !errors.Is(err, expectation.err) || observation.Effect != expectation.effect {
				t.Fatalf("removal observation = %+v (%v), want %q", observation, err, expectation.effect)
			}
			if len(runner.requests) != 1 || runner.requests[0].Operation != "observe" {
				t.Fatalf("adapter invocation = %+v", runner.requests)
			}
			if runner.requests[0].MaterialValues["observes"] != "removal" {
				t.Fatalf("the removal observation was not scoped to the media: %v", runner.requests[0].MaterialValues)
			}
		})
	}
}

// A removal's resolution reads the media each node presents and none of the
// cluster, while the apply's resolution reads the whole installation, so only
// the removal scopes the observation it asks the adapter for.
func TestOnlyARemovalScopesTheInstallObservationToTheMedia(t *testing.T) {
	for name, test := range map[string]struct {
		observe func(InstallCapability, context.Context, lifecycle.Execution) (lifecycle.Observation, error)
		want    string
	}{
		"apply":   {InstallCapability.Observe, ""},
		"removal": {InstallCapability.ObserveRemoval, "removal"},
	} {
		t.Run(name, func(t *testing.T) {
			execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: installEvidence(t, testDigest, nil)}}
			if _, err := test.observe(NewInstall(runner), context.Background(), execution); err != nil {
				t.Fatal(err)
			}
			if len(runner.requests) != 1 {
				t.Fatalf("adapter invocations = %d", len(runner.requests))
			}
			scope, scoped := runner.requests[0].MaterialValues["observes"]
			if scope != test.want || scoped != (test.want != "") {
				t.Fatalf("observation scope = %q (%v), want %q", scope, scoped, test.want)
			}
		})
	}
}

// Removing this block takes back only the media it opened, so nothing it owns
// is still in use when the gate asks.
func TestTheInstallationIsAlwaysQuiescent(t *testing.T) {
	quiescence, err := NewInstall(nil).Quiescent(context.Background(), lifecycle.Probe{})
	if err != nil || !quiescence.Settled() {
		t.Fatalf("quiescence = %+v (%v)", quiescence, err)
	}
}

// The administrator access leaves the installation only with a proved
// completion: an apply whose evidence proves this cluster installed, or an
// apply's observation that reads it complete. Every other run offers nothing,
// a removal and an observation outside any operation declare no output at all, and whatever a run hands back that is
// not offered is cleared rather than dropped.
func TestTheInstallOffersItsKubeconfigOnlyOnProvedCompletion(t *testing.T) {
	accessMaterial := kubeconfigOf("https://api.sno.test:6443", "QUFBQQ==", clientCertificate(t, pkix.Name{CommonName: "system:admin"}))
	accessBytes, _ := accessMaterial.Part(secrets.ValuePart)
	access := string(accessBytes)
	notCompleted := func(e *InstallEvidence) { e.Completed = false }
	partial := func(e *InstallEvidence) {
		e.Postcondition, e.Completed, e.Media, e.OwnMedia = false, false, []string{"sno-01"}, []string{"sno-01"}
	}
	noEffect := func(e *InstallEvidence) {
		*e = InstallEvidence{Request: testDigest, Media: []string{}, Missing: []string{}, Powered: []string{}}
	}
	released := func(e *InstallEvidence) { e.Absent, e.Postcondition, e.Media = true, true, []string{} }
	for _, test := range []struct {
		name     string
		outcome  reconciliation.Outcome
		mutate   func(*InstallEvidence)
		invoke   func(InstallCapability, lifecycle.Execution) ([]lifecycle.Produced, error)
		declares bool
		offers   bool
	}{
		{"apply proving presence", "changed", nil, applied, true, true},
		{"apply settled", "unchanged", nil, applied, true, true},
		{"apply without completion", "changed", notCompleted, applied, true, false},
		{"apply without an outcome", "", nil, applied, true, false},
		{"observe reading completion", "unchanged", nil, observed, true, true},
		{"observe reading a partial installation", "unchanged", partial, observed, true, false},
		{"observe reading no effect", "unchanged", noEffect, observed, true, false},
		{"observe reading an unknown state", "unchanged", notCompleted, observed, true, false},
		{"observe outside an operation", "unchanged", nil, unrecorded, false, false},
		{"destroy", "changed", released, destroyed, false, false},
		{"observe-removal", "unchanged", released, removalObserved, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
			handed := []lifecycle.Produced{
				{Name: KubeconfigOutput, Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(access)})},
				{Name: "password", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("kubeadmin")})},
			}
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: test.outcome, Evidence: installEvidence(t, testDigest, test.mutate), Produced: handed}}
			produced, _ := test.invoke(NewInstall(runner), execution)
			declared := slices.Equal(runner.requests[0].Outputs, kubeconfigOutputs())
			if declared != test.declares || !test.declares && len(runner.requests[0].Outputs) != 0 {
				t.Fatalf("the run declared %v", runner.requests[0].Outputs)
			}
			if test.offers {
				if len(produced) != 1 || produced[0].Name != KubeconfigOutput || produced[0].Identity == "" {
					t.Fatalf("offered %v", produced)
				}
				if value, _ := produced[0].Material.Part(secrets.ValuePart); string(value) != access {
					t.Fatalf("offered %q", value)
				}
			} else if len(produced) != 0 {
				t.Fatalf("offered %v without a proved completion", produced)
			}
			for index, output := range handed {
				if test.offers && index == 0 {
					continue
				}
				if value, _ := output.Material.Part(secrets.ValuePart); strings.Trim(string(value), "\x00") != "" {
					t.Fatalf("the discarded %s was not cleared", output.Name)
				}
			}
		})
	}
}

func applied(c InstallCapability, execution lifecycle.Execution) ([]lifecycle.Produced, error) {
	result, err := c.Apply(context.Background(), execution)
	return result.Produced, err
}

func destroyed(c InstallCapability, execution lifecycle.Execution) ([]lifecycle.Produced, error) {
	result, err := c.Destroy(context.Background(), execution)
	return result.Produced, err
}

func observed(c InstallCapability, execution lifecycle.Execution) ([]lifecycle.Produced, error) {
	execution.Resolution = 1
	observation, err := c.Observe(context.Background(), execution)
	return observation.Produced, err
}

// unrecorded observes as diff --observe does, outside any operation.
func unrecorded(c InstallCapability, execution lifecycle.Execution) ([]lifecycle.Produced, error) {
	observation, err := c.Observe(context.Background(), execution)
	return observation.Produced, err
}

func removalObserved(c InstallCapability, execution lifecycle.Execution) ([]lifecycle.Produced, error) {
	observation, err := c.ObserveRemoval(context.Background(), execution)
	return observation.Produced, err
}

func TestMissingInstallationToolsAlwaysNameTheInstallerFirst(t *testing.T) {
	execution, request := installExecution(t, singleNodeCatalog(), testDigest)
	for range 100 {
		called := []string{}
		execution.LocateTool = func(_ context.Context, tool evidence.InstalledTool) (string, error) {
			called = append(called, tool.Executable)
			return "", errors.New("missing " + tool.Executable)
		}
		_, err := NewInstall(nil).run(context.Background(), execution, "apply", request)
		if err == nil || err.Error() != "missing openshift-install" || !slices.Equal(called, []string{"openshift-install"}) {
			t.Fatalf("resolution order: %v (%v)", called, err)
		}
	}
}
