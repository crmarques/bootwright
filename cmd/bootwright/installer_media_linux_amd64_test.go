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

func appliedAs(state reconciliation.BlockState) func(context.Context, string) (lifecycle.RemovalRecords, error) {
	return func(context.Context, string) (lifecycle.RemovalRecords, error) {
		return lifecycle.RemovalRecords{State: state}, nil
	}
}

func installerMedia(block reconciliation.Block) []reconciliation.LocatedEffect {
	var media []reconciliation.LocatedEffect
	for _, effect := range block.Inverse.Effects {
		if effect.Location == "machine/"+block.Object+"/bmc" && strings.Contains(effect.Object, "Machine/"+block.Object) {
			media = append(media, effect)
		}
	}
	return media
}

// erasing names the step of the plan that erases the Machine and releases its
// virtual media, or nothing.
func erasing(plan reconciliation.Plan, machine string) string {
	for _, block := range plan.Blocks {
		if block.Implementation == physicalerase.EraseImplementation && block.Object == machine && !lifecycle.RecordedNoAction(block) && block.Relaxation != lifecycle.EraseRetain {
			return block.ID
		}
	}
	return ""
}

// The window's exit for an interrupted install, over the real frozen plans: the
// destroy plan of a bare-metal installation whose apply was cut short, failed
// or unknown, names its installer media retained on the Machine's BMC, with
// the Machine in its line and the next apply as its exit, unless the same
// plan erases the Machine, whose erase releases and ejects it; the removal of
// a pushing arm ejects it, and a libvirt Machine takes it along.
func TestTheDestroyPlanOfAnInterruptedBareMetalInstallNamesItsMediaRetainedOnTheBMC(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	seen := map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		for _, state := range []reconciliation.BlockState{reconciliation.BlockFailed, reconciliation.BlockUnknown} {
			removal, err := lifecycle.RecordedRemovalPreview(context.Background(), resolver, planned.plan.Plan, nil, nil, appliedAs(state))
			if err != nil {
				t.Errorf("%s: the removal of a %s apply refuses: %v", planned.name, state, diagnostics.Of(err))
				continue
			}
			for _, block := range removal.Plan.Blocks {
				if block.Implementation != installation.Implementation {
					continue
				}
				request, err := installation.DecodeRequest(block.Request)
				if err != nil || request.CloudInit != nil {
					continue
				}
				media := installerMedia(block)
				if len(media) == 0 || block.Inverse.Recorded == nil || len(block.Inverse.Recorded.Absent) != 0 && request.Registration == nil {
					t.Errorf("%s: a %s %s froze %+v and names no media of its BMC: %v", planned.name, state, block.ID, block.Inverse.Recorded, block.Inverse.Effects)
					continue
				}
				first, ejects := media[0], slices.Contains(block.Impacts, "eject-media "+block.Object)
				switch {
				case request.Target.Physical && erasing(removal.Plan, block.Object) != "":
					seen["bare metal"] = true
					if !slices.Equal(first.Disposition.Blocks, []string{erasing(removal.Plan, block.Object)}) || ejects {
						t.Errorf("%s: a %s erased bare-metal %s names its media as %s", planned.name, state, block.ID, first.Line())
					}
				case request.Target.Physical:
					seen["bare metal"] = true
					if first.Disposition.Kind != reconciliation.DispositionRetained || first.Disposition.Reason != reconciliation.RetainedNotRead ||
						!strings.Contains(first.Disposition.Exit, "a later apply of Machine/"+block.Object+" ejects it") || ejects {
						t.Errorf("%s: a %s bare-metal %s names its media as %s", planned.name, state, block.ID, first.Line())
					}
				case request.Target.MachinePort.MediaVolume != "":
					seen["pushing"] = true
					if first.Disposition.Kind != reconciliation.DispositionRemoved || !ejects {
						t.Errorf("%s: a %s pushing %s names its media as %s with impacts %v", planned.name, state, block.ID, first.Line(), block.Impacts)
					}
				default:
					seen["libvirt"] = true
					if first.Disposition.Kind != reconciliation.DispositionLeavesWith || !slices.Equal(first.Disposition.Blocks, []string{"machine-" + block.Object}) || ejects {
						t.Errorf("%s: a %s libvirt %s names its media as %s", planned.name, state, block.ID, first.Line())
					}
				}
			}
		}
	}
	if len(seen) != 3 {
		t.Errorf("the corpus froze interrupted media on %v, want bare metal, pushing and libvirt arms", seen)
	}
}

// A completed apply proved its media gone, so no destroy plan names it and
// the frozen answer holds both keys absent; the same plans with no records
// at all name no media.
func TestACompletedInstallFreezesItsMediaAbsentOverTheCorpus(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, planned := range plannedCorpus(t) {
		removal, err := lifecycle.RecordedRemovalPreview(context.Background(), resolver, planned.plan.Plan, nil, nil, appliedAs(reconciliation.BlockDone))
		if err != nil {
			t.Errorf("%s: the removal of a completed apply refuses: %v", planned.name, diagnostics.Of(err))
			continue
		}
		for _, block := range removal.Plan.Blocks {
			if block.Implementation != installation.Implementation {
				continue
			}
			request, err := installation.DecodeRequest(block.Request)
			if err != nil || request.CloudInit != nil {
				continue
			}
			media := installerMedia(block)
			if len(media) == 0 || block.Inverse.Recorded == nil || len(block.Inverse.Recorded.Absent) < len(media) ||
				slices.ContainsFunc(media, func(effect reconciliation.LocatedEffect) bool {
					return effect.Disposition.Kind != reconciliation.DispositionAbsent
				}) ||
				slices.Contains(block.Impacts, "eject-media "+block.Object) {
				t.Errorf("%s: a completed %s froze %+v and names its media as %v", planned.name, block.ID, block.Inverse.Recorded, media)
			}
		}
	}
}

// --unregistered states a consumer gone and nothing about the media, so a
// registering installation's removal still names the media its records leave,
// still lists it absent once they prove it gone, and carries the eject or
// trust impact of exactly the media effects it names removed.
func TestAnUnregisteredRemovalStillNamesTheMediaItsRecordsLeave(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	checked := 0
	for _, planned := range plannedCorpus(t) {
		unregistered := map[string]bool{}
		for _, block := range planned.plan.Plan.Blocks {
			if request, err := installation.DecodeRequest(block.Request); block.Implementation == installation.Implementation && err == nil && request.Registration != nil {
				unregistered[block.Object] = true
			}
		}
		if len(unregistered) == 0 {
			continue
		}
		for state, gone := range map[reconciliation.BlockState]bool{reconciliation.BlockFailed: false, reconciliation.BlockDone: true} {
			removal, err := lifecycle.RecordedRemovalPreview(context.Background(), resolver, planned.plan.Plan, nil, unregistered, appliedAs(state))
			if err != nil {
				t.Errorf("%s: the unregistered removal of a %s apply refuses: %v", planned.name, state, diagnostics.Of(err))
				continue
			}
			for _, block := range removal.Plan.Blocks {
				if !unregistered[block.Object] || block.Implementation != installation.Implementation {
					continue
				}
				media := installerMedia(block)
				if len(media) == 0 || slices.ContainsFunc(media, func(effect reconciliation.LocatedEffect) bool {
					return (effect.Disposition.Kind == reconciliation.DispositionAbsent) != gone
				}) {
					t.Errorf("%s: the unregistered %s of a %s apply names its media as %v, want gone %v", planned.name, block.ID, state, media, gone)
				}
				for _, effect := range media {
					impact := "eject-media " + block.Object
					if effect.Class == reconciliation.EffectHostSetting {
						impact = "settle-bmc-media-trust " + block.Object
					}
					if removed := effect.Disposition.Kind == reconciliation.DispositionRemoved; removed != slices.Contains(block.Impacts, impact) {
						t.Errorf("%s: the unregistered %s of a %s apply names %s with the impacts %v", planned.name, block.ID, state, effect.Line(), block.Impacts)
					}
				}
				checked++
			}
		}
	}
	if checked == 0 {
		t.Fatal("the corpus holds no registering installation")
	}
}

// --unregistered runs no removal of the installed guest, so the installation
// step of an unregistered Machine states no power-on need for it, while the
// same registering installation without it does.
func TestAnUnregisteredInstallationNeedsNoPowerOnItsMachine(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	powered, silent := 0, 0
	for _, planned := range plannedCorpus(t) {
		unregistered := map[string]bool{}
		for _, block := range planned.plan.Plan.Blocks {
			if request, err := installation.DecodeRequest(block.Request); block.Implementation == installation.Implementation && err == nil && request.Registration != nil {
				unregistered[block.Object] = true
			}
		}
		if len(unregistered) == 0 {
			continue
		}
		for arm, asked := range map[string]map[string]bool{"registered": nil, "unregistered": unregistered} {
			removal, err := lifecycle.RecordedRemovalPreview(context.Background(), resolver, planned.plan.Plan, nil, asked, appliedAs(reconciliation.BlockDone))
			if err != nil {
				t.Errorf("%s: the %s removal refuses: %v", planned.name, arm, diagnostics.Of(err))
				continue
			}
			for _, block := range removal.Plan.Blocks {
				if !unregistered[block.Object] || block.Implementation != installation.Implementation {
					continue
				}
				on := slices.Contains(needsOf(block, reconciliation.PowerOn), block.Object)
				switch {
				case asked == nil && on:
					powered++
				case asked == nil:
					t.Errorf("%s: the registering %s of a %s arm states no power-on need", planned.name, block.ID, arm)
				case on:
					t.Errorf("%s: the unregistered %s still needs %s on: %+v", planned.name, block.ID, block.Object, block.Inverse.Hosts)
				default:
					silent++
				}
			}
		}
	}
	if powered == 0 || silent == 0 {
		t.Fatalf("the corpus holds %d registering and %d unregistered installations with the compared needs", powered, silent)
	}
}

// The erase boots its own image through the Machine's virtual media: it
// releases any other media first and ejects with the trust it set after, so
// an interrupted bare-metal install's media and trust leave with an erase the
// plan runs, and stay retained, waived, under erase=<m>:retain.
func TestAnErasedBareMetalInstallsMediaLeavesWithItsErase(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	folded, waived := 0, 0
	for _, planned := range plannedCorpus(t) {
		for arm, relaxations := range removalArms(resolver, planned.plan.Plan) {
			if arm != "plain" && arm != lifecycle.EraseRetain {
				continue
			}
			removal, err := lifecycle.RecordedRemovalPreview(context.Background(), resolver, planned.plan.Plan, relaxations, nil, appliedAs(reconciliation.BlockFailed))
			if err != nil {
				t.Errorf("%s %s: the removal of a failed apply refuses: %v", planned.name, arm, diagnostics.Of(err))
				continue
			}
			for _, erase := range removal.Plan.Blocks {
				if erase.Implementation != physicalerase.EraseImplementation {
					continue
				}
				install, found := removal.Plan.Block(installation.BlockID(erase.Object))
				if !found {
					continue
				}
				for _, effect := range installerMedia(install) {
					want := reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: []string{erase.ID}}
					if erasing(removal.Plan, erase.Object) == "" {
						want = reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOperatorWaiver}
						waived++
					} else {
						folded++
					}
					if !effect.Disposition.Equal(want) || !slices.Contains(install.Inverse.Leaving(), erase.ID) && want.Kind == reconciliation.DispositionLeavesWith {
						t.Errorf("%s %s: %s names %s while %s %s runs, want %+v", planned.name, arm, install.ID, effect.Line(), erase.ID, erase.Relaxation, want)
					}
				}
			}
		}
	}
	if folded == 0 || waived == 0 {
		t.Fatalf("the corpus folds %d and waives %d installer media effects into an erase, want both", folded, waived)
	}
}
