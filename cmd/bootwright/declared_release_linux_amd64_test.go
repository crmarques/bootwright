//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// declaredReleases are the implementations whose removal declares no action,
// and declaredCorpus the inputs that hold them: the provided steps and the
// hardware release, a bare-metal Machine release, a Ceph image and, on the
// heavy stretch input, the firewall preparation.
var (
	declaredReleases = []string{"machine-baremetal-v1", "machine-hardware-v1", "storage-ceph-image-v1", "os-provided-time-v1", "os-provided-update-v1",
		"os-provided-registration-v1", "os-provided-hostname-v1", "os-host-firewall-v1", "os-host-selinux-v1"}
	declaredCorpus = []string{"lab-rhel+provided-time", "lab-rhel+selinux", "lab-rhel+provided-update", "lab-rhel+provided-registration", "lab-baremetal", "libvirt-3-nodes-ceph", "physical-tiebreaker-signon"}
)

// Each declared release of a real destroy, composed as production composes it
// over a recording runner, makes no removal run, so its attempt is lent no
// Secret part, freezes basis declared, records unchanged, completed and done
// with no evidence, and status --history names it settled by declaration. The
// gates around it still read: a released Machine's power gate observes it,
// lent its BMC material, as state-reconciliation.md "Removal dispositions"
// says.
func TestDeclaredReleasesStartNoRunnerLendNothingAndSettleByDeclaration(t *testing.T) {
	t.Parallel()
	var mutex sync.Mutex
	seen, walked := map[string]bool{}, 0
	t.Cleanup(func() {
		if t.Failed() || raceEnabled {
			return
		}
		for _, implementation := range declaredReleases {
			if !seen[implementation] && (walked == len(declaredCorpus) || implementation != "os-host-firewall-v1") {
				t.Errorf("no walked destroy settles a %s step by declaration", implementation)
			}
		}
	})
	for _, input := range declaredCorpus {
		t.Run(input, func(t *testing.T) {
			t.Parallel()
			walkSkip(t, input)
			engine := walkOf(t, input)
			engine.applyWhole()
			planned, _ := engine.previewDestroy()
			engine.stopMachines(planned.PowerOff)
			result, log, err := engine.destroyOnce(planned)
			if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("the destroy ends %+v: %+v", result, diagnostics.Of(err))
			}
			declared := map[string]string{}
			err = engine.repository.MutateLifecycle(context.Background(), engine.name, func(tx lifecycle.Transaction) error {
				store := operationstore.New(tx.Operations(), tx.Logs(), exitStamp)
				plan, err := store.ReadPlan(context.Background(), result.Receipt.Operation)
				if err != nil {
					return err
				}
				for _, block := range plan.Blocks {
					if block.Inverse == nil || block.Inverse.Basis != reconciliation.BasisDeclared {
						if slices.Contains(declaredReleases, block.Implementation) && !strings.HasPrefix(block.ID, "os-firewall-") {
							t.Errorf("the step %s (%s) froze no basis", block.ID, block.Implementation)
						}
						continue
					}
					declared[block.ID] = block.Implementation
					attempt, err := store.Attempt(context.Background(), result.Receipt.Operation, block.ID, 1)
					if err != nil {
						return err
					}
					if attempt.Outcome != reconciliation.OutcomeUnchanged || attempt.Effect != reconciliation.EffectCompleted || len(attempt.Evidence) != 0 && string(attempt.Evidence) != "null" {
						t.Errorf("the declared step %s recorded %+v", block.ID, attempt)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatalf("reading the removal: %+v", diagnostics.Of(err))
			}
			for _, entry := range log {
				if entry.sent != nil && declared[entry.sent.Block] != "" && entry.sent.Operation != lifecycle.ObserveOperation {
					t.Errorf("the declared step %s ran %s with %d lent parts", entry.sent.Block, entry.sent.Operation, len(entry.sent.Material))
				}
			}
			history, _ := contextRun(t, engine.services, 0, "status", "--context", engine.name, "--history")
			if len(declared) != 0 && !strings.Contains(history, lifecycle.DeclaredSettlement) {
				t.Errorf("status --history names no declared step:\n%s", history)
			}
			mutex.Lock()
			defer mutex.Unlock()
			walked++
			for _, implementation := range declared {
				seen[implementation] = true
			}
		})
	}
}
