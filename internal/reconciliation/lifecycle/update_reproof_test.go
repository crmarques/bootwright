package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

// A destroy after a lost update reply settles the update before it decides,
// so a step its observation proves done presents the version it placed.
func TestADestroyDecidesFromTheUpdateItsObservationSettled(t *testing.T) {
	t.Parallel()
	script := &leafScript{outcome: map[string]reconciliation.Outcome{"bravo": reconciliation.OutcomeUnknown}}
	h := sharedLeafHarness(t, script)
	if _, err := applyUpdating(h); err == nil {
		t.Fatal("the apply over a lost update reply succeeded")
	}
	script.mutex.Lock()
	script.outcome, script.observed = nil, map[string]reconciliation.EffectState{"bravo": reconciliation.EffectCompleted}
	script.mutex.Unlock()
	seen := removalLends(h)
	if _, err := destroy(h); err != nil {
		t.Fatalf("the destroy = %+v", diagnostics.Of(err))
	}
	if got := seen(); got["alpha"] != "renewed" || got["bravo"] != "renewed" {
		t.Fatalf("the removals were lent %v, want both holders the renewed version", got)
	}
}

// A transition decided before an update registered refuses at its re-proof,
// because the registration moved what the decision read.
func TestATransitionDecidedBeforeAnUpdateRegisteredRefusesAtItsReproof(t *testing.T) {
	t.Parallel()
	script := &leafScript{}
	h := sharedLeafHarness(t, script)
	ctx := context.Background()
	decided, _, err := h.service.serving(command{}).decideShared(ctx, testContextName, reconciliation.Destroy, reconciliation.Selection{}, nil)
	if err != nil {
		t.Fatalf("the destroy decision = %+v", diagnostics.Of(err))
	}
	if _, err := applyUpdating(h); err != nil {
		t.Fatalf("the update = %+v", diagnostics.Of(err))
	}
	moved := errors.New("moved")
	var words string
	_, _, _, err = h.service.verifyBasis(ctx, h.service.store(h.workspace.view()), decided.basis, func(current basis) error {
		words, _ = recordsMoved(decided.basis, current)
		return moved
	})
	if !errors.Is(err, moved) || !strings.Contains(words, "update") {
		t.Fatalf("the re-proof = %v naming %q, want a refusal naming the update", err, words)
	}
}

// An update registered over a done staged destroy collects a binding no
// record names, and keeps every binding the removal or its source names.
func TestAnUpdateOverAStagedDestroyCollectsOnlyUnnamedBindings(t *testing.T) {
	t.Parallel()
	definitions := chainedDefinitions()
	for index := range definitions[:2] {
		definitions[index].Request = json.RawMessage(`{"name":"` + definitions[index].ID + `","tlsRef":"` + updatedSecret + `"}`)
	}
	h := newPlannedHarness(t, definitions)
	trackVersions(h)
	script := &leafScript{}
	withScript(h, map[string][]string{"alpha": {updatedSecret}, "bravo": {updatedSecret}}, script)
	completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	removal, _ := currentRecord(t, h)
	h.binder.issued++
	stranded := fmt.Sprintf("bind-%d", h.binder.issued)
	h.binder.versions[updatedSecret] = "ver-2"
	if registered, err := h.service.serving(command{}).planUpdates(context.Background(), testContextName, true); err != nil || !registered {
		t.Fatalf("the update over the trimmed context = %v, %+v", registered, diagnostics.Of(err))
	}
	if !slices.Contains(h.binder.released, stranded) {
		t.Fatalf("the stranded binding %s was not collected; released %v", stranded, h.binder.released)
	}
	store := h.service.store(h.workspace.view())
	named, err := lineageBindings(context.Background(), store, removal.ID)
	if err != nil {
		t.Fatal(err)
	}
	source, err := lineageBindings(context.Background(), store, removal.Source)
	if err != nil {
		t.Fatal(err)
	}
	for _, binding := range joinBindings(joinBindings(named, source...), removal.Bindings...) {
		if slices.Contains(h.binder.released, binding) {
			t.Fatalf("the update collected %s, which the staged destroy or its source names", binding)
		}
	}
}

// unclassifiedCapability fails to classify the Secrets of one block once
// failing names it.
type unclassifiedCapability struct {
	leafCapability
	failing *string
}

func (c unclassifiedCapability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	if *c.failing == block.ID {
		return nil, errors.New("classes unreadable")
	}
	return c.leafCapability.SecretClasses(block)
}

// A holder whose capability cannot classify its Secrets refuses the update
// plan, naming the holder, rather than leaving its version unplaced.
func TestAHolderWhoseSecretsCannotBeClassifiedRefusesTheUpdate(t *testing.T) {
	t.Parallel()
	script := &leafScript{}
	h := sharedLeafHarness(t, script)
	failing := "bravo"
	h.reconfigure(func(c *TestConfig) {
		resolver := c.Capabilities.(testResolver)
		resolver.capability = unclassifiedCapability{leafCapability: resolver.capability.(leafCapability), failing: &failing}
		c.Capabilities = resolver
	})
	_, err := applyUpdating(h)
	reported := diagnostics.Of(err)
	if err == nil || !strings.Contains(reported[0].Message, "block bravo") {
		t.Fatalf("the apply = %+v, want a refusal naming block bravo", reported)
	}
	if tip := updateTip(t, h); tip != "" || len(script.recorded()) != 0 {
		t.Fatalf("the refused apply registered %q and ran %v", tip, script.recorded())
	}
}

// An attended apply presents the updates it runs first, each holder in order,
// and asks a question of their own before it registers them; continuing an
// unfinished update asks nothing.
func TestAnUpdateIsPresentedAndConfirmedOnItsOwnBeforeItRegisters(t *testing.T) {
	t.Parallel()
	script := &leafScript{outcome: map[string]reconciliation.Outcome{"bravo": reconciliation.OutcomeFailed}}
	h := sharedLeafHarness(t, script)
	presented, asked := len(h.presenter.presented), len(h.confirmer.questions)
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName}); err == nil {
		t.Fatal("the apply over a failed update step succeeded")
	}
	if len(h.confirmer.questions) <= asked || h.confirmer.questions[asked].Kind != confirm.UpdateSecrets {
		t.Fatalf("the apply asked %+v, want the update question first", h.confirmer.questions[asked:])
	}
	question := h.confirmer.questions[asked]
	if !slices.Equal(question.Objects, []string{updatedSecret}) || question.Plan == nil || question.Plan.Steps != 2 {
		t.Fatalf("the update question = %+v, want Secret %s over two steps", question, updatedSecret)
	}
	if len(h.presenter.presented) <= presented {
		t.Fatal("the update was confirmed without being presented")
	}
	shown := h.presenter.presented[presented]
	if shown.Verb != string(reconciliation.Update) || shown.Plan != question.Plan.Digest || len(shown.Updates) != 2 || len(shown.Steps) != 2 || shown.Steps[0].ID != "alpha" || shown.Steps[1].ID != "bravo" {
		t.Fatalf("the presented update = %+v, want alpha then bravo under the confirmed digest", shown)
	}
	script.mutex.Lock()
	script.outcome = nil
	script.mutex.Unlock()
	asked = len(h.confirmer.questions)
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName}); err != nil {
		t.Fatalf("the continuing apply = %+v", diagnostics.Of(err))
	}
	for _, question := range h.confirmer.questions[asked:] {
		if question.Kind == confirm.UpdateSecrets {
			t.Fatalf("continuing the unfinished update asked %+v", question)
		}
	}
}
