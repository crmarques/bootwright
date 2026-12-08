package agentinstall

import (
	"path"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var mediaSetup = diagnostics.Exit{Kind: diagnostics.ExitRun, Verb: "apply", Args: []string{"--stage", "controller"}}

var mediaRefusalStops = []namedStop{
	{reason: "tooling-not-installed", stop: diagnostics.Stop{
		Code:      "cluster.media-tooling-not-installed",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyPossible,
		Cause:     diagnostics.CauseEnvironment,
		Meaning:   "the published installer did not report the cluster's frozen release",
		Remedy:    "apply the controller stage to install the frozen installer tooling, then repeat the apply",
		Recovery:  mediaSetup.Recovery(),
		Exits:     []diagnostics.Exit{mediaSetup, waitRepeat},
	}},
	{reason: "build-source-unreachable", stop: diagnostics.Stop{
		Code:      "cluster.media-build-source-unreachable",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyPossible,
		Cause:     diagnostics.CauseEnvironment,
		Meaning:   "the installer could not extract the release's base image and fell back to a download",
		Remedy:    "repair the release mirror or registry trust, then repeat the apply",
		Recovery:  waitFix.Recovery(),
		Exits:     []diagnostics.Exit{waitFix, waitRepeat},
	}},
	{reason: "build-refused", stop: diagnostics.Stop{
		Code:      "cluster.media-build-refused",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyPossible,
		Cause:     diagnostics.CauseTarget,
		Meaning:   "the installer failed while building the boot image",
		Remedy:    "read the retained installer log before repeating the apply",
		Recovery:  waitFix.Recovery(),
		Exits:     []diagnostics.Exit{waitFix, waitRepeat},
	}},
	{reason: "media-held", stop: diagnostics.Stop{
		Code:      "cluster.media-held",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyPossible,
		Cause:     diagnostics.CauseTarget,
		Meaning:   "a node may have been handed the boot image, so the work area cannot be rebuilt",
		Remedy:    "preview taking back the installation before rebuilding the boot media",
		Recovery:  waitRemove.Recovery(),
		Exits:     []diagnostics.Exit{waitRemove},
	}},
	{reason: "media-foreign", stop: diagnostics.Stop{
		Code:      "cluster.media-foreign",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyPossible,
		Cause:     diagnostics.CauseTarget,
		Meaning:   "the work area belongs to an earlier context incarnation",
		Remedy:    "verify the area is unused and preserve its administrator access before resolving the foreign work area",
		Recovery:  waitFix.Recovery(),
		Exits:     []diagnostics.Exit{waitFix, waitRepeat},
	}},
}

type keptUnreadable struct{ detail string }

func (k keptUnreadable) Error() string {
	return "the kept administrator access cannot be read whole: " + k.detail
}

func mediaRefusals(execution lifecycle.Execution, request MediaRequest, operation string) map[string]error {
	refusals := map[string]error{}
	if operation != "apply" {
		refusals["keep-unreadable"] = lifecycle.DetailRefusal{Render: func(detail string) error { return keptUnreadable{detail: detail} }}
	}
	for _, refusal := range mediaRefusalStops {
		if operation != "apply" && refusal.reason != "media-foreign" {
			continue
		}
		refusals[refusal.reason] = lifecycle.DetailRefusal{Render: func(detail string) error {
			message, remedy := mediaRefusalDiagnostic(execution, request, operation, refusal, detail)
			failure := refusal.stop.Fail(message, remedy).(*diagnostics.Failure)
			failure.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.OpenShiftCluster), Name: request.Identity.Cluster}
			return failure
		}}
	}
	return refusals
}

func mediaRefusalDiagnostic(execution lifecycle.Execution, request MediaRequest, operation string, refusal namedStop, detail string) (string, string) {
	message := "OpenShiftCluster/" + request.Identity.Cluster + ": " + refusal.stop.Meaning
	repeat := execution.Continuation
	if repeat == "" {
		repeat = execution.ContextCommand("apply")
	}
	log := path.Join(request.WorkRoot, ".openshift_install.log")
	switch refusal.reason {
	case "tooling-not-installed":
		return message + " " + request.Release.Version, "run " + execution.ContextCommand("apply", "--stage", "controller") + " to install the frozen installer tooling, then run " + repeat
	case "build-source-unreachable":
		return message, "read " + log + " for the failed release read, repair registry trust or mirror content, then run " + repeat
	case "build-refused":
		return message, "read " + log + " before running " + repeat + ", which rebuilds the work area"
	case "media-held":
		causes := map[string]string{"image-absent": "the published image is missing", "receipt-absent": "the build receipt is missing",
			"inputs-changed": "the frozen inputs changed", "release-changed": "the frozen installer release changed"}
		for _, reason := range strings.Split(detail, ":") {
			if clause := causes[reason]; clause != "" {
				message += ". " + clause
			}
		}
		return message, "preserve the work area and review " + execution.ContextCommand("destroy", "--dry-run") +
			" before taking back the installation and rebuilding the media. The preview covers the entire context"
	case "media-foreign":
		remedy := "verify nothing still uses " + request.WorkRoot + " and preserve any kept administrator access before removing the foreign work area"
		if operation == "apply" {
			return message, remedy + ", then run " + repeat
		}
		return message, remedy + ". Run " + execution.ContextCommand("status") + " to find the removal to repeat"
	}
	return message, refusal.stop.Remedy
}
