//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// unbootedInstalls answers the records of an apply cut short before any
// installer booted: each erase reads its original installation pending. Every
// other block reads failed, whose records freeze nothing absent, so the
// erase's answer is the only one that lists absent effects.
func unbootedInstalls(t *testing.T, applied reconciliation.Plan) func(context.Context, string) (lifecycle.RemovalRecords, error) {
	return func(_ context.Context, id string) (lifecycle.RemovalRecords, error) {
		block, _ := applied.Block(id)
		if block.Implementation != physicalerase.EraseImplementation {
			return lifecycle.RemovalRecords{State: reconciliation.BlockFailed}, nil
		}
		records := lifecycle.RemovalRecords{State: reconciliation.BlockPending}
		request, err := physicalerase.DecodeEraseRequest(block.Request)
		if err != nil {
			t.Fatal(err)
		}
		machine := request.Install.Identity.Object
		if install, found := applied.Block(installation.BlockID(machine)); found {
			records.Dependents = []lifecycle.BlockEvidence{{Operation: "op-" + strings.Repeat("a", 32), Block: install, Kind: installation.Kind, Object: machine,
				Implementation: installation.Implementation, Verb: reconciliation.Apply, State: reconciliation.BlockPending}}
		}
		return records, nil
	}
}

// The real frozen plans: an erase whose installation never booted its
// installer freezes no-action through the engine's own removal planner, its
// declared disks' installed contents absent, and the plan carries the answer.
func TestAnUnbootedInstallFreezesItsEraseAsNoActionOverTheCorpus(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	checked := 0
	for _, planned := range plannedCorpus(t) {
		if !slices.ContainsFunc(planned.plan.Plan.Blocks, func(block reconciliation.Block) bool {
			return block.Implementation == physicalerase.EraseImplementation
		}) {
			continue
		}
		removal, err := lifecycle.RecordedRemovalPreview(context.Background(), resolver, planned.plan.Plan, nil, nil, unbootedInstalls(t, planned.plan.Plan))
		if err != nil {
			t.Errorf("%s: the removal of an unbooted install refuses: %v", planned.name, diagnostics.Of(err))
			continue
		}
		for _, block := range removal.Plan.Blocks {
			if block.Implementation != physicalerase.EraseImplementation {
				if block.Inverse != nil && block.Inverse.Recorded != nil && len(block.Inverse.Recorded.Absent) != 0 {
					t.Errorf("%s: %s froze %v absent, so the erase is not the only answer listing absent effects", planned.name, block.ID, block.Inverse.Recorded.Absent)
				}
				continue
			}
			checked++
			inverse := block.Inverse
			if inverse == nil || inverse.Recorded == nil || inverse.Recorded.Answer != reconciliation.RecordedNoAction || len(inverse.Recorded.Absent) == 0 ||
				!strings.HasPrefix(block.Description, "erase nothing on the declared physical disks of "+block.Object) {
				t.Errorf("%s: the unbooted %s froze %+v (%q)", planned.name, block.ID, inverse, block.Description)
				continue
			}
			for _, key := range inverse.Recorded.Absent {
				if !slices.ContainsFunc(inverse.Effects, func(effect reconciliation.LocatedEffect) bool {
					return effect.Key() == key && effect.Disposition.Kind == reconciliation.DispositionAbsent
				}) {
					t.Errorf("%s: the unbooted %s lists %s absent but freezes %v", planned.name, block.ID, key, inverse.Effects)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("the corpus holds no physical erase")
	}
}
