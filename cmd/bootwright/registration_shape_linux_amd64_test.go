//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// installedRecords answers each installation block's apply records: the marker
// proof it published before it registered when prepared names it, none
// otherwise.
func installedRecords(t *testing.T, plan reconciliation.Plan, prepared map[string]bool) func(context.Context, string) (lifecycle.RemovalRecords, error) {
	return func(_ context.Context, id string) (lifecycle.RemovalRecords, error) {
		block, found := plan.Block(id)
		records := lifecycle.RemovalRecords{State: reconciliation.BlockFailed}
		if !found || block.Implementation != installation.Implementation || !prepared[block.Object] {
			return records, nil
		}
		request, err := installation.DecodeRequest(block.Request)
		if err != nil {
			return records, err
		}
		marker, err := installation.MarkerFor(request, block.RequestDigest)
		if err != nil {
			t.Fatal(err)
		}
		quoted, _ := json.Marshal(string(marker))
		records.Preparations = []json.RawMessage{json.RawMessage(`{"marker":` + string(quoted) + `}`)}
		return records, nil
	}
}

// The window's exit for a cut-short registering installation, over the real
// frozen plans: one whose apply recorded its marker proof freezes guest and
// removes its consumer; a Bootwright-created guest disk whose installer
// registered from its subscription source, cut short before that proof,
// freezes probe with its wait and keeps its consumer until the probe proves
// it (no corpus input plans one yet; the lifecycle registration-shape
// journeys freeze it over this capability); a bare-metal Ceph node of env-ha-shape so cut short freezes skip and
// keeps its installer's Satellite consumer, its line naming the Satellite and
// the Machine.
func TestACutShortRegisteringInstallationFreezesItsRegistrationShape(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	seen := map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		applied := planned.plan.Plan
		for _, prepared := range []bool{true, false} {
			machines := map[string]bool{}
			for _, block := range applied.Blocks {
				machines[block.Object] = prepared
			}
			removal, err := lifecycle.RecordedRemovalPreview(context.Background(), resolver, applied, nil, nil, installedRecords(t, applied, machines))
			if err != nil {
				t.Errorf("%s: the removal with records prepared %v refuses: %v", planned.name, prepared, diagnostics.Of(err))
				continue
			}
			for _, block := range removal.Plan.Blocks {
				if block.Implementation != installation.Implementation {
					continue
				}
				request, err := installation.DecodeRequest(block.Request)
				if err != nil || request.Registration == nil {
					continue
				}
				recorded := block.Inverse.Recorded
				consumer := slices.IndexFunc(block.Inverse.Effects, func(effect reconciliation.LocatedEffect) bool {
					return effect.Location == "external/"+request.Registration.EntitlementRef
				})
				if recorded == nil || consumer < 0 {
					t.Errorf("%s: %s froze %+v with effects %v", planned.name, block.ID, recorded, block.Inverse.Effects)
					continue
				}
				line := block.Inverse.Effects[consumer].Line()
				disposition := block.Inverse.Effects[consumer].Disposition
				switch {
				case prepared:
					seen["guest"] = true
					if recorded.Answer != reconciliation.RecordedGuest || disposition.Kind != reconciliation.DispositionRemoved || !strings.HasPrefix(block.Description, "unregister ") {
						t.Errorf("%s: a proved %s froze %+v, %q and %s", planned.name, block.ID, recorded, block.Description, line)
					}
				case request.Registration.InstallSource && !request.Target.Physical:
					seen["probe"] = true
					if recorded.Answer != reconciliation.RecordedProbe || recorded.WaitSeconds != 600 || disposition.Reason != reconciliation.RetainedUnprovedOwner ||
						!strings.HasPrefix(block.Description, "start "+block.Object+" from its installed disk") {
						t.Errorf("%s: a cut-short guest %s froze %+v, %q and %s", planned.name, block.ID, recorded, block.Description, line)
					}
				case request.Registration.InstallSource:
					// B2347: the skip shape keeps its on row, so the session boots and returns it.
					if planned.name == "env-ha-shape" {
						seen["skip"] = true
					}
					satellite := request.Registration.Satellite.Hostname
					if recorded.Answer != reconciliation.RecordedSkip || len(recorded.Absent) != 0 || disposition.Kind != reconciliation.DispositionRetained ||
						disposition.Reason != reconciliation.RetainedUnprovedOwner || !strings.Contains(line, "Satellite "+satellite) || !strings.Contains(line, "remove host "+block.Object+" from Satellite "+satellite) ||
						!slices.Contains(block.Impacts, "power-on "+block.Object) || !slices.Contains(block.Impacts, "power-off "+block.Object) {
						t.Errorf("%s: a cut-short bare-metal %s froze %+v, impacts %v and %s", planned.name, block.ID, recorded, block.Impacts, line)
					}
				default:
					if recorded.Answer != reconciliation.RecordedSkip || disposition.Kind != reconciliation.DispositionAbsent {
						t.Errorf("%s: a cut-short %s that registers only after its marker proof froze %+v and %s", planned.name, block.ID, recorded, line)
					}
				}
			}
		}
	}
	if !seen["guest"] || !seen["skip"] {
		t.Errorf("the corpus froze only %v, want guest and env-ha-shape's bare-metal skip", seen)
	}
}
