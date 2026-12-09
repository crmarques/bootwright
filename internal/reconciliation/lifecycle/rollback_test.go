package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type adoptingTestCapability struct {
	*testCapability
	adopts map[string]bool
}

func (c *adoptingTestCapability) Adopts(block reconciliation.Block) []string {
	if c.adopts[block.ID] {
		return []string{block.Object}
	}
	return nil
}

func adopting(t *testing.T) *harness {
	t.Helper()
	h := scheduled(t, 1, definition("time"), definition("artifact"))
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &adoptingTestCapability{testCapability: h.capability, adopts: map[string]bool{"time": true}}}
	})
	return h
}

func TestRollbackTokenParsesWithThePerMachineTokens(t *testing.T) {
	machines, err := ParseRollbacks([]string{"rollback=witness", "erase=other:wipefs", "rollback=arbiter", "data-loss"})
	if err != nil || !slices.Equal(machines, []string{"arbiter", "witness"}) {
		t.Fatalf("rollbacks = %v, %v", machines, err)
	}
	for _, bad := range [][]string{{"rollback"}, {"rollback="}, {"rollback=Witness"}, {"rollback=witness", "rollback=witness"}} {
		if _, err := ParseRollbacks(bad); err == nil {
			t.Fatalf("%v parsed", bad)
		}
	}
	if IsRelaxationAuthorization("rollback=witness") || !IsRollbackAuthorization("rollback=witness") || IsRollbackAuthorization("data-loss") {
		t.Fatal("the rollback token is not told apart from the relaxing tokens")
	}
}

func TestRollbackRefusesUnneededForAMachineWithNoLedgerBlock(t *testing.T) {
	t.Parallel()
	h := adopting(t)
	_, err := h.service.Apply(t.Context(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Rollback: []string{"artifact"}}})
	if firstCode(err) != "authorize.unneeded" || !strings.Contains(diagnostics.Of(err)[0].Message, "rollback=artifact") || len(h.capability.applies) != 0 {
		t.Fatalf("an inapplicable rollback = %v, applies = %v", err, h.capability.applies)
	}
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Rollback: []string{"time"}}}); err == nil {
		t.Fatal("a destroy took the rollback token")
	}
}

func TestRollbackRefusesUnattended(t *testing.T) {
	t.Parallel()
	h := adopting(t)
	_, err := h.service.Apply(t.Context(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Unattended: true, Command: Command{Rollback: []string{"time"}}})
	if firstCode(err) != "authorize.relaxation-unattended" || len(h.capability.applies) != 0 {
		t.Fatalf("an unattended rollback = %v, applies = %v", err, h.capability.applies)
	}
}

func TestRollbackReachesTheApplyAttempts(t *testing.T) {
	t.Parallel()
	h := adopting(t)
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Rollback: []string{"time"}}}); err != nil {
		t.Fatal(err)
	}
	for _, execution := range h.capability.executions {
		if !RollbackAuthorized(execution, "time") {
			t.Fatalf("the attempt of %s carries rollback %v", execution.Block.ID, execution.Rollback)
		}
	}
}
