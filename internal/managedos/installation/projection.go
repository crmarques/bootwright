package installation

import (
	"encoding/json"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	profileRefField = "spec.os.install.profileRef"
	releaseFamily   = "rhel"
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
	name := request.Identity.Object
	machine, found := applied.Machine(name)
	if !found {
		return nil, nil
	}
	profile := machine.InstallProfileRef
	if profile == "" || observed.OS == (OSEvidence{}) {
		return nil, nil
	}
	return []lifecycle.Projection{{
		Kind: api.MachineInstallProfile, Name: profile,
		Observed: releaseFragment(observed.OS, request.Update), Notes: releaseNotes(name, observed.OS, request.Update),
		Holder: &lifecycle.ProjectionHolder{Kind: api.Machine, Name: name, Field: profileRefField},
	}}, nil
}

func releaseFragment(system OSEvidence, update *Update) api.Value {
	if !updateRelease.MatchString(system.VersionID) {
		return api.MapValue()
	}
	version := system.VersionID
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
		notes = append(notes, machine+": kernel "+system.Kernel)
	}
	if system.ID != releaseFamily {
		notes = append(notes, machine+": /etc/os-release ID "+named(system.ID)+" is not "+releaseFamily)
	}
	if !updateRelease.MatchString(system.VersionID) {
		notes = append(notes, machine+": /etc/os-release VERSION_ID "+named(system.VersionID)+" is not <major>.<minor>")
	} else if update != nil && update.toLatest() {
		notes = append(notes, machine+": runs RHEL "+system.VersionID)
	}
	return notes
}

func named(value string) string {
	if value == "" {
		return "none"
	}
	return value
}
