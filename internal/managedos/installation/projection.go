package installation

import (
	"encoding/json"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	profileRefField    = "spec.os.install.profileRef"
	networkRefField    = "spec.network.configRef"
	releaseFamily      = "rhel"
	maxDifferenceNotes = 8
	maxDifferenceNote  = 200
)

func (Capability) FieldCoverage() []lifecycle.FieldCoverage {
	machine := lifecycle.AuthoredFieldCoverage(api.Machine, lifecycle.FieldCoverage{
		Kind: api.Machine, Path: "spec.network.addresses[].address", Class: lifecycle.CoverageProved,
		Check: installEvidenceInvalid.Code, SelectedBy: "spec.network.installAddressRef",
		Reason: "the pinned guest answers at the frozen install IP",
	})
	profile := lifecycle.AuthoredFieldCoverage(api.MachineInstallProfile, lifecycle.FieldCoverage{
		Kind: api.MachineInstallProfile, Path: "spec.os.version", Class: lifecycle.CoverageObserved,
	})
	return append(profile, machine...)
}

func (Capability) Project(applied api.Catalog, block reconciliation.Block, evidence json.RawMessage, _ json.RawMessage) ([]lifecycle.Projection, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	observed, err := decodeEvidence(evidence, block.RequestDigest)
	if err != nil {
		return nil, err
	}
	if !request.declaredDifferences(observed.NetworkDifferences) {
		return nil, installEvidenceInvalid.Fail("the installation evidence names a network object its request does not declare", "")
	}
	name := request.Identity.Object
	machine, found := applied.Machine(name)
	if !found {
		return nil, nil
	}
	var projections []lifecycle.Projection
	if profile := machine.InstallProfileRef; profile != "" && observed.OS != (OSEvidence{}) {
		projections = append(projections, lifecycle.Projection{
			Kind: api.MachineInstallProfile, Name: profile,
			Observed: releaseFragment(observed.OS, request.Update), Notes: releaseNotes(name, observed.OS, request.Update),
			Holder: &lifecycle.ProjectionHolder{Kind: api.Machine, Name: name, Field: profileRefField},
		})
	}
	return append(projections, networkProjection(machine, observed.NetworkDifferences)...), nil
}

func networkProjection(machine api.MachineView, differences []NetworkDifference) []lifecycle.Projection {
	if len(differences) == 0 {
		return nil
	}
	name := machine.Object.Name()
	projection := lifecycle.Projection{Kind: api.Machine, Name: name, Observed: api.MapValue(), Notes: differenceNotes(name, differences)}
	if ref := machine.Object.Spec().Get("network", "configRef").Text(); ref != "" {
		projection.Kind, projection.Name = api.NetworkConfig, ref
		projection.Holder = &lifecycle.ProjectionHolder{Kind: api.Machine, Name: name, Field: networkRefField}
	}
	return []lifecycle.Projection{projection}
}

func differenceNotes(machine string, differences []NetworkDifference) []string {
	shown := differences[:min(len(differences), maxDifferenceNotes-1)]
	if len(differences) <= maxDifferenceNotes {
		shown = differences
	}
	var notes []string
	for _, difference := range shown {
		notes = append(notes, fittedNote(machine, difference))
	}
	if len(shown) < len(differences) {
		notes = append(notes, machine+": "+strconv.Itoa(len(differences)-len(shown))+" more network differences")
	}
	return notes
}

func fittedNote(machine string, difference NetworkDifference) string {
	if note := machine + ": " + difference.statement(); len(note) <= maxDifferenceNote {
		return note
	}
	short := difference
	short.Observed, short.Declared = withheldInNote(difference.Observed), withheldInNote(difference.Declared)
	if note := machine + ": " + short.statement(); len(note) <= maxDifferenceNote {
		return note
	}
	return machine + ": network " + string(difference.Attribute) + " differs from its declaration"
}

func withheldInNote(value NetworkValueText) NetworkValueText {
	if value.Withheld() || value.Empty() {
		return value
	}
	return NewNetworkValue("<withheld: " + strconv.Itoa(len(value.Render())) + " bytes>")
}

func releaseFragment(system OSEvidence, update *Update) api.Value {
	if !updateRelease.MatchString(string(system.VersionID)) {
		return api.MapValue()
	}
	version := string(system.VersionID)
	if update != nil && update.toLatest() {
		version, _, _ = strings.Cut(version, ".")
	}
	return api.MapValue(api.FieldValue{Name: "os", Value: api.MapValue(
		api.FieldValue{Name: "version", Value: api.StringValue(version)},
	)})
}

func releaseNotes(machine string, system OSEvidence, update *Update) []string {
	var notes []string
	if system.Kernel != "" {
		notes = append(notes, machine+": kernel "+string(system.Kernel))
	}
	if system.ID != releaseFamily {
		notes = append(notes, machine+": /etc/os-release ID "+named(string(system.ID))+" is not "+releaseFamily)
	}
	if !updateRelease.MatchString(string(system.VersionID)) {
		notes = append(notes, machine+": /etc/os-release VERSION_ID "+named(string(system.VersionID))+" is not <major>.<minor>")
	} else if update != nil && update.toLatest() {
		notes = append(notes, machine+": runs RHEL "+string(system.VersionID))
	}
	return notes
}

func named(value string) string {
	if value == "" {
		return "none"
	}
	return value
}
