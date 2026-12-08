package reconciliation

import (
	"reflect"
	"testing"
)

func TestEveryRemainsReasonHasOnePhrase(t *testing.T) {
	reasons := []string{RetainedSharedSoftware, RetainedOperatorHost, RetainedSetOnly, RetainedOutlivesContext, RetainedOperatorWaiver, RetainedAbandonment, RetainedReleasedMachine, RetainedUnprovedOwner, RetainedNotRead, RetainedOutlivedService}
	seen := map[string]string{}
	for _, reason := range reasons {
		if !KnownRetainedReason(reason) {
			t.Fatalf("%s is no reason of the closed set", reason)
		}
		why, known := RemainsWhy(reason, "m")
		if !known || why == "" {
			t.Fatalf("the retained reason %s has no Remains phrase", reason)
		}
		if other, taken := seen[why]; taken {
			t.Fatalf("the reasons %s and %s share the phrase %q", other, reason, why)
		}
		seen[why] = reason
	}
	if len(remainsWhy) != len(reasons) {
		t.Fatalf("the Remains phrases name %d reasons, the closed set holds %d", len(remainsWhy), len(reasons))
	}
	if why, known := RemainsWhy("an-unknown-reason", "m"); known || why != "" {
		t.Fatalf("an unknown reason reads %q", why)
	}
	if got := whyOf("an-unknown-reason", "m"); got != "kept" {
		t.Fatalf("an unknown reason prints %q, not a raw reason", got)
	}
	if why, _ := RemainsWhy(RetainedOperatorWaiver, "ceph-01"); why != "kept by erase=ceph-01:retain" {
		t.Fatalf("the waiver phrase reads %q", why)
	}
}

func TestRemainsGroupsRetainedEffectsByMachineAndPlace(t *testing.T) {
	machine := Block{BlockDefinition: BlockDefinition{ID: "machine-a", Kind: "Machine", Object: "a", ClusterOwners: []string{"c"},
		Impacts: []string{"metadata-clear serial:D1", "power-off a"},
		Inverse: &Inverse{Covers: CoverageDataDisks, Effects: []LocatedEffect{
			RetainedEffect(EffectData, RootOf("a"), "the server", RetainedReleasedMachine),
			RemovedEffect(EffectDiskOverwrite, "machine/a/disk/D1", "the metadata regions of serial:D1"),
		}}}}
	cluster := Block{BlockDefinition: BlockDefinition{ID: "cluster-c", Kind: "OpenShiftCluster", Object: "c", Inverse: &Inverse{Effects: []LocatedEffect{
		RetainedEffect(EffectData, "cluster/c", "the installed cluster c", RetainedReleasedMachine),
		RetainedEffect(EffectData, LocationController, "the cache", RetainedOutlivesContext),
		{Class: EffectConfiguration, Location: ServiceOf("Ceph", "s"), Object: "the pool", Disposition: Disposition{Kind: DispositionLeavesWith, Blocks: []string{"machine-a"}}},
	}}}}
	earlier := Block{BlockDefinition: BlockDefinition{ID: "earlier", Kind: "ArtifactServer", Object: "e", Inverse: &Inverse{Effects: []LocatedEffect{
		RetainedEffect(EffectData, LocationController, "the earlier archive", RetainedOutlivesContext),
	}}}}
	got := RemainsOf(Plan{Verb: Destroy, Blocks: []Block{earlier}}, Plan{Verb: Destroy, Blocks: []Block{machine, cluster}})
	want := Remains{
		{Machine: "a", Lines: []RemainsLine{
			{Object: "the installed cluster c", Location: "cluster/c", Why: "released, left as it is"},
			{Object: "serial:D1", Location: "machine/a/disk/D1", Why: RemainsCleared},
			{Object: "the server", Location: "machine/a/root", Why: "released, left as it is"},
		}},
		{Place: LocationController, Lines: []RemainsLine{
			{Object: "the cache", Location: LocationController, Why: "outlives this context"},
			{Object: "the earlier archive", Location: LocationController, Why: "outlives this context"},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Remains:\n got %+v\nwant %+v", got, want)
	}
	if got.Machines() != 1 {
		t.Fatalf("Remains count %d Machines", got.Machines())
	}
	kept := RemainsKeeping([]Block{machine}, Plan{Verb: Destroy, Blocks: []Block{cluster}})
	if kept[0].Machine != "a" || kept[0].Lines[0].Why != "stays on c, which this destroy keeps" {
		t.Fatalf("a staged destroy names the kept cluster as %+v", kept)
	}
	rooted := machine
	rooted.Inverse = &Inverse{Covers: CoverageRootCleared}
	rooted.Impacts = nil
	if lines := RemainsOf(Plan{Verb: Destroy, Blocks: []Block{rooted}})[0].Lines; len(lines) != 1 || lines[0].Object != RemainsRootDisk || lines[0].Why != RemainsCleared {
		t.Fatalf("a root-cleared Machine reads %+v", lines)
	}
}

func TestRemainsNameEveryClearedDiskOnceAtItsPlannedLocation(t *testing.T) {
	relaxed := Block{BlockDefinition: BlockDefinition{ID: "machine-a", Kind: "Machine", Object: "a", Relaxation: RelaxMetadataClear,
		Impacts: []string{"boot-offline-erase a", "relax-erase a (--authorize erase=a:metadataClear)", "metadata-clear serial:D1 (relaxed from logical-overwrite)", "metadata-clear /dev/sdb (relaxed from logical-overwrite)"},
		Inverse: &Inverse{Covers: CoverageDataDisks, Effects: []LocatedEffect{
			RemovedEffect(EffectDiskOverwrite, "machine/a/disk/D1", "the metadata regions of serial:D1"),
			RemovedEffect(EffectDiskOverwrite, "machine/a/disk/hex:2f6465762f736462", "the metadata regions of /dev/sdb"),
		}}}}
	want := []RemainsLine{
		{Object: "serial:D1", Location: "machine/a/disk/D1", Why: RemainsCleared},
		{Object: "/dev/sdb", Location: "machine/a/disk/hex:2f6465762f736462", Why: RemainsCleared},
	}
	if got := RemainsOf(Plan{Verb: Destroy, Blocks: []Block{relaxed}}); len(got) != 1 || !reflect.DeepEqual(got[0].Lines, want) {
		t.Fatalf("a destroy relaxed to metadataClear names its cleared data disks as %+v", got)
	}
	unplanned := relaxed
	unplanned.Inverse = &Inverse{Covers: CoverageDataDisks}
	for _, line := range RemainsOf(Plan{Verb: Destroy, Blocks: []Block{unplanned}})[0].Lines {
		if _, err := ParseLocation(line.Location); err != nil {
			t.Fatalf("a cleared disk without a planned effect is located outside the grammar: %+v", line)
		}
	}
	rooted := relaxed
	rooted.Impacts = []string{"metadata-clear /dev/sda", "metadata-clear serial:D1"}
	rooted.Inverse = &Inverse{Covers: CoverageRootCleared, Effects: []LocatedEffect{
		RemovedEffect(EffectDiskOverwrite, RootOf("a"), "the metadata regions of /dev/sda"),
		RemovedEffect(EffectDiskOverwrite, "machine/a/disk/D1", "the metadata regions of serial:D1"),
	}}
	want = []RemainsLine{
		{Object: "serial:D1", Location: "machine/a/disk/D1", Why: RemainsCleared},
		{Object: RemainsRootDisk, Location: RootOf("a"), Why: RemainsCleared},
	}
	if got := RemainsOf(Plan{Verb: Destroy, Blocks: []Block{rooted}}); len(got) != 1 || !reflect.DeepEqual(got[0].Lines, want) {
		t.Fatalf("a cleared root is named %+v, not once", got)
	}
}

// Only the engine writes a consumer's outlived-provider line: no capability
// may claim it, while a frozen removal holds it.
func TestTheOutlivedProviderReasonIsEngineOnly(t *testing.T) {
	line := LocatedEffect{Class: EffectConfiguration, Location: "machine/mirror/root", Object: "os-provided-time on Machine/mirror keeps using NTPServer/lab-ntp",
		Disposition: Disposition{Kind: DispositionRetained, Reason: RetainedOutlivedService}}
	if line.ValidClaim() {
		t.Fatal("a capability may claim the engine's outlived-provider line")
	}
	definition := BlockDefinition{ID: "os-time-mirror", Inverse: &Inverse{Effects: []LocatedEffect{line}}}
	if err := validEffects(definition); err != nil {
		t.Fatalf("a frozen removal refuses the engine's line: %v", err)
	}
}
