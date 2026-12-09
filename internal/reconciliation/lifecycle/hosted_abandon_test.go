package lifecycle

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// hostedTestCapability hosts the guest enrollment on the named Machine; the
// provider is no guest.
type hostedTestCapability struct {
	*abandoningTestCapability
	hosts      map[string]string
	wholeOn    map[string]string
	unreadable map[string]bool
}

func (c *hostedTestCapability) Loci(block reconciliation.Block) []Locus {
	if machine := c.wholeOn[block.ID]; machine != "" {
		return []Locus{{Machine: machine, Methods: []string{Abandon}, Whole: true}}
	}
	return c.abandoningTestCapability.Loci(block)
}

func (c *hostedTestCapability) AbandonHost(block reconciliation.Block) (string, bool, error) {
	if c.unreadable[block.Object] {
		return "", false, errors.New("the placement of " + block.Object + " does not decode")
	}
	host, guest := c.hosts[block.Object]
	return host, guest, nil
}

func hostedGuest(t *testing.T, host string, abandonable ...string) *harness {
	t.Helper()
	h := unprovedEnrollment(t)
	offered := map[string]bool{}
	for _, name := range abandonable {
		offered[name] = true
	}
	hosted := &hostedTestCapability{abandoningTestCapability: &abandoningTestCapability{testCapability: h.capability, abandonable: offered}, hosts: map[string]string{"enrollment": host}}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: hosted} })
	return h
}

// A guest whose leftover lives on its provider host is never abandoned while
// that host answers: the token refuses before registration, naming the step
// and the host, and only an abandonment of the host beside it admits it.
func TestAGuestAbandonedApartFromItsProviderHostRefuses(t *testing.T) {
	t.Parallel()
	for _, host := range []string{"", "provider"} {
		h := hostedGuest(t, host, "enrollment", "provider")
		_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment")}})
		where := "the controller"
		if host != "" {
			where = "Machine/" + host
		}
		if firstCode(err) != "destroy.abandon-unsafe" || !strings.Contains(diagnostics.Of(err)[0].Message, "whose step enrollment leaves its guest on "+where) || len(h.capability.destroys) != 0 {
			t.Fatalf("host %q: a lone guest abandonment = %v, effects = %v", host, diagnostics.Of(err), h.capability.destroys)
		}
	}
	h := hostedGuest(t, "provider", "enrollment", "provider")
	result, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment", "provider")}})
	if err != nil || result == nil || result.Receipt.State != "done" || !slices.Equal(h.capability.destroys, []string{"artifact"}) {
		t.Fatalf("a guest abandoned beside its host = %+v, %v, effects = %v", result, diagnostics.Of(err), h.capability.destroys)
	}
}

func hostedPair(t *testing.T) (*harness, *hostedTestCapability) {
	t.Helper()
	h := scheduled(t, 1, definition("provider"), dependent("provider-host", "provider"), dependent("guest-a", "provider-host"), dependent("guest-b", "provider-host"), definition("artifact"))
	offered := map[string]bool{"guest-a": true, "guest-b": true, "provider": true}
	hosted := &hostedTestCapability{abandoningTestCapability: &abandoningTestCapability{testCapability: h.capability, abandonable: offered},
		hosts: map[string]string{"guest-a": "provider", "guest-b": "provider"}, wholeOn: map[string]string{"provider-host": "provider"}, unreadable: map[string]bool{}}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: hosted} })
	if _, err := apply(h); err != nil {
		t.Fatalf("apply = %v", diagnostics.Of(err))
	}
	return h, hosted
}

// Abandoning a provider host abandons every guest it holds and the step that
// prepared it whole: the preview and the confirmation name each one, the plan
// freezes an ordinary abandonment per guest, and a continuation runs only under
// the frozen tokens, never the provider token alone. A lone guest, or a guest
// whose placement does not decode, refuses.
func TestAnAbandonedProviderHostAbandonsItsGuests(t *testing.T) {
	t.Parallel()
	h, hosted := hostedPair(t)
	destroy := func(skip bool, machines ...string) (*OperationResult, error) {
		return h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: skip, Command: Command{Relaxations: abandoning(machines...)}})
	}
	if _, err := destroy(true, "guest-a"); firstCode(err) != "destroy.abandon-unsafe" {
		t.Fatalf("a lone guest abandonment = %v", diagnostics.Of(err))
	}
	hosted.unreadable["guest-b"] = true
	if _, err := destroy(true, "provider"); firstCode(err) != "destroy.abandon-unsafe" || !strings.Contains(diagnostics.Of(err)[0].Message, "Machine/guest-b") || len(h.capability.destroys) != 0 {
		t.Fatalf("an unreadable guest placement = %v, effects = %v", diagnostics.Of(err), h.capability.destroys)
	}
	delete(hosted.unreadable, "guest-b")
	preview, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Relaxations: abandoning("provider")}})
	if err != nil {
		t.Fatalf("preview = %v", diagnostics.Of(err))
	}
	left := map[string]bool{}
	for _, step := range preview.Steps {
		left[step.ID] = step.Description == "leave "+step.ID+" in place"
	}
	if !left["guest-a"] || !left["guest-b"] || !left["provider"] || !left["provider-host"] || left["artifact"] {
		t.Fatalf("provider abandonment preview = %+v", preview.Steps)
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := destroy(false, "provider"); err == nil {
		t.Fatal("the unproved destroy completed")
	}
	asked := h.confirmer.questions[len(h.confirmer.questions)-1]
	if asked.Plan == nil || !asked.Plan.Attended || !slices.Equal(asked.Plan.Abandoned, []string{"Machine/guest-a", "Machine/guest-b", "Machine/provider"}) {
		t.Fatalf("the question binds %+v", asked.Plan)
	}
	frozen := frozenRelaxations(currentPlan(t, h))
	if !maps.Equal(frozen, abandoning("guest-a", "guest-b", "provider")) {
		t.Fatalf("the plan froze %v", frozen)
	}
	if _, err := destroy(true, "provider"); firstCode(err) != "authorize.relaxation-changed" || !strings.Contains(diagnostics.Of(err)[0].Message, "abandon=guest-a, abandon=guest-b, abandon=provider") {
		t.Fatalf("a continuation under the provider token alone = %v, %v", err, diagnostics.Of(err))
	}
	result, err := destroy(true, "guest-a", "guest-b", "provider")
	if firstCode(err) == "authorize.relaxation-changed" || result == nil || !strings.HasSuffix(result.NextCommand, "--authorize abandon=guest-a --authorize abandon=guest-b --authorize abandon=provider") {
		t.Fatalf("a continuation under the frozen tokens = %+v, %v", result, diagnostics.Of(err))
	}
}
