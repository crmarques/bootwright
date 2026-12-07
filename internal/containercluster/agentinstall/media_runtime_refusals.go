package agentinstall

import (
	"path"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var mediaRefusalStops = []namedStop{
	makeNamedStop("tooling-not-installed", "cluster.media-tooling-not-installed", diagnostics.CertaintyPossible, diagnostics.CauseEnvironment,
		"the published installer did not report the cluster's frozen release",
		"apply the controller stage to install the frozen installer tooling, then repeat the apply",
		diagnostics.Exit{Kind: diagnostics.ExitRun, Verb: "apply", Args: []string{"--stage", "controller"}}, waitRepeat),
	makeNamedStop("build-source-unreachable", "cluster.media-build-source-unreachable", diagnostics.CertaintyPossible, diagnostics.CauseEnvironment,
		"the installer could not extract the release's base image and fell back to a download",
		"repair the release mirror or registry trust, then repeat the apply", waitFix, waitRepeat),
	makeNamedStop("build-refused", "cluster.media-build-refused", diagnostics.CertaintyPossible, diagnostics.CauseTarget,
		"the installer failed while building the boot image",
		"read the retained installer log before repeating the apply", waitFix, waitRepeat),
	makeNamedStop("media-held", "cluster.media-held", diagnostics.CertaintyPossible, diagnostics.CauseTarget,
		"a node may have been handed the boot image, so the work area cannot be rebuilt",
		"preview taking back the installation before rebuilding the boot media", waitRemove),
	makeNamedStop("media-foreign", "cluster.media-foreign", diagnostics.CertaintyPossible, diagnostics.CauseTarget,
		"the work area belongs to an earlier context incarnation",
		"verify the area is unused and preserve its administrator access before resolving the foreign work area", waitFix, waitRepeat),
}

func mediaRefusals(execution lifecycle.Execution, request MediaRequest, operation string) map[string]error {
	refusals := map[string]error{}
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
