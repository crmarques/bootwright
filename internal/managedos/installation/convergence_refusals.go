package installation

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var (
	convergenceRepeat   = diagnostics.Exit{Kind: diagnostics.ExitRepeat}
	convergenceFix      = diagnostics.Exit{Kind: diagnostics.ExitFixTarget}
	convergenceTakeBack = diagnostics.Exit{Kind: diagnostics.ExitStagedDestroy, Args: []string{"--from-stage", "machines"}}
	convergenceSetup    = diagnostics.Exit{Kind: diagnostics.ExitRun, Verb: "apply", Args: []string{"--stage", "controller"}}
)

const (
	repeatConvergence = "repeat the apply so it reads the installed Machine again"
	takeBackNetwork   = "preview the Machines stage of destroy before taking it back, correct the network declaration, then apply again"
	restoreRoute      = "restore the pinned route from the publishing host or use the Machine console, then repeat the apply"
)

var convergenceStopNetworkUnreadable = diagnostics.Stop{
	Code:      "install.network-unreadable",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyUnproved,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceRepeat.Recovery(),
	Meaning:   "the installed Machine did not report a readable network convergence state",
	Remedy:    repeatConvergence,
	Exits:     []diagnostics.Exit{convergenceRepeat},
}

var convergenceStopNetworkNotApplicable = diagnostics.Stop{
	Code:      "install.network-not-applicable",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseInput,
	Recovery:  convergenceTakeBack.Recovery(),
	Meaning:   "the installed Machine has no nmstatectl and cannot apply its declared network",
	Remedy:    "preview the Machines stage of destroy before taking it back, correct the install source so it carries nmstate, then apply again",
	Exits:     []diagnostics.Exit{convergenceTakeBack, convergenceRepeat},
}

var convergenceStopNetworkStillRunning = diagnostics.Stop{
	Code:      "install.network-still-running",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceRepeat.Recovery(),
	Meaning:   "the network change was still running when its wait budget ended",
	Remedy:    repeatConvergence,
	Exits:     []diagnostics.Exit{convergenceRepeat, convergenceTakeBack},
}

var convergenceStopNetworkRollbackRefused = diagnostics.Stop{
	Code:      "install.network-rollback-refused",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceRepeat.Recovery(),
	Meaning:   "NetworkManager refused to roll back an uncommitted network checkpoint",
	Remedy:    repeatConvergence,
	Exits:     []diagnostics.Exit{convergenceRepeat, convergenceTakeBack},
}

var convergenceStopNetworkRefused = diagnostics.Stop{
	Code:      "install.network-refused",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceRepeat.Recovery(),
	Meaning:   "the Machine did not take, start or complete its declared network change",
	Remedy:    repeatConvergence,
	Exits:     []diagnostics.Exit{convergenceRepeat, convergenceTakeBack},
}

var convergenceStopNetworkUncommitted = diagnostics.Stop{
	Code:      "install.network-uncommitted",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceRepeat.Recovery(),
	Meaning:   "the network change still held an uncommitted checkpoint when the connection returned",
	Remedy:    repeatConvergence,
	Exits:     []diagnostics.Exit{convergenceRepeat, convergenceTakeBack},
}

var convergenceStopNetworkCutOff = diagnostics.Stop{
	Code:      "install.network-cut-off",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseInput,
	Recovery:  convergenceTakeBack.Recovery(),
	Meaning:   "the publishing host lost its connection during the network change or the Machine's checkpoint expired before commit",
	Remedy:    takeBackNetwork,
	Exits:     []diagnostics.Exit{convergenceTakeBack, convergenceRepeat},
}

var convergenceStopNetworkNoCheckpoint = diagnostics.Stop{
	Code:      "install.network-no-checkpoint",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceRepeat.Recovery(),
	Meaning:   "nmstatectl did not report a checkpoint the controller could commit",
	Remedy:    repeatConvergence,
	Exits:     []diagnostics.Exit{convergenceRepeat, convergenceTakeBack},
}

var convergenceStopNetworkUnanswered = diagnostics.Stop{
	Code:      "install.network-unanswered",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyUnproved,
	Cause:     diagnostics.CauseEnvironment,
	Recovery:  convergenceFix.Recovery(),
	Meaning:   "the publishing host could not read the installed Machine after a network change or restart",
	Remedy:    restoreRoute,
	Exits:     []diagnostics.Exit{convergenceFix, convergenceRepeat},
}

var convergenceStopNetworkCommitRefused = diagnostics.Stop{
	Code:      "install.network-commit-refused",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceRepeat.Recovery(),
	Meaning:   "NetworkManager did not confirm the commit of the declared network",
	Remedy:    repeatConvergence,
	Exits:     []diagnostics.Exit{convergenceRepeat},
}

var convergenceStopNetworkMarkerRefused = diagnostics.Stop{
	Code:      "install.network-marker-refused",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceRepeat.Recovery(),
	Meaning:   "the publishing host could not record the committed network on the installed Machine",
	Remedy:    repeatConvergence,
	Exits:     []diagnostics.Exit{convergenceRepeat},
}

var convergenceStopNetworkDiffers = diagnostics.Stop{
	Code:      "install.network-differs",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseInput,
	Recovery:  convergenceTakeBack.Recovery(),
	Meaning:   "the installed network differs from its declaration after restarting",
	Remedy:    takeBackNetwork,
	Exits:     []diagnostics.Exit{convergenceTakeBack, convergenceRepeat},
}

var convergenceStopNetworkDrifted = diagnostics.Stop{
	Code:      "install.network-drifted",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceFix.Recovery(),
	Meaning:   "the running network differs from the declaration an earlier attempt proved",
	Remedy:    "restore the committed network and repeat the apply",
	Exits:     []diagnostics.Exit{convergenceFix, convergenceTakeBack},
}

var convergenceStopRestartUnanswered = diagnostics.Stop{
	Code:      "install.restart-unanswered",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyUnproved,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceFix.Recovery(),
	Meaning:   "the installed Machine or its management controller did not confirm a step of the restart",
	Remedy:    "verify the Machine's power and pinned route, then repeat the apply",
	Exits:     []diagnostics.Exit{convergenceFix, convergenceRepeat},
}

var convergenceStopRestartUnproved = diagnostics.Stop{
	Code:      "install.restart-unproved",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyUnproved,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceFix.Recovery(),
	Meaning:   "the installed Machine did not prove the power or boot identity the restart needs",
	Remedy:    "verify the installed disk and the Machine's power at its management controller, then repeat the apply",
	Exits:     []diagnostics.Exit{convergenceFix, convergenceRepeat},
}

var convergenceStopUpdateBootUnread = diagnostics.Stop{
	Code:      "install.update-boot-unread",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyUnproved,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceFix.Recovery(),
	Meaning:   "the publishing host could not read the Machine's boot identity before restarting for its update",
	Remedy:    restoreRoute,
	Exits:     []diagnostics.Exit{convergenceFix, convergenceRepeat},
}

var convergenceStopUpdateRestartUnanswered = diagnostics.Stop{
	Code:      "install.update-restart-unanswered",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyUnproved,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceFix.Recovery(),
	Meaning:   "the updated Machine did not answer after the restart",
	Remedy:    restoreRoute,
	Exits:     []diagnostics.Exit{convergenceFix, convergenceRepeat},
}

var convergenceStopToolingNotInstalled = diagnostics.Stop{
	Code:      "install.tooling-not-installed",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseEnvironment,
	Recovery:  convergenceSetup.Recovery(),
	Meaning:   "the publishing host lacks tools that build the installer image or package tree",
	Remedy:    "apply the controller stage of this context to provide the tooling, then repeat the apply",
	Exits:     []diagnostics.Exit{convergenceSetup, convergenceRepeat},
}

var convergenceStopMarkerAbsent = diagnostics.Stop{
	Code:      "install.marker-absent",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyUnproved,
	Cause:     diagnostics.CauseTarget,
	Recovery:  convergenceFix.Recovery(),
	Meaning:   "the installed Machine did not prove the marker and identity required by the frozen installation",
	Remedy:    "verify the installed disk and pinned identity, then repeat the apply",
	Exits:     []diagnostics.Exit{convergenceFix, convergenceRepeat},
}

var convergenceStops = []diagnostics.Stop{
	convergenceStopNetworkUnreadable,
	convergenceStopNetworkNotApplicable,
	convergenceStopNetworkStillRunning,
	convergenceStopNetworkRollbackRefused,
	convergenceStopNetworkRefused,
	convergenceStopNetworkUncommitted,
	convergenceStopNetworkCutOff,
	convergenceStopNetworkNoCheckpoint,
	convergenceStopNetworkUnanswered,
	convergenceStopNetworkCommitRefused,
	convergenceStopNetworkMarkerRefused,
	convergenceStopNetworkDiffers,
	convergenceStopNetworkDrifted,
	convergenceStopRestartUnanswered,
	convergenceStopRestartUnproved,
	convergenceStopUpdateBootUnread,
	convergenceStopUpdateRestartUnanswered,
	convergenceStopToolingNotInstalled,
	convergenceStopMarkerAbsent,
}

func convergenceRefusals(execution lifecycle.Execution, request Request) map[string]error {
	refusals := make(map[string]error, len(convergenceStops))
	for _, stop := range convergenceStops {
		reason := strings.TrimPrefix(stop.Code, "install.")
		refusals[reason] = lifecycle.DetailRefusal{Render: func(detail string) error {
			resolved := stop
			if reason == "network-refused" && (detail == "write" || detail == "start") ||
				reason == "network-still-running" && detail == "before-change" {
				resolved.Exits = resolved.Exits[:1]
			}
			message := convergenceMessage(reason, detail, resolved.Meaning, request)
			return machineRefusal(request, resolved)(message, convergenceRemedy(reason, detail, resolved, execution, request))
		}}
	}
	return refusals
}

func convergenceMessage(reason, detail, meaning string, request Request) string {
	message := "Machine/" + request.Identity.Object + ": "
	switch reason {
	case "network-unreadable":
		switch detail {
		case "before-change":
			return message + "the pinned connection did not complete the network state read"
		case "after-change":
			return message + "the network state after the change could not be read"
		case "running-read":
			return message + "the running network could not be read for comparison"
		}
	case "network-still-running":
		wait := request.Budgets.NetworkApply.duration()
		if detail == "after-reconnect" {
			wait += request.Budgets.NetworkReconnect.duration()
		}
		return fmt.Sprintf("%sthe network change was still running after %d seconds", message, int64(wait/time.Second))
	case "network-refused":
		switch detail {
		case "write":
			return message + "the declared network could not be written"
		case "start":
			return message + "the declared network change did not start"
		case "apply":
			return message + "NetworkManager refused the declared network"
		}
	case "network-unanswered":
		wait := request.Budgets.Reboot.duration()
		if detail == "after-change" {
			wait = request.Budgets.NetworkReconnect.duration() + time.Duration(request.Network.CheckpointSeconds+30)*time.Second
		}
		return fmt.Sprintf("%sthe pinned connection at %s did not answer within %d seconds", message, request.Address, int64(wait/time.Second))
	case "network-differs", "network-drifted":
		if count, err := strconv.ParseUint(detail, 10, 32); err == nil && count != 0 {
			if count == 1 {
				return message + meaning + ". The comparison found one difference"
			}
			return fmt.Sprintf("%s%s. The comparison found %d differences", message, meaning, count)
		}
	case "restart-unanswered":
		switch detail {
		case "request-off":
			return message + "the guest did not accept the request to power off"
		case "wait-off":
			return message + "the management controller did not confirm power Off within the restart budget"
		case "wait-ssh":
			return fmt.Sprintf("%sthe restarted Machine did not answer at %s on its pinned key within %d seconds",
				message, request.Address, int64(request.Budgets.Reboot.duration()/time.Second))
		}
	case "restart-unproved":
		switch detail {
		case "same-boot":
			return message + "the installed disk reports the same boot identity as before power off"
		case "proved-power":
			return message + "the management controller did not prove the previously installed Machine was off, so no boot was sent"
		}
	case "update-restart-unanswered":
		reboot := request.Budgets.Reboot
		reboot.Attempts = max(reboot.Attempts-max(reboot.Attempts/4, 1), 1)
		return fmt.Sprintf("%sthe updated Machine did not answer at %s on its pinned key within %d seconds of the restart",
			message, request.Address, int64(reboot.duration()/time.Second))
	case "tooling-not-installed":
		if slices.Contains([]string{"mkksiso", "unshare", "xorriso"}, detail) {
			return message + "/usr/bin/" + detail + " is missing on Machine/" + request.Placement.Machine + ", the publishing host"
		}
	case "marker-absent":
		switch detail {
		case "installed":
			return message + "the guest did not prove this installation's marker, so network convergence did not begin"
		case "registration":
			return message + "the guest did not prove this installation's marker, so registration did not begin"
		case "update":
			return message + "the guest did not prove this installation's marker, so the update did not begin"
		case "updated":
			return message + "the updated guest did not prove its installation marker and pinned host key after restarting"
		case "booted":
			return message + "the installed disk booted without proving the marker of the earlier installation"
		}
	}
	return message + meaning
}

func convergenceRemedy(reason, detail string, stop diagnostics.Stop, execution lifecycle.Execution, request Request) string {
	repeat := execution.Continuation
	if repeat == "" {
		repeat = execution.ContextCommand("apply")
	}
	retry := "run " + repeat
	publishingHost := "Machine/" + request.Placement.Machine
	switch reason {
	case "tooling-not-installed":
		return "run " + execution.ContextCommand("apply", "--stage", "controller") + " to supply the publishing tools, then " + retry
	case "network-not-applicable":
		return convergenceRemoval(execution, request, "correct the installation source so it carries nmstate")
	case "network-cut-off":
		return convergenceRemoval(execution, request, "correct the network declaration so "+request.Address+" stays reachable from "+publishingHost)
	case "network-differs":
		return convergenceRemoval(execution, request, "correct the network declaration so it holds across a restart")
	case "network-drifted":
		return "restore the committed network for Machine/" + request.Identity.Object + " by rebooting it if the change was only at runtime, or by running nmstatectl apply " +
			request.Network.DocumentPath + " as root if the change was saved in NetworkManager, then " + retry +
			". If the declaration fails across a restart, " + convergenceRemoval(execution, request, "correct the network declaration")
	case "network-unanswered", "update-boot-unread", "update-restart-unanswered":
		return "restore its pinned route from " + publishingHost + " or use the Machine console, then " + retry
	case "restart-unanswered", "restart-unproved":
		if detail == "proved-power" || detail == "wait-off" || detail == "request-off" {
			return "verify the Machine's power at its management controller and make sure its installed system can power off, then " + retry
		}
		return "check the installed disk and its pinned route from " + publishingHost + ", then " + retry
	case "marker-absent":
		return "verify that the intended installed disk booted and that the guest answers through its pinned identity, then " + retry
	}
	if slices.ContainsFunc(stop.Exits, func(exit diagnostics.Exit) bool { return exit.Kind == diagnostics.ExitStagedDestroy }) {
		return retry + ". If it fails the same way, " + convergenceRemoval(execution, request, "correct the network declaration")
	}
	return retry
}

func convergenceRemoval(execution lifecycle.Execution, request Request, correction string) string {
	stage := []string{"--from-stage", "machines"}
	preview := execution.ContextCommand("destroy", append(slices.Clone(stage), "--dry-run")...)
	remove := execution.ContextCommand("destroy", stage...)
	applyPreview := execution.ContextCommand("apply", "--dry-run")
	apply := execution.ContextCommand("apply")
	authorization := "data-loss=" + lifecycle.DigestPlaceholder
	machine := "Machine/" + request.Identity.Object
	impact := " The removal deletes " + machine + "'s virtual disks."
	if !request.Target.Physical || request.EraseOnRemoval {
		remove = execution.ContextCommand("destroy", append(slices.Clone(stage), "--authorize", authorization)...)
	}
	if request.Target.Physical {
		apply = execution.ContextCommand("apply", "--authorize", authorization)
		if request.EraseOnRemoval {
			impact = " The removal overwrites the declared disks of " + machine + "."
		} else {
			impact = " The retaining removal keeps " + machine + "'s installed system. After removal, power it off using its management controller before reinstalling."
		}
	}
	return "first run " + preview + " and review its effects. This stage takes back every Machine in the context and everything built on them. " +
		"If that scope is intended, satisfy the power prerequisites in the preview, then run " + remove + " with the authorizations required by that preview." + impact +
		" Then " + correction + ", import the corrected input, and review " + applyPreview + " before you run " + apply +
		" with the authorizations required by the new apply preview"
}
