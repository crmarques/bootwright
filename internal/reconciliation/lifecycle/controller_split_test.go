package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func controllerDefinition(id string, provisions ...string) reconciliation.BlockDefinition {
	block := stagedDefinition(id, reconciliation.StageController)
	for _, provision := range provisions {
		block.Provides = append(block.Provides, reconciliation.Provision{Kind: string(api.Environment), Object: "lab", Name: provision, Unique: true})
	}
	return block
}

func fullControllerDefinition(id string) reconciliation.BlockDefinition {
	return controllerDefinition(id, controller.PackagesProvision, controller.ClientsProvision)
}

func splitDefinitions() []reconciliation.BlockDefinition {
	definitions := mirrorDefinitions()
	definitions[0].ID = "controller-mirrored-clients"
	definitions[0].Provides = controllerDefinition(definitions[0].ID, controller.ClientsProvision).Provides
	definitions[0].Dependencies = []string{"controller-prerequisites"}
	return append([]reconciliation.BlockDefinition{controllerDefinition("controller-prerequisites", controller.PackagesProvision)}, definitions...)
}

// A stage split around a managed artifact mirror orders the plan as its
// controller-placed mirror needs it: the host packages first, then the
// mirror's server and its fill. The guest waits for the mirrored clients,
// and the unrelated artifact server needs only host packages.
func TestASplitControllerStageOrdersTheMirrorBetweenItsBlocks(t *testing.T) {
	t.Parallel()
	resolved, err := reconciliation.ResolveRequirements(splitDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	ordered, err := precursorService("artifact-server-mirror", "mirror-files-lab").dependOnController(resolved)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, ordered)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	want := map[string][]string{
		"controller-prerequisites":    nil,
		"artifact-server-mirror":      {"controller-prerequisites"},
		"mirror-files-lab":            {"artifact-server-mirror", "controller-prerequisites"},
		"controller-mirrored-clients": {"artifact-server-mirror", "controller-prerequisites", "mirror-files-lab"},
		"artifact-server-lab":         {"controller-prerequisites"},
		"machine-guest":               {"artifact-server-lab", "controller-mirrored-clients", "controller-prerequisites"},
	}
	for id, dependencies := range dependencies(t, plan) {
		if !slices.Equal(dependencies, want[id]) && (len(dependencies) != 0 || len(want[id]) != 0) {
			t.Errorf("%s waits for %v, want %v", id, dependencies, want[id])
		}
	}
	ids := []string{}
	for _, block := range plan.Blocks {
		ids = append(ids, block.ID)
	}
	if !slices.Equal(ids, []string{"controller-prerequisites", "artifact-server-lab", "artifact-server-mirror", "mirror-files-lab", "controller-mirrored-clients", "machine-guest"}) {
		t.Fatalf("plan order = %v", ids)
	}
}

// The second controller block still refuses a block it waits for that needs
// the stage's clients, naming itself and that block.
func TestASplitControllerStageWaitingForWorkThatNeedsItsClientsRefuses(t *testing.T) {
	t.Parallel()
	definitions := splitDefinitions()
	definitions[2].Dependencies = []string{"machine-guest"}
	resolved, err := reconciliation.ResolveRequirements(definitions)
	if err != nil {
		t.Fatal(err)
	}
	_, err = precursorService("artifact-server-mirror", "mirror-files-lab").dependOnController(resolved)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "plan.controller-order" || reported[0].Message !=
		"block controller-mirrored-clients waits for block artifact-server-lab, which runs only after the controller stage it waits for" {
		t.Fatalf("closure refusal = %+v", reported)
	}
}

// splitLocator answers as a split stage does: only the block that holds the
// asked tool locates it, and the other refuses as a closure without it.
type splitLocator struct {
	toolLocator
	holder map[string]string
	asked  []evidence.InstalledTool
}

func (l splitLocator) ClientTools(reconciliation.Block) []string {
	var kinds []string
	for _, tool := range l.asked {
		kinds = append(kinds, tool.Kind)
	}
	return kinds
}

func (l splitLocator) LocateTool(ctx context.Context, view prerequisites.StorageView, block reconciliation.Block, proved BlockEvidence, tool evidence.InstalledTool) (string, error) {
	if l.holder[tool.Executable] != block.ID {
		return "", failure("controller.state", "the "+tool.Executable+" of release "+tool.Version+" is not installed on this controller", "run bootwright apply --stage controller")
	}
	return l.toolLocator.LocateTool(ctx, view, block, proved, tool)
}

func (l splitLocator) Apply(ctx context.Context, execution Execution) (Result, error) {
	if execution.Block.Stage != reconciliation.StageController {
		for _, tool := range l.asked {
			located, err := execution.LocateTool(ctx, tool)
			if err != nil {
				located = "refused " + firstCode(err)
			}
			l.answers.Store(tool.Executable, located)
		}
	}
	return l.testCapability.Apply(ctx, execution)
}

// A block locates a client in whichever controller block of a split stage
// published it, and a client neither block holds refuses with the last one's
// refusal.
func TestALookupFindsAToolInEitherControllerBlock(t *testing.T) {
	t.Parallel()
	kubectl := evidence.InstalledTool{Kind: "kubectl", Compatibility: "kubernetes", Version: "1.37.2", Executable: "kubectl"}
	absent := evidence.InstalledTool{Kind: "helm", Compatibility: "kubernetes", Version: "4.3.1", Executable: "helm"}
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{
		controllerDefinition("controller-prerequisites", controller.PackagesProvision),
		controllerDefinition("controller-mirrored-clients", controller.ClientsProvision),
		stagedDefinition("artifacts", reconciliation.StageInfrastructureServices),
	})
	locator := splitLocator{toolLocator: toolLocator{testCapability: h.capability, answers: &sync.Map{}},
		holder: map[string]string{installer.Executable: "controller-mirrored-clients", kubectl.Executable: "controller-prerequisites"},
		asked:  []evidence.InstalledTool{installer, kubectl, absent}}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: locator} })
	h.capability.outcomeFor = map[string]Result{
		"controller-prerequisites":    {Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"area":"packages"}`)},
		"controller-mirrored-clients": {Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(stageProof)},
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	for executable, want := range map[string]string{
		installer.Executable: "/located/controller-mirrored-clients/true/done/" + stageProof + "/openshift-install",
		kubectl.Executable:   `/located/controller-prerequisites/true/done/{"area":"packages"}/kubectl`,
		absent.Executable:    "refused controller.state",
	} {
		if located := locator.answer(t, executable); located != want {
			t.Errorf("%s located %q, want %q", executable, located, want)
		}
	}
}

// The controller blocks are taken in the order they wait for each other, not
// the order a capability lists them, so a split stage listed clients first
// still runs its host packages before the mirror and the clients after it.
func TestASplitControllerStageListedInReverseKeepsItsOrder(t *testing.T) {
	t.Parallel()
	definitions := splitDefinitions()
	definitions[1].Dependencies = []string{"controller-prerequisites"}
	definitions[0], definitions[1] = definitions[1], definitions[0]
	resolved, err := reconciliation.ResolveRequirements(definitions)
	if err != nil {
		t.Fatal(err)
	}
	ordered, err := precursorService("artifact-server-mirror", "mirror-files-lab").dependOnController(resolved)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, ordered)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	ids := []string{}
	for _, block := range plan.Blocks {
		ids = append(ids, block.ID)
	}
	if !slices.Equal(ids, []string{"controller-prerequisites", "artifact-server-lab", "artifact-server-mirror", "mirror-files-lab", "controller-mirrored-clients", "machine-guest"}) {
		t.Fatalf("plan order = %v", ids)
	}
	if waits := dependencies(t, plan)["artifact-server-mirror"]; !slices.Equal(waits, []string{"controller-prerequisites"}) {
		t.Fatalf("the mirror's server waits for %v", waits)
	}
}

// A precursor of a later controller block must wait for an earlier one: a
// mirror's server that the host packages block itself waits for would run
// before the packages it needs, so the plan refuses.
func TestAPrecursorOfALaterControllerBlockMustWaitForAnEarlierOne(t *testing.T) {
	t.Parallel()
	definitions := splitDefinitions()
	definitions[0].Requires = []reconciliation.ObjectRef{{Kind: "ArtifactServer", Object: "mirror", Family: "managed-service"}}
	resolved, err := reconciliation.ResolveRequirements(definitions)
	if err != nil {
		t.Fatal(err)
	}
	_, err = precursorService("artifact-server-mirror", "mirror-files-lab").dependOnController(resolved)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "plan.controller-order" || reported[0].Message !=
		"block controller-mirrored-clients waits for block artifact-server-mirror, which runs only after the controller stage it waits for" {
		t.Fatalf("refusal = %+v", reported)
	}
}

type independentCapability struct {
	*testCapability
	independent string
}

func (c independentCapability) NeedsControllerPackages(block reconciliation.Block) bool {
	return block.ID != c.independent
}

// A block its capability runs without the controller's clients does not wait
// for the controller stage; every other block outside it still does.
func TestABlockItsCapabilityRunsWithoutTheControllerClientsDoesNotWaitForTheControllerStage(t *testing.T) {
	t.Parallel()
	definitions := []reconciliation.BlockDefinition{
		fullControllerDefinition("controller-prerequisites"),
		stagedDefinition("artifact-server-lab", reconciliation.StageInfrastructureServices),
		stagedDefinition("machine-guest", reconciliation.StageMachines),
	}
	ordered, err := DependOnController(testResolver{capability: independentCapability{testCapability: &testCapability{}, independent: "artifact-server-lab"}}, definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, ordered)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	waits := dependencies(t, plan)
	if len(waits["artifact-server-lab"]) != 0 || !slices.Equal(waits["machine-guest"], []string{"controller-prerequisites"}) {
		t.Fatalf("the independent block waits for %v and the other for %v", waits["artifact-server-lab"], waits["machine-guest"])
	}
}

func TestControllerBlocksChainInTheSameOrderUnderAnyBindingOrder(t *testing.T) {
	t.Parallel()
	digests := map[string]bool{}
	for _, reverse := range []bool{false, true} {
		definitions := []reconciliation.BlockDefinition{
			controllerDefinition("controller-second", controller.ClientsProvision),
			controllerDefinition("controller-first", controller.PackagesProvision),
			stagedDefinition("machine-guest", reconciliation.StageMachines),
		}
		if reverse {
			slices.Reverse(definitions)
		}
		ordered, err := DependOnController(sharedResolver{}, definitions)
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		plan, err := reconciliation.NewPlan(reconciliation.Apply, ordered)
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		if waits := dependencies(t, plan)["controller-second"]; !slices.Equal(waits, []string{"controller-first"}) {
			t.Fatalf("reverse=%v: controller-second waits for %v", reverse, waits)
		}
		digest, err := plan.Digest()
		if err != nil {
			t.Fatal(err)
		}
		digests[digest] = true
	}
	if len(digests) != 1 {
		t.Fatalf("the binding order moved the plan: %v", digests)
	}
}

func TestControllerOrderingFindsProvisionsWithoutUsingStage(t *testing.T) {
	t.Parallel()
	packages := controllerDefinition("tools-packages", controller.PackagesProvision)
	packages.Stage = reconciliation.StageInfrastructureServices
	clients := controllerDefinition("tools-clients", controller.ClientsProvision)
	clients.Dependencies = []string{packages.ID}
	unrelated := stagedDefinition("controller-unrelated", reconciliation.StageController)
	work := stagedDefinition("machine-guest", reconciliation.StageMachines)
	definitions := []reconciliation.BlockDefinition{unrelated, clients, work, packages}
	resolved, err := reconciliation.ResolveRequirements(definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	ordered, err := DependOnController(sharedResolver{}, resolved)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, ordered)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	for _, block := range plan.Blocks {
		if len(block.Provides) != 0 {
			t.Errorf("%s froze planning provisions %v", block.ID, block.Provides)
		}
	}
	waits := dependencies(t, plan)[work.ID]
	if want := []string{packages.ID}; !slices.Equal(waits, want) {
		t.Fatalf("%s waits for %v, want %v", work.ID, waits, want)
	}
}
