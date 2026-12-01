package providedupdate

import (
	"fmt"
	"slices"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

type detailed struct{ render func(string) error }

func (r detailed) Error() string                  { return r.render("").Error() }
func (r detailed) Unwrap() error                  { return r.render("") }
func (r detailed) WithDetail(detail string) error { return r.render(detail) }

const (
	detailLocked     = "locked"
	detailReleasever = "releasever"
	detailPresent    = "present"
)

var adapterCauses = []string{"tooling", "timeout", "query", "read-back", "set", "receipt"}

func latestRefusals(request Request) map[string]error {
	machine, release := "Machine/"+request.Identity.Object, request.Release
	newest := "the newest release of RHEL " + release
	plain := func(stop diagnostics.Stop, message, remedy string) error {
		return stop.Fail(fmt.Sprintf("%s: %s", machine, message), remedy)
	}
	closed := func(reason string, details map[string]func() error) error {
		return detailed{func(detail string) error {
			if render, ok := details[detail]; ok {
				return render()
			}
			message := reasonMessages(request)[reason]
			if slices.Contains(adapterCauses, detail) {
				message += " (adapter detail: " + detail + ")"
			}
			return plain(updateRefused, message, "")
		}}
	}
	messages := reasonMessages(request)
	result := make(map[string]error, len(messages))
	for reason, message := range messages {
		result[reason] = plain(updateRefused, message, "")
	}
	result["update-pin-unproved"] = closed("update-pin-unproved", map[string]func() error{
		detailLocked: func() error {
			return plain(updateRefused, "the host holds a persistent Subscription Manager release lock, which keeps it from updating to "+newest,
				"add spec.os.provided.updates.pin.subscriptionManager: {} to the Machine so Bootwright clears it, or run subscription-manager release --unset on "+request.Identity.Object+", then repeat apply")
		},
		detailReleasever: func() error {
			return plain(updateRefused, "a DNF releasever variable in /etc/dnf/vars or another configured variable directory names a minor, which keeps the host from updating to "+newest,
				"set the releasever file in each DNF variable directory on "+request.Identity.Object+" to "+release+" or remove it, which Bootwright never changes, then repeat apply")
		},
	})
	result["update-package-policy"] = closed("update-package-policy", map[string]func() error{
		detailPresent: func() error {
			return plain(updateRefused, "a Bootwright hosted DVD release policy is still installed, which holds the host to one minor and keeps it from updating to "+newest,
				"remove the bootwright_release_policy.* files from the native DNF plugin directory of "+request.Identity.Object+", which Bootwright never removes, then repeat apply")
		},
	})
	return result
}

func reasonMessages(request Request) map[string]string {
	release := request.Release
	newest := "the newest release of RHEL " + release
	return map[string]string{
		"update-release-mismatch":   "the installed system must run a RHEL " + release + " minor release, and after the update one not older than " + newest + " its update repositories offer",
		"update-release-drift":      "the resolved package transaction would move redhat-release away from " + newest + " the update repositories offer; provide repositories or a Satellite content view whose RHEL " + release + " content is consistent",
		"update-repository-missing": "a repository selected by spec.os.provided.updates.repositories is not configured on the host",
		"update-repository-drift":   "the resolved package transaction includes a package outside spec.os.provided.updates.repositories; check the host's DNF repository configuration and plugins",
		"update-package-policy":     "the host's DNF release policy could not be proved absent; check that DNF plugins are enabled and that no other plugin named bootwright_release_policy exists",
		"update-pin-unavailable":    "Subscription Manager could not clear the release lock needed to update to " + newest,
		"update-pin-unproved":       "the Subscription Manager release lock could not be proved clear for an update to " + newest + "; check subscription-manager release --show and the host's subscription service before retrying",
		"update-no-repository":      "no enabled update repository supplies packages",
		"update-foreign":            "the update receipt could not be attributed to this operation",
		"update-unavailable":        "the host could not read its enabled repositories or download the update to " + newest,
		"update-failed":             "the package update to " + newest + " did not settle",
		"update-reboot":             "the host did not prove that it rebooted after updating",
	}
}
