//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"os"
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
// it; a bare-metal Ceph node of env-ha-shape so cut short freezes skip and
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
					if planned.name == "env-ha-shape" {
						seen["skip"] = true
					}
					satellite := request.Registration.Satellite.Hostname
					if recorded.Answer != reconciliation.RecordedSkip || len(recorded.Absent) != 0 || disposition.Kind != reconciliation.DispositionRetained ||
						disposition.Reason != reconciliation.RetainedUnprovedOwner || !strings.Contains(line, "Satellite "+satellite) || !strings.Contains(line, "remove host "+block.Object+" from Satellite "+satellite) ||
						slices.Contains(block.Impacts, "power-on "+block.Object) {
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
	if !seen["probe"] {
		probeOfTheSourceFixture(t, resolver)
	}
}

// probeOfTheSourceFixture freezes the probe of a corpus input's registering
// guest, its frozen request given the installation package fixture's
// Satellite as its subscription source and that Satellite's registration
// session, where no corpus input plans one; its removal is planned whole.
func probeOfTheSourceFixture(t *testing.T, resolver lifecycle.CapabilityResolver) {
	t.Helper()
	data, err := os.ReadFile("../../internal/managedos/installation/testdata/request-lab-rhel-subscription-source.golden")
	if err != nil {
		t.Fatal(err)
	}
	var source installation.Request
	if err := json.Unmarshal(data, &source); err != nil || source.Registration.Satellite.ContentView != "" {
		t.Fatalf("the subscription-source fixture = %+v (%v)", source.Registration, err)
	}
	for _, planned := range plannedCorpus(t) {
		definitions, object := []reconciliation.BlockDefinition{}, ""
		for _, block := range planned.plan.Plan.Blocks {
			definition := block.BlockDefinition
			if request, err := installation.DecodeRequest(block.Request); err == nil && object == "" && block.Implementation == installation.Implementation &&
				request.Registration != nil && request.Registration.Satellite == nil && (request.Update == nil) == (source.Update == nil) && !request.Target.Physical && request.CloudInit == nil {
				request.Registration.InstallSource, request.Registration.Satellite = true, source.Registration.Satellite
				request.Budgets.Sessions.Registration = source.Budgets.Sessions.Registration
				if definition.Request, err = request.Canonical(); err != nil {
					t.Fatal(err)
				}
				object = block.Object
			}
			definitions = append(definitions, definition)
		}
		if object == "" {
			continue
		}
		applied, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
		if err != nil {
			t.Fatalf("%s: %v", planned.name, diagnostics.Of(err))
		}
		removal, err := lifecycle.RecordedRemovalPreview(context.Background(), resolver, applied, nil, nil, installedRecords(t, applied, nil))
		if err != nil {
			t.Fatalf("%s: the subscription-sourced guest's removal refuses: %v", planned.name, diagnostics.Of(err))
		}
		block, _ := removal.Plan.Block(installation.BlockID(object))
		if recorded := block.Inverse.Recorded; recorded == nil || recorded.Answer != reconciliation.RecordedProbe || recorded.WaitSeconds != 600 ||
			!strings.HasPrefix(block.Description, "start "+object+" from its installed disk") {
			t.Fatalf("%s: the cut-short subscription-sourced guest froze %+v and %q", planned.name, block.Inverse.Recorded, block.Description)
		}
		return
	}
	t.Fatal("no corpus input plans a registering guest to probe")
}
