package installation

import (
	"context"
	"encoding/json"
	"maps"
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

func treeFixture(t *testing.T) (lifecycle.Execution, TreeRequest) {
	t.Helper()
	plan, err := NewTree(nil).WithMedia(labMedia()).Plan(context.Background(), planInput(reconciliation.Apply))
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("tree plan: %+v (%v)", plan, diagnostics.Of(err))
	}
	definition := plan.Definitions[0]
	request, err := DecodeTreeRequest(definition.Request)
	if err != nil {
		t.Fatal(err)
	}
	return lifecycle.Execution{Context: testContext, Block: reconciliation.Block{BlockDefinition: definition, RequestDigest: strings.Repeat("1", 64)}}, request
}

func TestThreeInstallationsHaveOneSharedPublication(t *testing.T) {
	input := planInput(reconciliation.Apply)
	catalog := labCatalog(api.NewObject(api.Machine, "rhel-02", api.Value{}, guest().Spec()), api.NewObject(api.Machine, "rhel-03", api.Value{}, guest().Spec()))
	input.State = compilation.NewState(catalog, catalog, nil)
	plan, err := NewTree(nil).WithMedia(labMedia()).Plan(context.Background(), input)
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("tree plan: %+v (%v)", plan, diagnostics.Of(err))
	}
	block := plan.Definitions[0]
	if block.Kind != TreeKind || block.Stage != reconciliation.StageMachines || len(block.Exclusive) != 1 {
		t.Fatalf("publication: %+v", block)
	}
	if !slices.Contains(block.Requires, reconciliation.ObjectRef{Kind: "ArtifactServer", Object: "lab-artifacts", Family: infrastructureservices.ManagedServiceFamily}) {
		t.Fatal(block.Requires)
	}
	for _, reference := range block.Requires {
		if reference.Kind == "Environment" {
			t.Fatalf("the tree requires the controller stage %+v, whose packages the engine's own edge already precedes it with", reference)
		}
	}
	machines, err := New(nil).WithMedia(labMedia()).Plan(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	for _, machine := range machines.Definitions {
		if len(machine.Exclusive) != 0 || !slices.Contains(machine.Requires, reconciliation.ObjectRef{Kind: TreeKind, Object: block.Object, Family: TreeFamily}) {
			t.Fatalf("consumer: %+v", machine)
		}
	}
}

func TestTreeRequestAndEvidenceGoldens(t *testing.T) {
	execution, request := treeFixture(t)
	matchesGolden(t, "tree-request", execution.Block.Request, false)
	if _, err := DecodeTreeRequest(execution.Block.Request); err != nil {
		t.Fatal(err)
	}
	if err := (TreeCapability{}).ProveBinding(context.Background(), execution.Context, execution.Block, nil); err != nil {
		t.Fatalf("controller tree publication needs no SSH pin: %v", err)
	}
	if err := (TreeCapability{}).ProveBinding(context.Background(), execution.Context, reconciliation.Block{}, nil); err == nil {
		t.Fatal("invalid tree request admitted")
	}
	for name, evidence := range map[string]TreeEvidence{
		"complete": {Content: true, Tree: true, Identity: request.Media.SHA256, Postcondition: true},
		"partial":  {Staging: true}, "removal-partial": {Content: true}, "removed": {Absent: true, Postcondition: true},
	} {
		evidence.Version, evidence.Request = TreeEvidenceVersion, execution.Block.RequestDigest
		data, err := reconciliation.Freeze(evidence, "tree evidence")
		if err != nil {
			t.Fatal(err)
		}
		matchesGolden(t, "tree-evidence-"+name, data, false)
		if _, err := decodeTreeEvidence(data, execution.Block.RequestDigest); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTreeContinuationClassifiesPartialAndInterruptedRemoval(t *testing.T) {
	execution, request := treeFixture(t)
	for name, test := range map[string]struct {
		evidence      TreeEvidence
		apply, remove reconciliation.EffectState
	}{
		"nothing":                 {TreeEvidence{}, reconciliation.EffectNoEffect, reconciliation.EffectCompleted},
		"staging":                 {TreeEvidence{Staging: true}, reconciliation.EffectPartial, reconciliation.EffectPartial},
		"interrupted removal":     {TreeEvidence{Content: true}, reconciliation.EffectPartial, reconciliation.EffectPartial},
		"complete":                {TreeEvidence{Tree: true, Content: true, Identity: request.Media.SHA256, Postcondition: true}, reconciliation.EffectCompleted, reconciliation.EffectNoEffect},
		"absent with content":     {TreeEvidence{Absent: true, Content: true}, reconciliation.EffectUnknown, reconciliation.EffectUnknown},
		"absent with staging":     {TreeEvidence{Absent: true, Staging: true}, reconciliation.EffectUnknown, reconciliation.EffectUnknown},
		"complete foreign source": {TreeEvidence{Tree: true, Content: true, Identity: strings.Repeat("a", 64)}, reconciliation.EffectUnknown, reconciliation.EffectUnknown},
		"malformed identity":      {TreeEvidence{Content: true, Identity: "invalid"}, reconciliation.EffectUnknown, reconciliation.EffectUnknown},
		"contradictory complete":  {TreeEvidence{Tree: true, Identity: strings.Repeat("a", 64)}, reconciliation.EffectUnknown, reconciliation.EffectUnknown},
		"another source":          {TreeEvidence{Content: true, Identity: strings.Repeat("a", 64)}, reconciliation.EffectUnknown, reconciliation.EffectPartial},
	} {
		t.Run(name, func(t *testing.T) {
			test.evidence.Version, test.evidence.Request = TreeEvidenceVersion, execution.Block.RequestDigest
			data, _ := json.Marshal(test.evidence)
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: data}}
			capability := NewTree(runner)
			applied, err := capability.Observe(context.Background(), execution)
			if err != nil || applied.Effect != test.apply {
				t.Fatalf("apply: %+v (%v)", applied, err)
			}
			removed, err := capability.ObserveRemoval(context.Background(), execution)
			if err != nil || removed.Effect != test.remove {
				t.Fatalf("remove: %+v (%v)", removed, err)
			}
		})
	}
}

// A tree apply refuses a source image changed after the plan froze it, a
// tree another image published at its path, and an artifact server that is not
// applied, before it extracts anything, and each refusal reaches the operator naming the profile, what changed and the
// way back. Neither is named outside an apply.
func TestATreeApplyNamesItsRefusalsWithTheirRemedy(t *testing.T) {
	execution, request := treeFixture(t)
	execution.Context = "lab-b"
	for reason, test := range map[string]struct{ message, remediation string }{
		"media-changed-tree": {
			"the media store's image " + dvdImageName + " no longer has the size and SHA-256 this operation froze, so nothing was published or booted",
			"take this context back with bootwright destroy --context lab-b, import the image again with bootwright catalog media add --name " +
				dvdImageName + " --from-file <path>, or --from-url <url> --sha256 <digest>, then run bootwright apply --context lab-b",
		},
		"tree-source-drift": {
			"the package tree at " + request.Publication.Path + " was extracted from another image than the " + dvdImageName +
				" this operation froze, so it was left unchanged and nothing was published",
			"take this context back with bootwright destroy --context lab-b, which removes that tree, then run bootwright apply --context lab-b",
		},
		"artifact-server-not-applied": {
			"the artifact server that serves the package tree at " + request.Publication.Path +
				" is not applied on this host: its private directories or its content root are missing, or the content root is not a root-owned directory only root may change, so nothing was published",
			"when the artifact server's step is not done, apply it with bootwright apply --context lab-b --stage infrastructure-services; when it is done, its directories or content root were removed after it applied, so restore them by hand on the host as root; then repeat this apply",
		},
	} {
		t.Run(reason, func(t *testing.T) {
			result, err := NewTree(refusingRunner{reason: reason}).Apply(context.Background(), execution)
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Object == nil || reported[0].Object.Kind != string(api.MachineInstallProfile) ||
				reported[0].Object.Name != request.Identity.Profile {
				t.Fatalf("diagnostics = %#v (%v)", reported, err)
			}
			if reported[0].Message != test.message || reported[0].Remediation != test.remediation {
				t.Fatalf("diagnostic = %q / %q", reported[0].Message, reported[0].Remediation)
			}
			if result.Outcome == reconciliation.OutcomeChanged || result.Outcome == reconciliation.OutcomeUnchanged {
				t.Fatalf("a refused publication reports outcome %v", result.Outcome)
			}
		})
	}
	runner := &fakeRunner{}
	capability := NewTree(runner)
	_, _ = capability.Apply(context.Background(), execution)
	_, _ = capability.Destroy(context.Background(), execution)
	_, _ = capability.Observe(context.Background(), execution)
	named := map[string]int{}
	for _, sent := range runner.requests {
		named[sent.Operation] = len(sent.Refusals)
	}
	if want := map[string]int{"apply": 3, "destroy": 0, "observe": 0}; len(runner.requests) != 3 || !maps.Equal(named, want) {
		t.Fatalf("refusals named by operation = %v, want %v", named, want)
	}
}

func TestTreeRequestAndEvidenceOfAnotherVersionRefuse(t *testing.T) {
	execution, _ := treeFixture(t)
	if _, err := DecodeTreeRequest([]byte(`{"version":"os-package-tree-v0"}`)); err == nil {
		t.Fatal("accepted a tree request of another version")
	}
	evidence, _ := json.Marshal(TreeEvidence{Version: "os-package-tree-evidence-v0", Request: execution.Block.RequestDigest})
	if _, err := decodeTreeEvidence(evidence, execution.Block.RequestDigest); err == nil {
		t.Fatal("accepted tree evidence of another version")
	}
}

func TestAProfileThatOnlyPinsAProvidedMachinePublishesTheSameTree(t *testing.T) {
	installed, _ := treeFixture(t)
	updates := api.MapValue(text("policy", "toRelease"), text("release", "9.8"),
		field("pin", api.MapValue(field("packageTree", api.MapValue(text("profileRef", "rhel-9-8"))))))
	provided := api.NewObject(api.Machine, "rhel-01", api.Value{}, api.MapValue(field("os", api.MapValue(field("provided", api.MapValue(field("updates", updates)))))))
	catalog := labCatalog(provided)
	if len(InstalledMachines(catalog)) != 0 {
		t.Fatal("the fixture still installs a Machine")
	}
	input := planInput(reconciliation.Apply)
	input.State = compilation.NewState(catalog, catalog, nil)
	plan, err := NewTree(nil).WithMedia(labMedia()).Plan(context.Background(), input)
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("tree plan: %+v (%v)", plan, diagnostics.Of(err))
	}
	if string(plan.Definitions[0].Request) != string(installed.Block.Request) {
		t.Fatalf("pinned tree request = %s, want the installation's %s", plan.Definitions[0].Request, installed.Block.Request)
	}
	if claimed := (TreeCapability{}).Claimed(catalog); !slices.Equal(claimed, []string{"MachineInstallProfile/rhel-9-8"}) {
		t.Fatalf("claimed = %v", claimed)
	}
	unpinned := labCatalog(api.NewObject(api.Machine, "rhel-01", api.Value{}, api.MapValue(field("os", api.MapValue(field("provided", api.MapValue()))))))
	input.State = compilation.NewState(unpinned, unpinned, nil)
	if plan, err := NewTree(nil).WithMedia(labMedia()).Plan(context.Background(), input); err != nil || len(plan.Definitions) != 0 {
		t.Fatalf("unpinned tree plan: %+v (%v)", plan, err)
	}
}

func TestAPinnedTreeIsPublishedOnlyOnTheController(t *testing.T) {
	updates := api.MapValue(text("policy", "toRelease"), text("release", "9.8"),
		field("pin", api.MapValue(field("packageTree", api.MapValue(text("profileRef", "rhel-9-8"))))))
	provided := api.NewObject(api.Machine, "rhel-01", api.Value{}, api.MapValue(field("os", api.MapValue(field("provided", api.MapValue(field("updates", updates)))))))
	catalog := labCatalog(provided, servicesHost(), artifactServer(text("machineRef", "services")))
	input := planInput(reconciliation.Apply)
	input.State = compilation.NewState(catalog, catalog, nil)
	_, err := NewTree(nil).WithMedia(labMedia()).Plan(context.Background(), input)
	if got := diagnostics.Of(err); len(got) != 1 || !strings.Contains(got[0].Message, "is placed on Machine/services") {
		t.Fatalf("refusal = %+v", got)
	}
}

// Evidence a tree observation cannot decode leaves it unknown with the
// undecodable cause, and the reason status gives names it (B588).
func TestATreeObservationOfUndecodableEvidenceNamesItsCause(t *testing.T) {
	execution, _ := treeFixture(t)
	malformed := json.RawMessage(`{"version":"another"}`)
	capability := NewTree(&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: malformed}})
	for name, observe := range map[string]func(context.Context, lifecycle.Execution) (lifecycle.Observation, error){
		"apply": capability.Observe, "removal": capability.ObserveRemoval,
	} {
		observation, err := observe(context.Background(), execution)
		if err != nil || observation.Effect != reconciliation.EffectUnknown || observation.Unknown == nil || observation.Unknown.Kind != lifecycle.UnknownUndecodable {
			t.Fatalf("%s: an undecodable observation read %+v (%v)", name, observation, err)
		}
	}
	unresolved, explains := capability.Unresolved(reconciliation.Apply, execution.Block, malformed, nil)
	if !explains || !strings.HasPrefix(unresolved.Reason, "its evidence of the installation package tree could not be read") {
		t.Fatalf("an undecodable tree record explains itself as %+v (%t)", unresolved, explains)
	}
}
