package installation

import (
	"context"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

func armRequest(t *testing.T, arm string) Request {
	t.Helper()
	request := pinnedRequest(t, labCatalog())
	switch arm {
	case "bare metal":
		request.Target.Physical = true
	case "vSphere", "KubeVirt":
		request.Target.MachinePort.MediaVolume = "rhel-01-media"
	}
	return request
}

func mediaOf(t *testing.T, removal lifecycle.Removal, class string) reconciliation.LocatedEffect {
	t.Helper()
	for _, effect := range removal.Effects {
		if effect.Location == "machine/rhel-01/bmc" && effect.Class == class && strings.Contains(effect.Object, "Machine/rhel-01") {
			return effect
		}
	}
	t.Fatalf("the removal %+v names no %s effect of the Machine's BMC", removal.Effects, class)
	return reconciliation.LocatedEffect{}
}

func shapedOf(t *testing.T, request Request, absent []string) lifecycle.Removal {
	t.Helper()
	removal, err := New(nil).ShapedRemoval(context.Background(), registeringBlock(t, request), reconciliation.Recorded{Answer: reconciliation.RecordedSkip, Absent: absent})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return removal
}

// The installer media an interrupted apply may have left follows its arm: a
// pushing arm's removal ejects it, a libvirt Machine takes its emulated BMC
// with it, and bare metal names only the removal of its own media.
func TestInterruptedMediaFollowsItsArm(t *testing.T) {
	for arm, test := range map[string]struct {
		want   reconciliation.Disposition
		ejects bool
	}{
		"bare metal": {want: reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}, ejects: true},
		"libvirt":    {want: reconciliation.Disposition{}},
		"vSphere":    {want: reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}, ejects: true},
		"KubeVirt":   {want: reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}, ejects: true},
	} {
		t.Run(arm, func(t *testing.T) {
			removal := shapedOf(t, armRequest(t, arm), nil)
			media := mediaOf(t, removal, reconciliation.EffectConfiguration)
			if !media.Disposition.Equal(test.want) || !strings.Contains(media.Object, "installer image") {
				t.Errorf("%s claims %s, want %+v", arm, media.Line(), test.want)
			}
			if ejects := slices.Contains(removal.Impacts, "eject-media rhel-01"); ejects != test.ejects || !slices.IsSorted(removal.Impacts) {
				t.Errorf("%s impacts %v, ejects %v, want %v", arm, removal.Impacts, ejects, test.ejects)
			}
		})
	}
}

// The trust effect names what the BMC keeps until its media is ejected, and
// exists only when the request imports a certificate or leaves verification off.
func TestMediaTrustIsNamedOnlyWhenTheRequestSettlesIt(t *testing.T) {
	for name, test := range map[string]struct {
		media VirtualMedia
		trust string
	}{
		"nothing to settle":        {media: VirtualMedia{Trust: "importCertificate"}},
		"imported certificate":     {media: VirtualMedia{Trust: "importCertificate", RemoveCertificate: true}, trust: "the artifact server's certificate"},
		"verification left off":    {media: VirtualMedia{Trust: "disableVerification", RestoreVerification: true}, trust: "the media verification"},
		"verification kept off":    {media: VirtualMedia{Trust: "disableVerification"}},
		"enabled verification set": {media: VirtualMedia{Trust: "importCertificate", EnableVerification: true}},
	} {
		t.Run(name, func(t *testing.T) {
			request := armRequest(t, "bare metal")
			request.Target.Controller.VirtualMedia = test.media
			trusts := slices.DeleteFunc(mediaEffects(request), func(effect reconciliation.LocatedEffect) bool {
				return effect.Class != reconciliation.EffectHostSetting
			})
			if test.trust == "" && len(trusts) != 0 || test.trust != "" && (len(trusts) != 1 || !strings.Contains(trusts[0].Object, test.trust) || trusts[0].Disposition.Reason != reconciliation.RetainedNotRead ||
				!strings.Contains(trusts[0].Disposition.Exit, "only when")) {
				t.Fatalf("the trust effects %+v, want %q", trusts, test.trust)
			}
		})
	}
	request := armRequest(t, "bare metal")
	request.CloudInit = &CloudInit{}
	if effects := mediaEffects(request); len(effects) != 0 {
		t.Fatalf("a clone seed boots no installer media, yet names %+v", effects)
	}
}

// Media is proved gone only by an apply that completed or never started: a
// block that is failed, running or unknown, whatever an earlier apply
// completed, may still hold its insert.
func TestACompletedInstallNamesNoLeftoverMedia(t *testing.T) {
	request := armRequest(t, "bare metal")
	request.Target.Controller.VirtualMedia = VirtualMedia{Trust: "importCertificate", RemoveCertificate: true}
	media := mediaEffects(request)
	keys := []string{media[0].Key(), media[1].Key()}
	slices.Sort(keys)
	block := registeringBlock(t, request)
	for name, test := range map[string]struct {
		records lifecycle.RemovalRecords
		gone    bool
	}{
		"completed":                 {lifecycle.RemovalRecords{State: reconciliation.BlockDone}, true},
		"never started":             {lifecycle.RemovalRecords{State: reconciliation.BlockPending}, true},
		"failed":                    {lifecycle.RemovalRecords{State: reconciliation.BlockFailed}, false},
		"running":                   {lifecycle.RemovalRecords{State: reconciliation.BlockRunning}, false},
		"unknown":                   {lifecycle.RemovalRecords{State: reconciliation.BlockUnknown}, false},
		"failed after a completion": {lifecycle.RemovalRecords{State: reconciliation.BlockFailed, Completed: true}, false},
	} {
		t.Run(name, func(t *testing.T) {
			shape, err := New(nil).RecordedShape(block, test.records)
			if err != nil || shape.Answer != reconciliation.RecordedSkip || test.gone != slices.Equal(shape.Absent, keys) || !test.gone && len(shape.Absent) != 0 {
				t.Fatalf("the records %+v froze %+v (%v), want media gone %v", test.records, shape, diagnostics.Of(err), test.gone)
			}
			removal := shapedOf(t, request, shape.Absent)
			for _, effect := range removal.Effects {
				if (effect.Location == "machine/rhel-01/bmc" && strings.Contains(effect.Object, "Machine/rhel-01")) && (effect.Disposition.Kind == reconciliation.DispositionAbsent) != test.gone {
					t.Errorf("the removal holds %s, want media gone %v", effect.Line(), test.gone)
				}
			}
		})
	}
	pushing := armRequest(t, "vSphere")
	pushing.Target.Controller.VirtualMedia = VirtualMedia{Trust: "importCertificate", RemoveCertificate: true}
	if removal := shapedOf(t, pushing, nil); !slices.Contains(removal.Impacts, "eject-media rhel-01") || !slices.Contains(removal.Impacts, "settle-bmc-media-trust rhel-01") {
		t.Errorf("an unproved insert on a pushing arm names impacts %v", removal.Impacts)
	}
	gone := shapedOf(t, pushing, []string{mediaEffects(pushing)[0].Key(), mediaEffects(pushing)[1].Key()})
	if slices.Contains(gone.Impacts, "eject-media rhel-01") || slices.Contains(gone.Impacts, "settle-bmc-media-trust rhel-01") {
		t.Errorf("a completed apply on a pushing arm names impacts %v", gone.Impacts)
	}
}

func TestBareMetalMediaReadFollowsTheFrozenInverse(t *testing.T) {
	request := armRequest(t, "bare metal")
	execution := lifecycle.Execution{Block: registeringBlock(t, request)}
	if readsInstallerMedia(execution, request) {
		t.Fatal("the bare metal adapter would read media with no frozen inverse")
	}
	execution.Block.Inverse = &reconciliation.Inverse{Recorded: &reconciliation.Recorded{Answer: reconciliation.RecordedSkip}}
	if !readsInstallerMedia(execution, request) {
		t.Fatal("an interrupted install would skip its planned media read")
	}
	for _, effect := range mediaEffects(request) {
		execution.Block.Inverse.Recorded.Absent = append(execution.Block.Inverse.Recorded.Absent, effect.Key())
	}
	if readsInstallerMedia(execution, request) {
		t.Fatal("a completed install would read the BMC again")
	}
}

// The removal of a completed apply, which no records qualify, names no media.
func TestThePlainRemovalNamesNoMedia(t *testing.T) {
	removal, err := New(nil).Removal(context.Background(), registeringBlock(t, armRequest(t, "bare metal")))
	if err != nil {
		t.Fatal(err)
	}
	for _, effect := range removal.Effects {
		if strings.Contains(effect.Object, "installer image of Machine/") || slices.Contains(removal.Impacts, "eject-media rhel-01") {
			t.Fatalf("the plain removal names %s", effect.Line())
		}
	}
}

// The installation names what its apply leaves on the BMC and the firmware by
// design (C12-F03, C07-F06, C02-F03): the BMC-wide verification it enabled,
// the certificate authority it imported and did not remove after boot, and
// the set-only firmware an enforced profile wrote, each retained.
func TestAnInstallationNamesTheTrustAndFirmwareItLeavesSet(t *testing.T) {
	for name, test := range map[string]struct {
		media    VirtualMedia
		firmware *Firmware
		want     []string
	}{
		"verification and an imported certificate": {media: VirtualMedia{Trust: "importCertificate", EnableVerification: true},
			want: []string{"the BMC-wide virtual media certificate verification", "the artifact server's certificate authority imported into the BMC of rhel-01"}},
		"a certificate removed after boot": {media: VirtualMedia{Trust: "importCertificate", RemoveCertificate: true}},
		"verification disabled":            {media: VirtualMedia{Trust: "disableVerification"}},
		"enforced firmware": {media: VirtualMedia{Trust: "established"}, firmware: &Firmware{Mode: substrate.FirmwareModeEnforce},
			want: []string{"the firmware settings declared for rhel-01"}},
	} {
		t.Run(name, func(t *testing.T) {
			request := armRequest(t, "bare metal")
			request.Target.Controller.VirtualMedia, request.Target.Firmware = test.media, test.firmware
			var kept []string
			for _, effect := range effects(request, "", 0, false) {
				if effect.Class == reconciliation.EffectHostSetting && effect.Disposition.Kind == reconciliation.DispositionRetained && effect.Disposition.Reason == reconciliation.RetainedSetOnly {
					kept = append(kept, effect.Object)
				}
			}
			slices.Sort(kept)
			want := slices.Sorted(slices.Values(test.want))
			if !slices.Equal(kept, want) {
				t.Fatalf("the installation keeps %q set, want %q", kept, want)
			}
		})
	}
}

const deletedMachineImplementation = "machine-deleted-v1"

type deletedMachine struct{ lifecycle.Capability }

func (deletedMachine) Removal(_ context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return lifecycle.Removal{Description: "delete the Machine " + block.Object, Impacts: []string{"delete-machine " + block.Object}}, nil
}

func (deletedMachine) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}.Of(lifecycle.Realizes, block.Object), nil
}

func (deletedMachine) Coverage(reconciliation.Block) string { return reconciliation.CoverageDeleted }

func (deletedMachine) Contract() capability.Contract { return capability.Contract{} }

type installationResolver struct{ owner Capability }

func (installationResolver) Bindings() []lifecycle.CapabilityBinding {
	return []lifecycle.CapabilityBinding{{Kind: Kind, Implementation: Implementation, Family: InstallFamily},
		{Kind: string(api.Machine), Implementation: deletedMachineImplementation, Family: reconciliation.ManagedMachineFamily}}
}

func (r installationResolver) Resolve(kind, implementation string) (lifecycle.Capability, bool) {
	switch {
	case kind == Kind && implementation == Implementation:
		return r.owner, true
	case kind == string(api.Machine) && implementation == deletedMachineImplementation:
		return deletedMachine{}, true
	}
	return nil, false
}

func (installationResolver) Agree() error { return nil }

// --unregistered changes only what the guest is told, so an interrupted
// install on a pushing arm still ejects the media and settles the trust its
// removal names removed: the frozen plan carries the impact of each effect it
// takes back, with or without --unregistered.
func TestAnUnregisteredRemovalEjectsTheMediaItNamesRemoved(t *testing.T) {
	request := pinnedRequest(t, subscriptionSourceCatalog())
	request.Target.MachinePort.MediaVolume = "rhel-01-media"
	request.Target.Controller.VirtualMedia = VirtualMedia{Trust: "importCertificate", RemoveCertificate: true}
	block := registeringBlock(t, request)
	definition := block.BlockDefinition
	definition.Kind, definition.Implementation = Kind, Implementation
	definition.Description, definition.Stage, definition.Family = description(reconciliation.Apply, request), reconciliation.StageMachines, InstallFamily
	definition.Impacts, definition.Groups, definition.ContentDigest = impacts(reconciliation.Apply, request), groups(reconciliation.Apply, request), ContentDigest()
	machine := reconciliation.BlockDefinition{ID: "machine-" + request.Identity.Object, Description: "create the Machine " + request.Identity.Object, Stage: reconciliation.StageMachines,
		Impacts: []string{"create-machine " + request.Identity.Object}, Consumes: []string{}, Kind: string(api.Machine), Object: request.Identity.Object,
		Implementation: deletedMachineImplementation, ContentDigest: strings.Repeat("c", 64), Request: []byte(`{}`)}
	definition.Dependencies = []string{machine.ID}
	applied, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{machine, definition})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	failed := func(context.Context, string) (lifecycle.RemovalRecords, error) {
		return lifecycle.RemovalRecords{State: reconciliation.BlockFailed}, nil
	}
	object := request.Identity.Object
	for name, unregistered := range map[string]map[string]bool{"plain": nil, "unregistered": {object: true}} {
		preview, err := lifecycle.RecordedRemovalPreview(context.Background(), installationResolver{New(nil)}, applied, nil, unregistered, failed)
		planned, found := preview.Plan.Block(definition.ID)
		if err != nil || !found {
			t.Fatalf("%s: preview = %+v (%v)", name, preview.Plan, diagnostics.Of(err))
		}
		named := 0
		for _, effect := range planned.Inverse.Effects {
			if effect.Location != "machine/"+object+"/bmc" || !strings.Contains(effect.Object, "Machine/"+object) {
				continue
			}
			named++
			impact := "eject-media " + object
			if effect.Class == reconciliation.EffectHostSetting {
				impact = "settle-bmc-media-trust " + object
			}
			if effect.Disposition.Kind != reconciliation.DispositionRemoved || !slices.Contains(planned.Impacts, impact) {
				t.Errorf("%s: the frozen removal names %s with the impacts %v, want it removed by %q", name, effect.Line(), planned.Impacts, impact)
			}
		}
		if named != 2 {
			t.Errorf("%s: the frozen removal names %d media effects, want the media and its trust: %v", name, named, planned.Inverse.Effects)
		}
	}
}
