package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

type offlineRetiring struct{ *retiringTestCapability }

func (c offlineRetiring) Contract() capability.Contract {
	contract := c.retiringTestCapability.Contract()
	contract.RetiresOffline = "test retirement"
	return contract
}

// A kept declaration the engine cannot read as one closed mode refuses the
// removal plan before it is registered, with no capability call.
func TestAnUnsetOrContradictoryKeptDeclarationRefusesTheRemovalPlan(t *testing.T) {
	t.Parallel()
	declare := func(declaration KeptDeclaration, online bool) func(*harness, *retiringTestCapability) {
		return func(h *harness, _ *retiringTestCapability) {
			h.capability.declared = map[string]KeptDeclaration{"storage": declaration}
			h.capability.keptOnline = map[string]bool{"storage": online}
		}
	}
	for name, arrange := range map[string]func(*harness, *retiringTestCapability){
		"zero":                         declare(KeptDeclaration{}, false),
		"unknown":                      declare(KeptAs(reconciliation.OnKeptOnline), false),
		"untouched beside kept online": declare(KeptAs(reconciliation.OnKeptUntouched), true),
		"blank beside kept online":     declare(KeptAs(reconciliation.OnKeptBlank), true),
		"reason beside records":        declare(KeptDeclaration{Mode: reconciliation.OnKeptRecords, Reason: "it keeps"}, false),
		"refuses without reason":       declare(KeptAs(reconciliation.OnKeptRefuses), false),
		"blank beside retiring offline": func(h *harness, c *retiringTestCapability) {
			declare(KeptAs(reconciliation.OnKeptBlank), false)(h, c)
			h.reconfigure(func(cfg *TestConfig) {
				cfg.Capabilities = boundResolver{
					{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: offlineRetiring{c},
					{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}:        machineBinding{c},
				}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, c := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
			completeApply(t, h)
			applied, _ := durableOperation(t, h)
			arrange(h, c)
			calls := len(h.capability.calls)
			_, err := destroy(h)
			if firstCode(err) != engineRequestDefect.Code || !strings.Contains(diagnostics.Of(err)[0].Message, "the step storage") || len(h.capability.calls) != calls {
				t.Fatalf("the destroy over the declaration = %v after calls %v", diagnostics.Of(err), h.capability.calls[calls:])
			}
			if after, _ := durableOperation(t, h); after.ID != applied.ID {
				t.Fatalf("the refused removal registered %s", after.ID)
			}
		})
	}
	t.Run("records without a kept removal", func(t *testing.T) {
		t.Parallel()
		h, _ := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
		completeApply(t, h)
		applied, _ := durableOperation(t, h)
		preview, err := RemovalPreview(context.Background(), h.service.capabilities, frozenPlan(t, h, applied.ID), nil)
		if err != nil {
			t.Fatal(err)
		}
		h.capability.declared = map[string]KeptDeclaration{"storage": KeptAs(reconciliation.OnKeptRecords)}
		inverseOfBlock(&preview.Plan, "storage").KeptHosts = []string{"rhel-01"}
		if _, err := h.service.keptModes(preview.Plan, h.service.computePhases(preview.Plan)); firstCode(err) != engineRequestDefect.Code {
			t.Fatalf("a kept step frozen records with no kept removal = %v", diagnostics.Of(err))
		}
	})
}

// A continuation proves each step's kept and released modes again; a build
// whose declaration or kept online fact moved refuses before any effect.
func TestAContinuationWithAMovedKeptModeRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	records := func(h *harness, _ *retiringTestCapability) {
		h.capability.declared = map[string]KeptDeclaration{"storage": KeptAs(reconciliation.OnKeptRecords)}
	}
	for name, step := range map[string]struct {
		freeze, move func(*harness, *retiringTestCapability)
	}{
		"a moved declaration": {move: func(h *harness, _ *retiringTestCapability) {
			h.capability.declared = map[string]KeptDeclaration{"storage": KeptAs(reconciliation.OnKeptUntouched)}
		}},
		"a moved kept online fact": {freeze: records, move: func(h *harness, _ *retiringTestCapability) {
			h.capability.keptOnline = map[string]bool{"storage": true}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, registered := movedRemoval(t, reconciliation.OutcomeUnknown, step.freeze, step.move)
			requireMovedBeforeAnyEffect(t, h, registered, "storage", destroyInverseMoved.Code)
			if _, err := destroy(h); !strings.Contains(diagnostics.Of(err)[0].Message, "while its hosts stay") {
				t.Fatalf("the refusal = %v, want the kept mode named", diagnostics.Of(err))
			}
		})
	}
	t.Run("staged", func(t *testing.T) {
		t.Parallel()
		cluster := keptClusterHarness(t, false, "")
		completeApply(t, cluster.h)
		cluster.install.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
		staged := DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(reconciliation.StageClusters)}, SkipConfirmation: true}
		if _, err := cluster.h.service.Destroy(context.Background(), staged); err == nil {
			t.Fatal("the arranged staged destroy completed")
		}
		if install := frozenPlan(t, cluster.h, currentOperation(t, cluster.h)); blockOf(&install, "install").Inverse.OnKept != reconciliation.OnKeptRecords {
			t.Fatalf("the staged destroy froze install %+v, want records", blockOf(&install, "install").Inverse)
		}
		cluster.install.outcomes = nil
		cluster.install.declared = map[string]KeptDeclaration{"install": RefusedWhileKept("its nodes keep the installed system")}
		before := untouchedOf(cluster.h)
		_, err := cluster.h.service.Destroy(context.Background(), staged)
		if reported := diagnostics.Of(err); firstCode(err) != destroyInverseMoved.Code || !strings.Contains(reported[0].Message, "the step install is taken back records while its hosts stay") {
			t.Fatalf("the staged continuation over a moved declaration returned %v", reported)
		}
		before.require(t, cluster.h)
	})
}
