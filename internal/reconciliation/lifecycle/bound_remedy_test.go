package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// unfixed is what a remedy writes for the digest of a plan that is not fixed
// yet; only bootwright plan prints the digest itself.
const unfixed = "data-loss=" + DigestPlaceholder

// shownBinding is the bound data-loss authorization the context's plan prints
// now, which is what an operator reads before repeating a remedy.
func shownBinding(t *testing.T, h *harness, contextName string) string {
	t.Helper()
	preview, err := h.service.Plan(context.Background(), PlanRequest{Verb: dryRunVerb(h.service, contextName), ContextName: contextName})
	if err != nil || len(preview.Authorizations) != 1 || !strings.HasPrefix(preview.Authorizations[0], "data-loss=") {
		t.Fatalf("the plan of %s = %+v (%v), want one bound data-loss authorization", contextName, preview, err)
	}
	return preview.Authorizations[0]
}

// authorizeTokens reads the --authorize values a command names.
func authorizeTokens(command string) []string {
	tokens := []string{}
	for _, part := range strings.Split(command, " --authorize ")[1:] {
		token := part
		if end := strings.Index(part, ">"); strings.Contains(part, "=<") && end >= 0 {
			token = part[:end+1]
		} else if end := strings.IndexAny(part, " ,"); end >= 0 {
			token = part[:end]
		}
		tokens = append(tokens, token)
	}
	return tokens
}

// reviewed is tokens as an operator runs them after reading the plan: a
// placeholder becomes the digest the plan prints.
func reviewed(tokens []string, shown string) []string {
	out := make([]string, len(tokens))
	for index, token := range tokens {
		out[index] = strings.Replace(token, unfixed, shown, 1)
	}
	return out
}

// noBareAuthorization fails when a text tells the operator to pass a token
// without the digest of its steps, which an unattended invocation refuses.
func noBareAuthorization(t *testing.T, text string) {
	t.Helper()
	for _, token := range authorizeTokens(text) {
		if !strings.Contains(token, "=") {
			t.Fatalf("%q names a bare --authorize %s, which --yes refuses", text, token)
		}
	}
}

// A service built with no confirmer is never asked and never skips the
// question: no operator can answer, so the run is unattended and a bare
// data-loss refuses naming the bound form, and a bound one reaches the
// confirmation, which refuses as a composition defect before registering.
// The bound repeat under --yes completes (Q117).
func TestAMissingConfirmerRefusesEveryQuestion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{destructive("artifacts")})
	shown := shownBinding(t, h, "lab")
	h.reconfigure(func(c *TestConfig) { c.Options.Confirmer = nil })
	_, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", Authorizations: []string{"data-loss"}})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != authorizeStale.Code {
		t.Fatalf("the unconfirmable bare apply reported %+v (%v)", reported, err)
	}
	_, err = h.service.Apply(ctx, ApplyRequest{ContextName: "lab", Authorizations: []string{shown}})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "runtime.internal" || reported[0].Message != "the apply confirmation is not configured" ||
		h.workspace.mutations != 0 || len(h.capability.applies) != 0 {
		t.Fatalf("the unconfirmable bound apply reported %+v (%v)", reported, err)
	}
	result, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", Authorizations: []string{shown}, SkipConfirmation: true, Unattended: true})
	if err != nil || result.Receipt.State != "done" {
		t.Fatalf("the repeat the remedy names = %+v (%v), want it to complete", result, err)
	}
}
