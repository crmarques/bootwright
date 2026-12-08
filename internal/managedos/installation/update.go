package installation

import (
	"regexp"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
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

func (u Update) toRelease() bool { return u.Policy == managedos.UpdateToRelease }

func (u Update) toLatest() bool { return u.Policy == managedos.UpdateToLatest }

func (u Update) offered(release string) string {
	if u.toLatest() {
		return "releases of " + release
	}
	return "release " + release
}

func (u Update) wording(release string) string {
	if u.toLatest() {
		return "to the newest release of " + release
	}
	if u.toRelease() {
		return "to release " + release
	}
	return "within release " + release
}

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

func releaseMismatchRefusal(contextName string, request Request, detail string) error {
	machine := "Machine/" + request.Identity.Object
	profile := "MachineInstallProfile/" + request.Identity.Profile
	release := request.ExpectedRelease
	target := "release " + release
	remedy := "make the installation source of " + profile + " serve " + target + ", or declare the served release"
	if request.Update != nil {
		if request.Update.toLatest() {
			target = "the newest release of " + release
		}
		remedy = "make the update sources of " + profile + " offer " + request.Update.offered(release) + " alone"
	}
	return machineRefusal(request, installUpdateRefused)(machine+" reports VERSION_ID "+DetailOr(detail, updateFound.MatchString)+", and its installation declares "+target,
		"run bootwright destroy --context "+contextName+", "+remedy+", and apply again")
}

func updateRefusals(contextName string, request Request) map[string]error {
	if request.Update == nil {
		return nil
	}
	machine := "Machine/" + request.Identity.Object
	profile := "MachineInstallProfile/" + request.Identity.Profile
	release := request.ExpectedRelease
	target := "release " + release
	if request.Update.toLatest() {
		target = "the newest release of " + release
	}
	refused := func(stop diagnostics.Stop) func(message, remediation string) error {
		return machineRefusal(request, stop)
	}
	again := "then run bootwright destroy --context " + contextName + " and apply again"
	fixed := func(stop diagnostics.Stop, message, remediation string) error {
		return lifecycle.DetailRefusal{Render: func(string) error { return refused(stop)(message, remediation) }}
	}
	caused := func(stop diagnostics.Stop, reason, message, remediation string) error {
		return lifecycle.DetailRefusal{Render: func(detail string) error {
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
		"update-release-mismatch": lifecycle.DetailRefusal{Render: func(detail string) error {
			return releaseMismatchRefusal(contextName, request, detail)
		}},
		"update-release-drift": lifecycle.DetailRefusal{Render: func(detail string) error {
			found, repository := driftDetail(detail)
			if request.Update.toLatest() {
				return refused(installUpdateRefused)("the update of "+machine+" would move redhat-release to "+found+" from repository "+repository+", which is not the newest release of "+release+" its update sources offer",
					"disable repository "+repository+" of "+profile+" or make it serve the releases of "+release+" its other update sources serve, "+again)
			}
			return refused(installUpdateRefused)("the update of "+machine+" would move redhat-release to "+found+" from repository "+repository+", outside release "+release,
				"pin repository "+repository+" of "+profile+" to release "+release+" or disable it, "+again)
		}},
		"update-release-unoffered": lifecycle.DetailRefusal{Render: func(detail string) error {
			return refused(installUpdateRefused)("the update sources of "+machine+" offer no redhat-release "+release+" to update from "+DetailOr(detail, updateFound.MatchString),
				"make the update sources of "+profile+" serve release "+release+", or import "+release+" media and set spec.updates.policy to withinRelease, "+again)
		}},
		"update-no-repository": fixed(installUpdateRefused, machine+" has no enabled repository to update "+target+" from",
			"enable a repository for "+profile+" or set spec.updates.policy to none, "+again),
		"update-foreign": fixed(installForeignRecord, machine+" holds an update record of another installation",
			"run bootwright destroy --context "+contextName+" and apply again"),
		"update-unavailable": caused(installServiceUnavailable, "update-unavailable", "a repository did not answer while "+machine+" updated "+request.Update.wording(release)+": ",
			"restore the route from "+machine+" to its update sources, then run bootwright apply --context "+contextName+" again"),
		"update-failed": caused(installUpdateFailed, "update-failed", "the package transaction of "+machine+" failed while it updated "+request.Update.wording(release)+": ",
			"run bootwright apply --context "+contextName+" again once the update sources of "+profile+
				" offer a consistent transaction, or run bootwright destroy --context "+contextName+" and set spec.updates.policy to none"),
	}
}
