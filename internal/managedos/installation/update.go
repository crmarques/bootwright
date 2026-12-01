package installation

import (
	"regexp"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos"
)

const (
	UpdateRecordPath    = "/etc/bootwright/update.json"
	ReleaseVariablePath = "/etc/dnf/vars/releasever"
)

const (
	updateNone     = "none"
	updateAbsent   = "absent"
	updatePending  = "pending"
	updateUpgraded = "upgraded"
	updateComplete = "complete"
	updateForeign  = "foreign"
)

const (
	pinRelease     = "release"
	pinContentView = "contentView"
	pinVariable    = "variable"
	pinMajor       = "major"
)

var (
	updateRelease = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	updateMajor   = regexp.MustCompile(`^[1-9][0-9]*$`)
	updateKernel  = regexp.MustCompile(`^[A-Za-z0-9._+~-]{1,128}$`)
	updateFound   = regexp.MustCompile(`^[A-Za-z0-9._+~-]{1,64}$`)
	updateCause   = map[string][]string{
		"update-unavailable": {"metadata", "download", "timeout"},
		"update-failed":      {"resolution", "transaction", "timeout", "history", "tooling"},
	}
)

func updateFor(profile api.Object) (*Update, error) {
	if !managedos.UpdatesAtInstallation(profile) {
		return nil, nil
	}
	update := Update{Policy: managedos.UpdatePolicy(profile), Release: profile.Spec().Get("os", "version").Text()}
	if update.toLatest() {
		if !updateMajor.MatchString(update.Release) {
			return nil, installUnsupported.Fail(profile.Identity()+" updates "+update.wording()+
				", which is not a <major> such as 9",
				"set spec.os.version on "+profile.Identity()+" to the major alone, or set spec.updates.policy to none on "+profile.Identity())
		}
		return &update, nil
	}
	if !updateRelease.MatchString(update.Release) {
		return nil, installUnsupported.Fail(profile.Identity()+" updates "+update.wording()+
			", which is not a <major>.<minor> release such as 9.8",
			"set spec.os.version on "+profile.Identity()+" to the exact release, or set spec.updates.policy to none on "+profile.Identity())
	}
	return &update, nil
}

func (u Update) toRelease() bool { return u.Policy == managedos.UpdateToRelease }

func (u Update) toLatest() bool { return u.Policy == managedos.UpdateToLatest }

func (u Update) offered() string {
	if u.toLatest() {
		return "releases of " + u.Release
	}
	return "release " + u.Release
}

func (u Update) wording() string {
	if u.toLatest() {
		return "to the newest release of " + u.Release
	}
	if u.toRelease() {
		return "to release " + u.Release
	}
	return "within release " + u.Release
}

// DetailRefusal is completed by the worker's detail; without one the value reads unknown.
type DetailRefusal struct {
	Render func(detail string) error
}

func (r DetailRefusal) Error() string                  { return r.Render("").Error() }
func (r DetailRefusal) Unwrap() error                  { return r.Render("") }
func (r DetailRefusal) WithDetail(detail string) error { return r.Render(detail) }

func DetailOr(detail string, valid func(string) bool) string {
	if valid(detail) {
		return detail
	}
	return "unknown"
}

func driftDetail(detail string) (found, repository string) {
	found, repository, ok := strings.Cut(detail, "@")
	if !ok || !updateFound.MatchString(found) || !managedos.RepositoryID(repository) {
		return "unknown", "unknown"
	}
	return found, repository
}

func updateRefusals(contextName string, request Request) map[string]error {
	if request.Update == nil {
		return nil
	}
	machine := "Machine/" + request.Identity.Object
	profile := "MachineInstallProfile/" + request.Identity.Profile
	release := request.Update.Release
	target := "release " + release
	if request.Update.toLatest() {
		target = "the newest release of " + release
	}
	refused := func(stop diagnostics.Stop) func(message, remediation string) error {
		return machineRefusal(request, stop)
	}
	again := "then run bootwright destroy --context " + contextName + " and apply again"
	fixed := func(stop diagnostics.Stop, message, remediation string) error {
		return DetailRefusal{Render: func(string) error { return refused(stop)(message, remediation) }}
	}
	caused := func(stop diagnostics.Stop, reason, message, remediation string) error {
		return DetailRefusal{Render: func(detail string) error {
			cause := DetailOr(detail, func(value string) bool {
				for _, known := range updateCause[reason] {
					if value == known {
						return true
					}
				}
				return false
			})
			return refused(stop)(message+cause, remediation)
		}}
	}
	return map[string]error{
		"update-release-unavailable": fixed(installUpdateRefused, "the subscription service offers no "+target+" to "+machine,
			"set spec.os.version on "+profile+" to a release the subscription service offers, or set spec.updates.policy to none, "+again),
		"update-release-mismatch": DetailRefusal{Render: func(detail string) error {
			return refused(installUpdateRefused)(machine+" reports VERSION_ID "+DetailOr(detail, updateFound.MatchString)+", and its installation declares "+target,
				"run bootwright destroy --context "+contextName+", make the update sources of "+profile+" offer "+request.Update.offered()+" alone, and apply again")
		}},
		"update-release-drift": DetailRefusal{Render: func(detail string) error {
			found, repository := driftDetail(detail)
			if request.Update.toLatest() {
				return refused(installUpdateRefused)("the update of "+machine+" would move redhat-release to "+found+" from repository "+repository+", which is not the newest release of "+release+" its update sources offer",
					"disable repository "+repository+" of "+profile+" or make it serve the releases of "+release+" its other update sources serve, "+again)
			}
			return refused(installUpdateRefused)("the update of "+machine+" would move redhat-release to "+found+" from repository "+repository+", outside release "+release,
				"pin repository "+repository+" of "+profile+" to release "+release+" or disable it, "+again)
		}},
		"update-release-unoffered": DetailRefusal{Render: func(detail string) error {
			return refused(installUpdateRefused)("the update sources of "+machine+" offer no redhat-release "+release+" to update from "+DetailOr(detail, updateFound.MatchString),
				"make the update sources of "+profile+" serve release "+release+", or import "+release+" media and set spec.updates.policy to withinRelease, "+again)
		}},
		"update-no-repository": fixed(installUpdateRefused, machine+" has no enabled repository to update "+target+" from",
			"enable a repository for "+profile+" or set spec.updates.policy to none, "+again),
		"update-foreign": fixed(installForeignRecord, machine+" holds an update record of another installation",
			"run bootwright destroy --context "+contextName+" and apply again"),
		"update-unavailable": caused(installServiceUnavailable, "update-unavailable", "a repository did not answer while "+machine+" updated "+request.Update.wording()+": ",
			"restore the route from "+machine+" to its update sources, then run bootwright apply --context "+contextName+" again"),
		"update-failed": caused(installUpdateFailed, "update-failed", "the package transaction of "+machine+" failed while it updated "+request.Update.wording()+": ",
			"run bootwright apply --context "+contextName+" again once the update sources of "+profile+
				" offer a consistent transaction, or run bootwright destroy --context "+contextName+" and set spec.updates.policy to none"),
	}
}
