package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/secrets"
)

// leafCapability is the test capability with the leaves it updates in place.
type leafCapability struct {
	*testCapability
	leaves map[string][]string
	script *leafScript
}

// leafScript records each update call and answers from its script.
type leafScript struct {
	mutex    sync.Mutex
	calls    []string
	lent     []map[string]string
	pinned   []map[string]string
	outcome  map[string]reconciliation.Outcome
	observed map[string]reconciliation.EffectState
	during   func(string)
	removal  map[string][]string
}

func (c leafCapability) Contract() capability.Contract {
	return capability.Contract{Faces: []capability.Face{capability.SecretUpdate}}
}

func (c leafCapability) SecretLeaves(block reconciliation.Block) ([]string, error) {
	return c.leaves[block.ID], nil
}

func (c leafCapability) RemovalLeaves(block reconciliation.Block) ([]string, error) {
	if c.script == nil {
		return nil, nil
	}
	c.script.mutex.Lock()
	defer c.script.mutex.Unlock()
	return c.script.removal[block.ID], nil
}

func (c leafCapability) Update(_ context.Context, execution Execution) (Result, error) {
	if c.script == nil {
		return Result{}, errors.New("no update runs before the executor dispatches it")
	}
	c.script.mutex.Lock()
	c.script.calls = append(c.script.calls, "update:"+execution.Block.ID)
	lent := map[string]string{}
	for name, material := range execution.Material {
		value, _ := material.Part(secrets.ValuePart)
		lent[name] = string(value)
	}
	c.script.lent = append(c.script.lent, lent)
	pinned := map[string]string{}
	for name, material := range execution.Pinned {
		value, _ := material.Part(secrets.ValuePart)
		pinned[name] = string(value)
	}
	c.script.pinned = append(c.script.pinned, pinned)
	outcome, scripted := c.script.outcome[execution.Block.ID]
	during := c.script.during
	c.script.mutex.Unlock()
	if during != nil {
		during(execution.Block.ID)
	}
	if !scripted {
		outcome = reconciliation.OutcomeChanged
	}
	return Result{Outcome: outcome}, nil
}

func (c leafCapability) ObserveUpdate(_ context.Context, execution Execution) (Observation, error) {
	if c.script == nil {
		return Observation{}, errors.New("no update runs before the executor dispatches it")
	}
	c.script.mutex.Lock()
	defer c.script.mutex.Unlock()
	c.script.calls = append(c.script.calls, "observe-update:"+execution.Block.ID)
	effect, scripted := c.script.observed[execution.Block.ID]
	if !scripted {
		effect = reconciliation.EffectUnknown
	}
	return Observation{Effect: effect, Outcome: reconciliation.OutcomeUnchanged}, nil
}

func (s *leafScript) recorded() []string {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return slices.Clone(s.calls)
}

func withLeaves(h *harness, leaves map[string][]string) {
	withScript(h, leaves, nil)
}

func withScript(h *harness, leaves map[string][]string, script *leafScript) {
	h.reconfigure(func(c *TestConfig) {
		resolver := c.Capabilities.(testResolver)
		resolver.capability = leafCapability{testCapability: h.capability, leaves: leaves, script: script}
		c.Capabilities = resolver
	})
}

func updateTip(t *testing.T, h *harness) string {
	t.Helper()
	index, err := h.service.store(h.workspace.view()).Index(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return index.Update
}

func dryRunApply(h *harness) (*PlanResult, error) {
	return h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
}

// A held Secret whose holder's build declares no leaf for it refuses the dry
// run and the apply before anything is issued, registered or run.
func TestAHolderWhoseBuildDropsItsLeafRefusesThePlanBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	trackVersions(h)
	completeApply(t, h)
	h.binder.versions[updatedSecret] = "ver-2"
	applies, rebinds := len(h.capability.applies), len(h.binder.rebinds)
	if _, err := dryRunApply(h); firstCode(err) != "apply.update-unleafed" {
		t.Fatalf("the dry run = %+v, want apply.update-unleafed", diagnostics.Of(err))
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if firstCode(err) != "apply.update-unleafed" || !strings.Contains(reported[0].Message, "step alpha holds Secret "+updatedSecret) {
		t.Fatalf("the apply = %+v, want apply.update-unleafed naming alpha and %s", reported, updatedSecret)
	}
	if updateTip(t, h) != "" || len(h.binder.rebinds) != rebinds || len(h.capability.applies) != applies {
		t.Fatalf("the refused apply registered %q, issued %d bindings and ran %d steps", updateTip(t, h), len(h.binder.rebinds)-rebinds, len(h.capability.applies)-applies)
	}
}

// A caBundle and a produced version are never held, so a new current version
// of one plans no update and refuses nothing, as before updates existed.
func TestRenewingANeverHeldSecretPlansNoUpdateAndRefusesNothing(t *testing.T) {
	t.Parallel()
	for name, declared := range map[string]secrets.VersionDeclaration{"caBundle": {Type: "caBundle"}, "produced": {Source: "produced"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, "alpha", "bravo")
			trackVersions(h)
			h.binder.declared = map[string]secrets.VersionDeclaration{updatedSecret: declared}
			completeApply(t, h)
			h.binder.versions[updatedSecret] = "ver-2"
			if result, err := dryRunApply(h); err != nil || len(result.Updates) != 0 {
				t.Fatalf("the dry run = %+v (%+v), want no update", result, diagnostics.Of(err))
			}
			if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
				t.Fatalf("the apply = %+v", diagnostics.Of(err))
			}
			if updateTip(t, h) != "" {
				t.Fatalf("the apply registered the update %s", updateTip(t, h))
			}
		})
	}
}

// Planning first: a held Secret one holder declares a leaf for is planned as
// an update before the apply decides. The dry run names it and registers
// nothing; the apply issues the moved binding and registers the member.
func TestAPendingLeafIsPlannedFirstAndRegisteredBesideTheHead(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	trackVersions(h)
	withLeaves(h, map[string][]string{"alpha": {updatedSecret}})
	completeApply(t, h)
	created := heldLineage(t, h).presenting().of("alpha")
	h.binder.versions[updatedSecret] = "ver-2"
	result, err := dryRunApply(h)
	if err != nil || !slices.EqualFunc(result.Updates, []PlannedUpdate{{Step: "alpha", Secrets: []string{updatedSecret}}}, func(x, y PlannedUpdate) bool {
		return x.Step == y.Step && slices.Equal(x.Secrets, y.Secrets)
	}) {
		t.Fatalf("the dry run = %+v (%+v), want the update of alpha first", result, diagnostics.Of(err))
	}
	if updateTip(t, h) != "" || len(h.binder.rebinds) != 0 {
		t.Fatalf("the dry run registered %q and issued %d bindings", updateTip(t, h), len(h.binder.rebinds))
	}
	_, err = h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	tip := updateTip(t, h)
	if tip == "" || err == nil {
		t.Fatalf("the apply registered %q and reported %+v, want an update registered and its failed step stopping the apply", tip, diagnostics.Of(err))
	}
	update, err := h.service.store(h.workspace.view()).ReadOperation(context.Background(), tip)
	if err != nil || update.Update == nil || len(update.Update.Moves) != 1 {
		t.Fatalf("the update = %+v (%v)", update, err)
	}
	move := update.Update.Moves[0]
	if move.Step != "alpha" || move.From != created || h.binder.pins[move.To][updatedSecret] != "ver-2" || !slices.Equal(move.Secrets, []string{updatedSecret}) {
		t.Fatalf("the move = %+v pinning %v, want alpha from %s to a binding pinning ver-2", move, h.binder.pins[move.To], created)
	}
	if presents := heldLineage(t, h).presenting(); presents.of("alpha") != created {
		t.Fatalf("alpha presents %q before its update is done, want %s", presents.of("alpha"), created)
	}
}

// The registration path re-derives the pending updates under the exclusive
// lock: a held Secret that moved after the apply planned refuses its
// registration, and nothing is registered.
func TestAnApplyRegistersNothingOnceAHeldSecretMovedAfterItPlanned(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha", "bravo")
	trackVersions(h)
	withLeaves(h, map[string][]string{"alpha": {updatedSecret}})
	completeApply(t, h)
	register := func() error {
		return h.workspace.MutateLifecycle(ctx, testContextName, func(tx Transaction) error {
			return h.service.refusePendingUpdate(ctx, tx, h.service.store(tx))
		})
	}
	if err := register(); err != nil {
		t.Fatalf("a registration over no pending update = %+v", diagnostics.Of(err))
	}
	h.binder.versions[updatedSecret] = "ver-2"
	if err := register(); firstCode(err) != "engine.update-moved" {
		t.Fatalf("a registration over a moved leaf = %+v, want engine.update-moved", diagnostics.Of(err))
	}
	withLeaves(h, nil)
	if err := register(); firstCode(err) != "apply.update-unleafed" {
		t.Fatalf("a registration over a moved held Secret with no leaf = %+v, want apply.update-unleafed", diagnostics.Of(err))
	}
}

// A declared leaf must be effect material of its block.
func TestALeafTheBlockDoesNotHoldAsEffectMaterialIsADefect(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	trackVersions(h)
	withLeaves(h, map[string][]string{"alpha": {"no-such-secret"}})
	completeApply(t, h)
	if _, err := dryRunApply(h); firstCode(err) != "engine.request-defect" {
		t.Fatalf("the dry run = %+v, want the leaf refused as a defect", diagnostics.Of(err))
	}
}

func TestAdmitChangeClaimsUpdateBlocksOnlyAsUpdate(t *testing.T) {
	t.Parallel()
	block := func(id string, dependencies ...string) reconciliation.Block {
		return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: id, Dependencies: dependencies, Request: []byte(`{"id":"` + id + `"}`)}}
	}
	lineage := reconciliation.Plan{Verb: reconciliation.Apply, Blocks: []reconciliation.Block{block("alpha"), block("bravo", "alpha"), block("charlie")}}
	changed := block("charlie")
	changed.Request = []byte(`{"id":"other"}`)
	update := reconciliation.Plan{Verb: reconciliation.Update, Blocks: []reconciliation.Block{block("bravo"), changed, block("delta")}}
	admitted := admitChange(lineage, changeOwnership{}, update, desiredstate.FieldDelta{}, changeUpdate)
	if admitted.claims["bravo"] != claimUpdate || admitted.claims["alpha"] != "" || len(admitted.unclaimed) != 2 {
		t.Fatalf("the update admission = %+v, want bravo claimed, alpha untouched and charlie and delta unclaimed", admitted)
	}
	for _, flow := range []changeFlow{changeAdditive, changeRestoring, changePrepared, changeContinuation} {
		if admitChange(lineage, changeOwnership{}, update, desiredstate.FieldDelta{}, flow).claimsAny(claimUpdate) {
			t.Fatalf("the %s flow claimed an update block", flow)
		}
	}
}

// addonLeaves is the additive fixture's capability with leaves it updates in place.
type addonLeaves struct {
	*addonCapability
	leaves map[string][]string
}

func (c addonLeaves) Contract() capability.Contract {
	contract := c.addonCapability.Contract()
	contract.Faces = append(contract.Faces, capability.SecretUpdate)
	return contract
}

func (c addonLeaves) SecretLeaves(block reconciliation.Block) ([]string, error) {
	return c.leaves[block.ID], nil
}

func (addonLeaves) RemovalLeaves(reconciliation.Block) ([]string, error) { return nil, nil }

func (addonLeaves) Update(context.Context, Execution) (Result, error) {
	return Result{}, errors.New("no update runs before the executor dispatches it")
}

func (addonLeaves) ObserveUpdate(context.Context, Execution) (Observation, error) {
	return Observation{}, errors.New("no update runs before the executor dispatches it")
}

// An additive apply that planned no update re-derives the pending updates
// as it registers: a leaf that moved after it planned refuses it, and the
// completed apply stays current.
func TestAnAdditiveApplyRefusesToRegisterOverALeafThatMovedAfterItPlanned(t *testing.T) {
	t.Parallel()
	f := additiveBindingFixture(t, nil)
	f.binder.versions[updatedSecret] = "ver-1"
	f.binder.versionMaterial["ver-1"] = password("old")
	f.binder.versionMaterial["ver-2"] = password("new")
	f.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: addonLeaves{addonCapability: f.capability, leaves: map[string][]string{"producer-a": {updatedSecret}}}}
	})
	root := f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"), secretObject(addonSecret, "file:one"))
	f.workspace.beforeMutation = func() {
		f.workspace.beforeMutation = nil
		f.binder.versions[updatedSecret] = "ver-2"
	}
	_, err := apply(f.harness)
	if firstCode(err) != "engine.update-moved" {
		t.Fatalf("the additive apply = %+v, want engine.update-moved", diagnostics.Of(err))
	}
	if current, _ := durableOperation(t, f.harness); current.ID != root.ID || updateTip(t, f.harness) != "" {
		t.Fatalf("the refused apply left %s current and the update tip %q, want %s and none", current.ID, updateTip(t, f.harness), root.ID)
	}
}
