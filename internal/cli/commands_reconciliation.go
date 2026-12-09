package cli

import (
	"context"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/spf13/cobra"
)

func lifecycleInspectionCommands() []commandSpec {
	diffRelations := []flagRelation{
		{flag: "update-policy", other: "observe"},
		{flag: "update-policy", other: "exit-code"},
		{flag: "update-policy", other: "output-dir"},
		{flag: "update-policy", other: "tool"},
		{flag: "tool", other: "output-dir"},
	}
	return []commandSpec{
		available(commandSpec{path: "status", results: []jsonResult{statusResult{}}, render: renderStatus(), example: "--context lab", invoke: Services.invokeStatus, short: "Show recorded lifecycle progress and next steps", flags: []flagSpec{boolFlag("paths", "Also list where this host keeps the context's data and whether each path is present")}, long: "Report lifecycle progress, the local mutation lease, recorded prerequisites and next steps. It lists each block recorded as running with its newest output file and bytes written so far. With --paths it also lists the store, log, hosted and guest-image paths of the context on this host and whether each is present, examining no content. It contacts no remote host."}),
		historyCommandSpec(),
		logsCommandSpec(),
		available(commandSpec{path: "diff", refusalExit: true, results: []jsonResult{diffResult{}, updatePolicyResult{}}, render: renderDiff(), validate: validateDiffFlags, relations: diffRelations, refuse: (*Runner).diffToolRefusal, example: "--context lab --observe", invoke: Services.invokeDiff, short: "Compare desired state with what this context realized", flags: []flagSpec{boolFlag("update-policy", "Classify this desired-state proposal against the read-only update policy"), boolFlag("observe", "Read each realized block's target through its read-only observation"), boolFlag("exit-code", "Exit 3 when any object differs, is unmanaged or partial, else 5 when one is unknown"), directoryFlag("output-dir", "Write both sides as files into a directory that does not exist or is empty"), stringFlag("tool", "Show each listed file pair with a comparison program")}, long: "Compare the context's desired state with what its apply realized, object by object, file by file. Each side is shown as the input files that declare its objects, desired/<path> beside applied/<path>, or real/<path> with --observe. Without --observe it reads durable records only and contacts no host; with --observe it reads each realized block's target through that block's read-only observation. It exits 0 whenever it renders a comparison; with --exit-code it exits 3 instead when any object differs, is unmanaged or is partly observed, and otherwise 5 when any object is unknown. --color selects terminal colors. --output-dir also writes both sides as trees of files, with notes.txt, so a directory comparison tool can show them side by side. --tool runs a program over each listed file pair, with the desired file first, once the result is written; it needs a terminal and text output and conflicts with --output-dir. Use --update-policy to inspect field support and blockers without contacting a host."}),
	}
}

func historyCommandSpec() commandSpec {
	return available(commandSpec{
		path: "history", results: []jsonResult{historyResult{}}, render: renderHistory(), validate: validateHistoryFlags,
		example: "--context lab", invoke: Services.invokeHistory, short: "Read desired selections and lifecycle operation history",
		flags: []flagSpec{
			stringFlag("cursor", "Continue from the next cursor returned by history"),
			stringFlag("operation", "Show one linked operation by its ID"),
			boolFlag("failed", "Show failed, unknown or interrupted attempts"),
		},
		long: "Read recorded desired selections, admissions and linked operation records. Use --operation to show one linked operation, --failed for failed, unknown or interrupted attempts, or --cursor to continue the desired selections page. It contacts no remote host.",
	})
}

func lifecycleMutationCommands() []commandSpec {
	const objectFloorConflict = "--object seeds a staged destroy by its objects, which --from-stage and --clusters seed by a floor; repeat with one of them"
	destroyRelations := []flagRelation{
		{flag: "expect-plan", other: "dry-run"},
		{flag: "object", other: "from-stage", message: objectFloorConflict},
		{flag: "object", other: "clusters", message: objectFloorConflict},
	}
	applyRelations := []flagRelation{{flag: "expect-plan", other: "dry-run"}, {flag: "clusters", other: "machines", message: "--clusters and --machines are mutually exclusive"}}
	parallelismHelp := " --parallelism limits running steps (default " + parallelismFlag().defaultValue + "); dependencies, exclusive resources and group throttles still apply."
	return []commandSpec{
		available(commandSpec{path: "apply", refusalExit: true, results: []jsonResult{operationPresentation{}, planPresentation{}}, render: renderLifecycle(), operation: true, classify: classifyRules{enrollmentInput: true}, validate: firstRefusal(validateReviewFlag, validateLifecycleFlags), relations: applyRelations, example: "--context lab --stage machines", sshFlags: allSSHFlags, invoke: Services.invokeApply, short: "Create or continue what the selected desired state declares", flags: []flagSpec{dryRunFlag(), expectPlanFlag(), applyAuthorizationFlag(), stageFlag(), applyTargetsFlag("clusters"), applyTargetsFlag("machines"), untilFlag(), boolFlag("keep-going", "Continue independent apply steps past a failure confined to its target"), parallelismFlag(), confirmationFlag()}, long: "Before starting a new apply, stop every managed Machine that already exists. Bootwright checks their power before changing state. An unfinished apply continues from its recorded work. Realize the complete selected Environment, or continue the exact operation an interruption left behind. Missing disk inventory is prepared automatically before installation is planned; the resolved installation needs separate data-loss authorization. Each phase has a complete plan; --stage only gates which blocks this invocation starts, and the operation pauses at that boundary. Controller-only apply leaves inventory pending. --clusters and --machines select named targets and their prerequisites for this invocation. After inventory preparation, --until <cluster>.<package> starts only that add-on instance and the blocks it requires, then pauses; a later apply continues the rest." + parallelismHelp + " Use --dry-run to preview the selected work and check prerequisites without making changes. First-access credentials come from the Machine definition. Use machine enroll for a single-machine enrollment with an explicit key file. --yes skips ordinary confirmation during execution."}),
		available(commandSpec{path: "destroy", refusalExit: true, results: []jsonResult{operationPresentation{}, planPresentation{}}, render: renderLifecycle(), operation: true, classify: classifyRules{enrollmentInput: true}, validate: firstRefusal(validateReviewFlag, validateDestroyFlags), relations: destroyRelations, example: "--context lab", sshFlags: allSSHFlags, invoke: Services.invokeDestroy, short: "Remove or continue removing what this context owns", flags: []flagSpec{dryRunFlag(), expectPlanFlag(), floorFlag(), floorClustersFlag(), objectSeedFlag(), boolFlag("keep-going", "Continue independent cleanup past a failure its stop declares confined, or a refused enrollment proof"), destroyAuthorizationFlag(), unregisteredFlag(), parallelismFlag(), confirmationFlag()}, long: "Remove what this context's apply owns, whether that apply completed or not, proving each removal before it registers; a failed destroy is replaced by a fresh removal. Stop the managed Machines it takes back with bootwright machine stop before starting destroy: a whole destroy requires every target off or absent, while a staged destroy keeps some Machines running or off, which its preview names under Kept power. --from-stage <floor> takes back that stage and every stage built on it, keeping the stages below; with --from-stage machines, clusters or add-ons, --clusters takes back only the named clusters' steps and what depends on them, keeping the other clusters. --object <Kind/name> takes back the steps of the named objects at or above the infrastructure-services stage and what depends on them, keeping the rest, such as --object Machine/<name> for one Machine's installation; it takes neither --from-stage nor --clusters. A destroy without --from-stage over an unfinished staged destroy continues it at its own floor and clusters; a lower --from-stage widens it, which its preview and confirmation name; once it ends, a destroy without --from-stage removes the whole context. Once registered, destroy starts Machines for required guest cleanup and stops them again, which Bootwright starts and stops again lists; a kept Machine a staged destroy keeps running is started and left on, which Bootwright starts and keeps on lists. Stop them first all the same. Repeating an unfinished destroy continues its work. Use --keep-going to continue independent steps after a recorded failure its stop declares confined to its target (only an erase that finds its Machine running, and a host firewall removal that finds a foreign service or an inactive firewall) or past an enrollment proof its own Machine refused, and report the work that remains; any other failure still stops new work. The preview, the confirmation and a completed result name under Remains after this destroy what stays on each Machine and elsewhere, such as a released cluster, a kept root or a disk cleared but not sanitized. Pair it with --dry-run to see current prerequisites and what previous failures would hold back. --authorize takes data-loss or data-loss=<digest>, rebind=<secret>, erase=<machine>:<method>, abandon=<machine> and powered-off=<machine>; --dry-run takes only erase=, abandon= and powered-off=. A plan that deletes disks needs --authorize data-loss; with --yes or without a terminal it must be --authorize data-loss=<digest>, the digest bootwright destroy --dry-run prints for those steps. A rotated management controller or registry login credential is presented at its current version only with --authorize rebind=<secret>, which records a new binding version. A Machine whose declared removal erase you know to be more than you need is relaxed for this destroy only with --authorize erase=<machine>:metadataClear, which clears only metadata, or --authorize erase=<machine>:retain, which erases nothing and leaves its data and installed system in place; each Machine is named once, and the plan and its digest show the relaxation. When you are sure a Machine's remaining effects can stay where they are, such as an enrollment whose host refuses its proof, --authorize abandon=<machine> leaves each of its steps that can be abandoned in place without contacting the host, lets the destroy complete, and needs a confirmation answered in a terminal; remove what it leaves by hand. A physical Ceph data host whose root the destroy erases and whose operating system no longer answers is counted as running no manager with --authorize powered-off=<machine>, only while its registered power control proves it off; its erase still runs, and it needs a confirmation answered in a terminal. A Machine whose subscription registration cannot be read and that you unregistered with the subscription service's own tools is named with --unregistered." + parallelismHelp + " Use --dry-run to preview the selected work and check prerequisites without making changes. --yes skips ordinary confirmation during execution."}),
	}
}

type LifecycleService interface {
	Plan(context.Context, lifecycle.PlanRequest) (*lifecycle.PlanResult, error)
	Status(context.Context, lifecycle.StatusRequest) (*lifecycle.StatusResult, error)
	Diff(context.Context, lifecycle.DiffRequest) (*lifecycle.DiffResult, error)
	Apply(context.Context, lifecycle.ApplyRequest) (*lifecycle.OperationResult, error)
	Destroy(context.Context, lifecycle.DestroyRequest) (*lifecycle.OperationResult, error)
}

func (s Services) invokePlanApply(ctx context.Context, values *requestValues, _ []string) (commandResult, error) {
	return s.invokePlan(ctx, values, lifecycle.PlanRequest{
		Verb: "apply", ContextName: values.text("context"),
		Stages: values.names("stage"), Until: values.text("until"),
		Clusters: values.names("clusters"), Machines: values.names("machines"),
		Readiness: true, Command: applyCommand(values),
	})
}

func (s Services) invokePlanDestroy(ctx context.Context, values *requestValues, _ []string) (commandResult, error) {
	return s.invokePlan(ctx, values, lifecycle.PlanRequest{
		Verb: "destroy", ContextName: values.text("context"), Readiness: true, Command: destroyCommand(values),
	})
}

// applyCommand and destroyCommand build the one Command an invocation
// carries; the engine reads it and never changes it.
func applyCommand(values *requestValues) lifecycle.Command {
	return lifecycle.Command{ExpectPlan: values.text("expect-plan"), KeepGoing: values.boolean("keep-going"), Parallelism: values.parallelism(), Rollback: values.rollbacks()}
}

func destroyCommand(values *requestValues) lifecycle.Command {
	return lifecycle.Command{
		ExpectPlan: values.text("expect-plan"), KeepGoing: values.boolean("keep-going"), Parallelism: values.parallelism(),
		Floor: values.text("from-stage"), FloorClusters: values.names("clusters"), Objects: objectSeeds(values.text("object")),
		Relaxations: values.relaxations(), Unregistered: values.unregistered(), PoweredOff: values.poweredOff(),
	}
}

func objectSeeds(value string) []string {
	var objects []string
	for _, object := range strings.Split(value, ",") {
		if object = strings.TrimSpace(object); object != "" {
			objects = append(objects, object)
		}
	}
	return objects
}

func (s Services) invokePlan(ctx context.Context, values *requestValues, request lifecycle.PlanRequest) (commandResult, error) {
	if s.Lifecycle == nil {
		return commandResult{}, errMissingService
	}
	result, err := invokeResult(ctx, values, request, s.Lifecycle.Plan)
	return commandResult{lifecyclePlan: result}, err
}

func (s Services) invokeStatus(ctx context.Context, values *requestValues, _ []string) (commandResult, error) {
	return s.readStatus(ctx, values, lifecycle.StatusRequest{
		ContextName: values.text("context"),
		Paths:       values.optionalBoolean("paths"),
	})
}

func (s Services) invokeHistory(ctx context.Context, values *requestValues, _ []string) (commandResult, error) {
	return s.readStatus(ctx, values, lifecycle.StatusRequest{
		ContextName:      values.text("context"),
		History:          true,
		HistoryCursor:    values.text("cursor"),
		HistoryOperation: values.text("operation"),
		HistoryFailed:    values.boolean("failed"),
	})
}

func (s Services) readStatus(ctx context.Context, values *requestValues, request lifecycle.StatusRequest) (commandResult, error) {
	if s.Lifecycle == nil {
		return commandResult{}, errMissingService
	}
	result, err := invokeResult(ctx, values, request, s.Lifecycle.Status)
	return commandResult{lifecycleStatus: result}, err
}

func (s Services) invokeDiff(ctx context.Context, values *requestValues, _ []string) (commandResult, error) {
	if s.Lifecycle == nil {
		return commandResult{}, errMissingService
	}
	result, err := invokeResult(ctx, values, lifecycle.DiffRequest{
		ContextName:  values.text("context"),
		Observe:      values.boolean("observe"),
		UpdatePolicy: values.boolean("update-policy"),
	}, s.Lifecycle.Diff)
	return commandResult{lifecycleDiff: result}, err
}

func (s Services) invokeApply(ctx context.Context, values *requestValues, args []string) (commandResult, error) {
	if values.boolean("dry-run") {
		if s.Lifecycle != nil && values.ssh().Borrowed() {
			return commandResult{}, lifecycle.BorrowedSSHRefusal()
		}
		return s.invokePlanApply(ctx, values, args)
	}
	if s.Lifecycle == nil {
		return commandResult{}, errMissingService
	}
	result, err := invokeResult(ctx, values, lifecycle.ApplyRequest{
		ContextName:      values.text("context"),
		Command:          applyCommand(values),
		Stages:           values.names("stage"),
		Clusters:         values.names("clusters"),
		Machines:         values.names("machines"),
		Until:            values.text("until"),
		Authorizations:   values.authorizations(),
		SkipConfirmation: values.boolean("yes"),
		Unattended:       values.boolean("yes"),
		SSH:              values.ssh(),
	}, s.Lifecycle.Apply)
	return commandResult{lifecycleOperation: result}, err
}

func (s Services) invokeDestroy(ctx context.Context, values *requestValues, args []string) (commandResult, error) {
	if values.boolean("dry-run") {
		if s.Lifecycle != nil && values.ssh().Borrowed() {
			return commandResult{}, lifecycle.BorrowedSSHRefusal()
		}
		return s.invokePlanDestroy(ctx, values, args)
	}
	if s.Lifecycle == nil {
		return commandResult{}, errMissingService
	}
	result, err := invokeResult(ctx, values, lifecycle.DestroyRequest{
		ContextName:      values.text("context"),
		Command:          destroyCommand(values),
		Authorizations:   values.authorizations(),
		SkipConfirmation: values.boolean("yes"),
		Unattended:       values.boolean("yes"),
		SSH:              values.ssh(),
	}, s.Lifecycle.Destroy)
	return commandResult{lifecycleOperation: result}, err
}

func validateReviewFlag(command *cobra.Command) string {
	flags := command.Flags()
	if flags.Changed("expect-plan") && !lifecycle.ValidReviewDigest(stringValue(flags, "expect-plan")) {
		return "--expect-plan needs the 64 lowercase hexadecimal digits of the review digest"
	}
	return ""
}

func expectPlanFlag() flagSpec {
	return stringFlag("expect-plan", "Require the review digest printed by the same dry-run invocation")
}

func applyTargetsFlag(name string) flagSpec {
	flag := stringFlag(name, "Select comma-separated "+name+" and their prerequisites")
	flag.nameList = true
	return flag
}

func concurrentLimitText() string {
	return "at most " + strconv.Itoa(lifecycle.MaxRunningBlocks) + " at a time"
}

func parallelismFlag() flagSpec {
	return flagSpec{name: "parallelism", help: "Set the maximum number of running steps (positive integer)", kind: "string", defaultValue: strconv.Itoa(lifecycle.MaxRunningBlocks)}
}

func (v *requestValues) parallelism() int {
	value, err := strconv.Atoi(v.text("parallelism"))
	v.recordFirstError(err)
	return value
}
