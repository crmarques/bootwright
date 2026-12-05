package lifecycle

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// The record answer is asked only where the step's kept mode asks for it, and
// only narrows: a refusal turns a records or online step into the refusal,
// and an admitting answer never admits a step whose mode refuses.
func TestARecordAnswerOnlyNarrowsTheKeptMode(t *testing.T) {
	t.Parallel()
	staged := DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(reconciliation.StageClusters)}, SkipConfirmation: true}
	t.Run("a refusal narrows records", func(t *testing.T) {
		t.Parallel()
		cluster := keptClusterHarness(t, false, "")
		completeApply(t, cluster.h)
		if mode, err := cluster.h.service.liveKept(appliedBlock(t, cluster.h, "install")); err != nil || mode.onKept != reconciliation.OnKeptRecords {
			t.Fatalf("the installation derives %+v, %v, want records", mode, err)
		}
		cluster.install.refuse = "its nodes hold a narrowed installation"
		before := untouchedOf(cluster.h)
		_, err := cluster.h.service.Destroy(context.Background(), staged)
		if reported := diagnostics.Of(err); firstCode(err) != destroyStageKeepsHost.Code || !strings.Contains(reported[0].Message, "the step install runs on Machine/node-1, Machine/node-2") ||
			!strings.Contains(reported[0].Message, cluster.install.refuse) {
			t.Fatalf("a refusing record answer on a records step returned %v", reported)
		}
		before.require(t, cluster.h)
	})
	t.Run("a refusal narrows online", func(t *testing.T) {
		t.Parallel()
		cluster := keptOnlineHarness(t, keptOnlineOptions{})
		completeApply(t, cluster.h)
		cluster.power("node-1", true)
		if mode, err := cluster.h.service.liveKept(appliedBlock(t, cluster.h, "storage")); err != nil || mode.onKept != reconciliation.OnKeptOnline {
			t.Fatalf("the storage cluster derives %+v, %v, want online", mode, err)
		}
		before := untouchedOf(cluster.h)
		_, err := cluster.h.service.Destroy(context.Background(), staged)
		if reported := diagnostics.Of(err); firstCode(err) != destroyStageKeepsHost.Code || !strings.Contains(reported[0].Message, "(B491)") {
			t.Fatalf("a refusing record answer on an online step returned %v", reported)
		}
		before.require(t, cluster.h)
	})
	t.Run("an admitting answer never admits a refusing mode", func(t *testing.T) {
		t.Parallel()
		cluster := keptClusterHarness(t, false, "")
		completeApply(t, cluster.h)
		cluster.install.declared = map[string]KeptDeclaration{"install": RefusedWhileKept("its nodes keep the installed system")}
		cluster.install.mutex.Lock()
		cluster.install.asked = 0
		cluster.install.mutex.Unlock()
		before := untouchedOf(cluster.h)
		_, err := cluster.h.service.Destroy(context.Background(), staged)
		reported := diagnostics.Of(err)
		if firstCode(err) != destroyStageKeepsHost.Code || !slices.ContainsFunc(reported, func(diagnostic diagnostics.Diagnostic) bool {
			return strings.Contains(diagnostic.Message, "Machine/node-1")
		}) {
			t.Fatalf("a step declared refusing whose answer admits returned %v", reported)
		}
		cluster.install.mutex.Lock()
		asked := cluster.install.asked
		cluster.install.mutex.Unlock()
		if asked != 0 {
			t.Fatalf("the refusing step's record answer was asked %d times", asked)
		}
		before.require(t, cluster.h)
	})
}

// keptHosts and its helpers in staged.go decide from the derived kept modes
// alone: no optional kept port is asserted there and no kept fact is read
// beside the mode; kept_modes.go derives them and reads only what it lists.
func TestKeptHostsReadsOnlyTheDerivedModes(t *testing.T) {
	t.Parallel()
	derives := []string{"assertion to KeptHostRemoval", "assertion to DiskRereading", "read of KeptOnline", "read of RetiresOffline", "read of KeptHostsRefusal", "read of RereadRefusal"}
	for file, allowed := range map[string][]string{"staged.go": nil, "kept_modes.go": derives} {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ports := []string{"KeptHostRemoval", "KeptHostAnswerer", "DiskRereading"}
		reads := []string{"KeptOnline", "RetiresOffline", "KeptHostsRefusal", "RereadRefusal"}
		var found []string
		ast.Inspect(parsed, func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.TypeAssertExpr:
				if name, named := typed.Type.(*ast.Ident); named && slices.Contains(ports, name.Name) {
					found = append(found, "assertion to "+name.Name)
				}
			case *ast.SelectorExpr:
				if slices.Contains(reads, typed.Sel.Name) {
					found = append(found, "read of "+typed.Sel.Name)
				}
			}
			return true
		})
		if extra := slices.DeleteFunc(found, func(use string) bool { return slices.Contains(allowed, use) }); len(extra) != 0 {
			t.Fatalf("%s decides kept hosts beside the derived modes: %v", file, extra)
		}
	}
}

func appliedBlock(t *testing.T, h *harness, id string) reconciliation.Block {
	t.Helper()
	applied, _ := durableOperation(t, h)
	plan := frozenPlan(t, h, applied.ID)
	return *blockOf(&plan, id)
}

func TestAStagedDestroyOverAStepThisBuildLacksRefusesOtherBuild(t *testing.T) {
	t.Parallel()
	for _, lost := range []string{"OpenShiftAddon", "ClusterMedia"} {
		t.Run(lost, func(t *testing.T) {
			t.Parallel()
			cluster := keptClusterHarness(t, false, "")
			completeApply(t, cluster.h)
			cluster.h.reconfigure(func(c *TestConfig) {
				next := keptResolver{}
				for binding, capability := range c.Capabilities.(keptResolver) {
					if binding.Kind != lost {
						next[binding] = capability
					}
				}
				c.Capabilities = next
			})
			before := untouchedOf(cluster.h)
			_, err := cluster.h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(reconciliation.StageClusters)}, SkipConfirmation: true})
			reported := diagnostics.Of(err)
			if len(reported) == 0 || !refusedAsStop(reported[0].Code, engineOtherBuild) || !strings.Contains(reported[0].Message, "provides no") {
				t.Fatalf("a staged destroy over a step without its %s binding returned %v", lost, reported)
			}
			before.require(t, cluster.h)
		})
	}
}
