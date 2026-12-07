package agentinstall

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type namedStop struct {
	reason string
	stop   diagnostics.Stop
}

var (
	waitRepeat = diagnostics.Exit{Kind: diagnostics.ExitRepeat}
	waitFix    = diagnostics.Exit{Kind: diagnostics.ExitFixTarget}
	waitRemove = diagnostics.Exit{Kind: diagnostics.ExitDestroy}
)

var installWaitRefusals = []namedStop{
	{reason: "wait-host-error", stop: diagnostics.Stop{
		Code:      "cluster.install-host-error",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyPossible,
		Cause:     diagnostics.CauseTarget,
		Recovery:  waitFix.Recovery(),
		Meaning:   "the assisted service moved a declared node into error and stopped the installation",
		Remedy:    "repair the node and preview taking back the failed installation before a fresh apply",
		Exits:     []diagnostics.Exit{waitFix, waitRemove},
	}},
	{reason: "wait-budget-spent", stop: diagnostics.Stop{
		Code:      "cluster.install-budget-spent",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyUnproved,
		Cause:     diagnostics.CauseEnvironment,
		Recovery:  waitRepeat.Recovery(),
		Meaning:   "the Bootwright wait budget expired while the installer was still watching",
		Remedy:    "repeat the apply to resume watching under a fresh budget",
		Exits:     []diagnostics.Exit{waitRepeat},
	}},
	{reason: "wait-timeout", stop: diagnostics.Stop{
		Code:      "cluster.install-timeout",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyUnproved,
		Cause:     diagnostics.CauseEnvironment,
		Recovery:  waitRepeat.Recovery(),
		Meaning:   "the installer exhausted its own deadline before Bootwright could start another wait",
		Remedy:    "repeat the apply to resume watching the installation",
		Exits:     []diagnostics.Exit{waitRepeat},
	}},
	{reason: "wait-stalled", stop: diagnostics.Stop{
		Code:      "cluster.install-stalled",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyPossible,
		Cause:     diagnostics.CauseTarget,
		Recovery:  waitFix.Recovery(),
		Meaning:   "the installer reported a stall while preparing the installation",
		Remedy:    "inspect the declared nodes and correct the boot or registration failure before repeating the apply",
		Exits:     []diagnostics.Exit{waitFix, waitRepeat},
	}},
	{reason: "wait-unclassified", stop: diagnostics.Stop{
		Code:      "cluster.install-unclassified",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyUnproved,
		Cause:     diagnostics.CauseTarget,
		Recovery:  waitFix.Recovery(),
		Meaning:   "the installer stopped the wait with an unclassified outcome",
		Remedy:    "read the installer log before repeating the apply",
		Exits:     []diagnostics.Exit{waitFix, waitRepeat},
	}},
	{reason: "wait-restore-refused", stop: diagnostics.Stop{
		Code:      "cluster.install-restore-refused",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyPossible,
		Cause:     diagnostics.CauseRecords,
		Recovery:  waitRemove.Recovery(),
		Meaning:   "the work area holds no usable administrator kubeconfig naming the frozen installation",
		Remedy:    "preview taking back the failed installation before rebuilding its boot media",
		Exits:     []diagnostics.Exit{waitRemove},
	}},
	{reason: "media-release-unproved", stop: diagnostics.Stop{
		Code:      "cluster.install-media-release-unproved",
		Level:     diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyUnproved,
		Cause:     diagnostics.CauseTarget,
		Recovery:  waitFix.Recovery(),
		Meaning:   "the cluster did not prove all declared nodes completed installation before media release",
		Remedy:    "inspect the cluster before repeating the apply, using a removal preview if completion of the rendezvous node's installation is unproved",
		Exits:     []diagnostics.Exit{waitFix, waitRepeat},
	}},
}

func waitRefusals(execution lifecycle.Execution, request InstallRequest) map[string]error {
	refusals := make(map[string]error, len(installWaitRefusals))
	for _, refusal := range installWaitRefusals {
		refusals[refusal.reason] = lifecycle.DetailRefusal{Render: func(detail string) error {
			stop := refusal.stop
			message, remedy := installerWaitDiagnostic(execution, request, refusal, detail)
			if refusal.reason == "media-release-unproved" && mediaReleaseState(detail) == "rendezvous" {
				stop.Exits = []diagnostics.Exit{waitFix, waitRemove}
			}
			if slices.ContainsFunc(stop.Exits, func(exit diagnostics.Exit) bool { return exit.Kind == diagnostics.ExitDestroy }) &&
				virtualInstall(request.Nodes) {
				stop.Exits = slices.Clone(stop.Exits)
				for i, exit := range stop.Exits {
					if exit.Kind == diagnostics.ExitDestroy {
						stop.Exits[i] = diagnostics.Exit{Kind: diagnostics.ExitStagedDestroy, Args: clusterRemovalArgs(request.Identity.Cluster)}
					}
				}
			}
			failure := stop.Fail(message, remedy).(*diagnostics.Failure)
			failure.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.OpenShiftCluster), Name: request.Identity.Cluster}
			return failure
		}}
	}
	return refusals
}

func virtualInstall(nodes []Node) bool {
	return len(nodes) != 0 && !slices.ContainsFunc(nodes, func(node Node) bool { return node.Physical })
}

func clusterRemovalArgs(cluster string) []string {
	return []string{"--from-stage", "clusters", "--clusters", cluster}
}

func mediaReleaseState(detail string) string {
	state, _, _ := strings.Cut(detail, ":")
	if state == "unread" && detail != state {
		return ""
	}
	return state
}

func installerWaitDiagnostic(execution lifecycle.Execution, request InstallRequest, refusal namedStop, detail string) (string, string) {
	cluster := "OpenShiftCluster/" + request.Identity.Cluster
	message := cluster + ": " + refusal.stop.Meaning
	repeat := execution.Continuation
	if repeat == "" {
		repeat = execution.ContextCommand("apply")
	}
	parts := strings.Split(detail, ":")
	wait := parts[0]
	var budget int
	switch wait {
	case "bootstrap-complete":
		budget = request.Budgets.BootstrapSeconds
	case "install-complete":
		budget = request.Budgets.InstallSeconds
	}
	if budget > 0 {
		switch refusal.reason {
		case "wait-budget-spent":
			message += fmt.Sprintf(" after %d seconds", budget)
		case "wait-stalled":
			if slices.Contains(parts[1:], "budget-ended") {
				message += fmt.Sprintf(". The %d-second budget ended a resumed wait", budget)
			}
		}
		message += ". The installer did not reach " + wait
	}
	if wait == "bootstrap-complete" &&
		(refusal.reason == "wait-budget-spent" || refusal.reason == "wait-timeout" || refusal.reason == "wait-stalled") {
		if registration := registrationDetail(request.Nodes, parts[1:], "unregistered nodes", true); registration != "" {
			message += ". " + registration
		}
	}
	if (wait == "bootstrap-complete" || wait == "install-complete") && slices.Contains(parts[1:], "restored") &&
		refusal.reason != "media-release-unproved" {
		message += ". This apply restored the installer's kubeconfig from its kept copy"
	}

	switch refusal.reason {
	case "wait-host-error":
		return message, "repair the node, then " + clusterRemovalPreview(execution, request)
	case "wait-restore-refused":
		return message, clusterRemovalPreview(execution, request)
	case "wait-budget-spent", "wait-timeout":
		return message + ". The cluster can keep converging while the wait is stopped", "run " + repeat + " to resume watching"
	case "wait-stalled":
		return message, "check that each declared node booted the installer image and registered its declared hardware, then run " + repeat
	case "wait-unclassified":
		return message, "read the installer log in " + request.WorkRoot + " before running " + repeat
	case "media-release-unproved":
		state := mediaReleaseState(detail)
		if state == "rendezvous" || state == "incomplete" {
			if missing := registrationDetail(request.Nodes, parts[1:], "missing declared nodes", false); missing != "" {
				message += ". " + missing
			}
		}
		switch state {
		case "rendezvous":
			return message + ". The cluster read did not prove the rendezvous node completed installation",
				"inspect the rendezvous node, keep the boot media attached, and " + clusterRemovalPreview(execution, request)
		case "unread":
			return message + ". The cluster could not be read through the frozen identity", "keep the boot media attached, restore cluster access, then run " + repeat
		default:
			return message, "keep the boot media attached, inspect the declared nodes, then run " + repeat
		}
	}
	return message, "run " + repeat
}

func clusterRemovalPreview(execution lifecycle.Execution, request InstallRequest) string {
	flags := []string{"--dry-run"}
	scope := "This preview covers the entire context"
	if virtualInstall(request.Nodes) {
		flags = append(flags, clusterRemovalArgs(request.Identity.Cluster)...)
		scope = "This preview starts at the cluster stage for OpenShiftCluster/" + request.Identity.Cluster +
			". If it refuses because a kept Machine cannot be reset, review the wider preview named in that refusal"
	}
	return "review " + execution.ContextCommand("destroy", flags...) + " before taking back the installation. " + scope +
		". Use the preview's required authorizations, then use " + execution.ContextCommand("apply", "--dry-run") + " to preview the fresh apply"
}

var registrationStates = []string{"insufficient", "disconnected", "pending-for-input", "preparing-failed",
	"installing-pending-user-action", "error"}
var registrationValidationIDs = []string{"connected", "has-inventory", "has-min-valid-disks", "ntp-synced", "sufficient-installation-disk",
	"sufficient-cores", "sufficient-memory", "belongs-to-machine-cidr", "valid-platform-network-settings",
	"compatible-agent", "compatible-with-cluster-platform"}

func registrationDetail(nodes []Node, summary []string, missingLabel string, includeStates bool) string {
	var missing, observed []string
	for _, row := range summary {
		items := strings.Split(row, ".")
		if len(items) < 2 {
			continue
		}
		index, err := strconv.Atoi(items[1])
		if err != nil || index < 0 || index >= len(nodes) || strconv.Itoa(index) != items[1] {
			continue
		}
		name := nodes[index].Name
		switch {
		case items[0] == "missing" && len(items) == 2:
			missing = append(missing, name)
		case includeStates && items[0] == "node" && len(items) >= 3 && slices.Contains(registrationStates, items[2]):
			state := name + " is " + items[2]
			var validations []string
			for _, id := range items[3:] {
				if slices.Contains(registrationValidationIDs, id) {
					validations = append(validations, id)
				}
			}
			if len(validations) > 0 {
				state += " with failing checks " + strings.Join(validations, ", ")
			}
			observed = append(observed, state)
		}
	}
	if len(missing) > 0 {
		observed = append([]string{missingLabel + ": " + strings.Join(missing, ", ")}, observed...)
	}
	if slices.Contains(summary, "more") {
		observed = append(observed, "additional registration details are omitted")
	}
	return strings.Join(observed, ". ")
}
