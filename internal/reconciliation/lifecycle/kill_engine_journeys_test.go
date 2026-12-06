package lifecycle

import (
	"context"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

// killAdded is the block the additive journey's second input revision adds
// beside the completed apply, after the a it waits on.
const killAdded = "d"

// killAdder is the kill host that plans the added block only for an input
// whose add-on binding names it, and admits it beside a completed apply.
type killAdder struct{ *killHost }

func (a killAdder) Plan(ctx context.Context, input PlanInput) (CapabilityPlan, error) {
	plan, err := a.killHost.Plan(ctx, input)
	if err != nil {
		return plan, err
	}
	named := slices.ContainsFunc(input.State.Effective().OfKind(api.ClusterAddonBinding), func(binding api.Object) bool {
		return binding.Spec().Get("packages").Get(killAdded).Present()
	})
	if !named {
		plan.Definitions = slices.DeleteFunc(plan.Definitions, func(d reconciliation.BlockDefinition) bool { return d.ID == killAdded })
	}
	return plan, nil
}

func (a killAdder) Claimed(catalog api.Catalog) []string {
	claimed := a.killHost.Claimed(catalog)
	for _, binding := range catalog.OfKind(api.ClusterAddonBinding) {
		claimed = append(claimed, binding.Identity())
	}
	return claimed
}

func (killAdder) AdmitAdded(_ reconciliation.Plan, added reconciliation.Block) error {
	if added.ID != killAdded {
		return failure("lifecycle.state", "the kill host admits only "+killAdded+" beside a completed apply", "")
	}
	return nil
}

func (killAdder) Addition(block reconciliation.Block) AdditionAnswer {
	if block.ID != killAdded {
		return AdditionAnswer{Never: true}
	}
	return AdditionAnswer{Objects: []AddedObject{{Kind: string(api.ClusterAddonBinding), Name: "binding"}}}
}

func (killAdder) ReadsMaterialOnlyInApply(block reconciliation.Block) bool {
	return block.ID == killAdded
}

// killErased is the Machine whose removal the erase journey relaxes.
const killErased = "c"

// killEraser is the kill host whose removal of c erases that Machine's disks,
// which an operator may relax to retaining them.
// killDeclarer is the kill host whose removal of each declared block takes no
// action of its own, so the engine settles it without the host.
type killDeclarer struct{ *killHost }

func (d killDeclarer) Removal(ctx context.Context, block reconciliation.Block) (Removal, error) {
	if !d.declared[block.ID] {
		return d.killHost.Removal(ctx, block)
	}
	return Removal{Description: "leave the host state of " + block.Object + " to its operator", TakesNoAction: true,
		Effects: keptEffects("the host state of " + block.Object + ", which its operator owns")}, nil
}

type killEraser struct{ *killHost }

func (killEraser) Loci(block reconciliation.Block) []Locus {
	return machineLocus(block, block.Object == killErased, eraseRelaxations...)
}

func (killEraser) Relax(_ context.Context, block reconciliation.Block, method, _ string) (Removal, error) {
	return Removal{
		Description: "remove the host state of " + block.Object + " and " + method + " its disks",
		Impacts:     []string{"remove-host-state " + block.Object, "erase-" + method + " " + block.Object},
		Groups:      []reconciliation.Group{{ID: "remove", Description: "remove it", Machines: []string{block.Object}}},
	}, nil
}

// killCredential is the access credential b presents to its host, which the
// rebind journey rotates after the apply bound its first version.
const killCredential = "bmc"

// killRotated is the kill host whose endpoint for b accepts only the rotated
// version of its access credential.
type killRotated struct{ *killHost }

func (r killRotated) Plan(ctx context.Context, input PlanInput) (CapabilityPlan, error) {
	plan, err := r.killHost.Plan(ctx, input)
	plan.Secrets = append(plan.Secrets, killCredential)
	return plan, err
}

func (r killRotated) SecretReferences(block reconciliation.Block) ([]string, error) {
	references, err := r.killHost.SecretReferences(block)
	if block.ID == "b" {
		references = SecretNames(append(references, killCredential)...)
	}
	return references, err
}

func (r killRotated) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	references, err := r.SecretReferences(block)
	classes := secrets.Classes{}
	for _, reference := range references {
		if reference == killCredential {
			classes.Add(secrets.AccessCredential, reference)
		} else {
			classes.Add(secrets.EffectMaterial, reference)
		}
	}
	return classes, err
}

func (r killRotated) Apply(ctx context.Context, execution Execution) (Result, error) {
	if execution.Block.ID == "b" && presented(execution) != "second" {
		return Result{Outcome: reconciliation.OutcomeFailed}, failure("lifecycle.state", "the host of b refused the credential it was presented",
			"rotate "+killCredential+" at the host of b, then continue with "+contextCommand(testContextName, string(reconciliation.Apply), "--authorize", RebindAuthorization+killCredential))
	}
	return r.killHost.Apply(ctx, execution)
}

// killDeclaredUnregistered is the first write of a fresh destroy after it
// recorded the declared row of b and the apply its blocks give, so a destroy
// killed there leaves the apply current with b failed behind that row.
const killDeclaredUnregistered = "publish evidence#1"

// killDeclaredObservation is every write of the continuation's observation of
// b behind its declared row, before any attempt: the resolution record it
// allocates, its log, its outcome and the block it moves.
func killDeclaredObservation() []string {
	return []string{
		"write <op>/blocks/b/attempt-000001-resolution-000002.json#1",
		"append <op>/blocks/b/attempt-000001-resolution-000002.jsonl#1",
		"replace <op>/blocks/b/attempt-000001-resolution-000002.json#1",
		"replace <op>/blocks/b/state.json#1",
	}
}

// killEngineJourneys are the journeys whose admission takes its own branch:
// an additive apply, an erase relaxation and a credential rebind.
func killEngineJourneys() []killJourney {
	added := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		d := definition(killAdded)
		d.Dependencies = []string{"a"}
		rig.host.definitions = append(killDefinitions(), d)
		rig.wrap = func(host *killHost) Capability { return killAdder{host} }
		rig.harness.reconfigure(func(c *TestConfig) { c.Capabilities = rig.resolver(rig.host) })
		compiler := sourcesCompiler{states: map[string]*compilation.State{}, errs: map[string]error{}}
		compiler.states[digestOf(rig.harness.workspace.inputs)] = diffState()
		rig.harness.reconfigure(func(c *TestConfig) { c.Compiler = compiler })
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err != nil {
			t.Fatalf("the apply an addition starts from failed: %+v", diagnostics.Of(err))
		}
		if rig.host.effectCount(reconciliation.Apply, killAdded) != 0 {
			t.Fatal("the apply an addition starts from applied the block the addition adds")
		}
		sources := diffSources("kind: Environment\n# rev-2\n")
		compiler.states[digestOf(sources)] = diffState(addonBinding("cluster", killAdded))
		rig.harness.update("rev-2", sources)
	}
	inert := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		compiler := sourcesCompiler{states: map[string]*compilation.State{}}
		state := diffState()
		compiler.states[digestOf(rig.harness.workspace.inputs)] = state
		rig.harness.reconfigure(func(c *TestConfig) { c.Compiler = compiler })
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err != nil {
			t.Fatalf("the apply an inert edit starts from failed: %+v", diagnostics.Of(err))
		}
		sources := diffSources("kind: Environment\n# comment only\n")
		compiler.states[digestOf(sources)] = state
		rig.harness.update("rev-2", sources)
	}

	reordered := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		added(ctx, t, rig)
		for index := range rig.host.definitions {
			if rig.host.definitions[index].ID == "c" {
				rig.host.definitions[index].Dependencies = []string{"a"}
			}
		}
	}
	erasing := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.wrap = func(host *killHost) Capability { return killEraser{host} }
		rig.harness.reconfigure(func(c *TestConfig) { c.Capabilities = rig.resolver(rig.host) })
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err != nil {
			t.Fatalf("the apply an erase relaxation starts from failed: %+v", diagnostics.Of(err))
		}
	}
	rotated := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.wrap = func(host *killHost) Capability { return killRotated{host} }
		rig.harness.reconfigure(func(c *TestConfig) { c.Capabilities = rig.resolver(rig.host) })
		binder := rig.harness.binder
		binder.material[killCredential] = password("first")
		binder.versions = map[string]string{killCredential: "ver-1"}
		binder.versionMaterial = map[string]secrets.Material{"ver-1": password("first"), "ver-2": password("second")}
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err == nil || rig.host.effectCount(reconciliation.Apply, "b") != 0 {
			t.Fatal("the apply a rebind continues did not fail b on its rotated credential")
		}
		binder.versions[killCredential] = "ver-2"
	}
	declaring := func(rig *killRig) {
		rig.host.declared = map[string]bool{"b": true}
		rig.wrap = func(host *killHost) Capability { return killDeclarer{host} }
		rig.harness.reconfigure(func(c *TestConfig) { c.Capabilities = rig.resolver(rig.host) })
	}
	declaredApplied := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		declaring(rig)
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err != nil {
			t.Fatalf("the apply a declared removal starts from failed: %+v", diagnostics.Of(err))
		}
	}
	declaredLost := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		declaring(rig)
		rig.host.lost["b"] = 1
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err == nil || rig.host.lost["b"] != 0 || !rig.host.partial["b"] {
			t.Fatal("the apply a declared resolution starts from did not lose b part way")
		}
	}
	declaredRetried := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		declaredLost(ctx, t, rig)
		killVerbAt(ctx, t, rig, reconciliation.Destroy, "", killDeclaredUnregistered)
	}
	return []killJourney{
		{name: "declared-removal", bound: killBoundDestroy, start: declaredApplied, run: reconciliation.Destroy, retry: reconciliation.Destroy},
		{name: "declared-over-interrupted-apply", bound: killBoundPartial, start: declaredLost, run: reconciliation.Destroy, retry: reconciliation.Destroy, reaches: killRemovalResolution()},
		{name: "declared-retry", bound: killBoundContinuation, start: declaredRetried, run: reconciliation.Apply, retry: reconciliation.Apply, reaches: killDeclaredObservation()},
		{name: "additive", bound: killBoundFreshApply, start: added, run: reconciliation.Apply, retry: reconciliation.Apply},
		{name: "inert-settle", bound: killBoundFreshApply, start: inert, run: reconciliation.Apply, retry: reconciliation.Apply},

		{name: "additive-edges-kept-frozen", bound: killBoundFreshApply, start: reordered, run: reconciliation.Apply, retry: reconciliation.Apply},
		{name: "erase-relaxation", bound: killBoundDestroy, start: erasing, run: reconciliation.Destroy, retry: reconciliation.Destroy,
			relaxations: map[string]string{killErased: EraseRetain}, authorizations: []string{reconciliation.AuthorizationDataLoss}},
		{name: "rebind-continuation", bound: killBoundContinuation, start: rotated, run: reconciliation.Apply, retry: reconciliation.Apply, rebinds: []string{killCredential}},
	}
}
