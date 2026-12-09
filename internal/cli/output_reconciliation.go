package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// logLocationLabel names the operation's own log directory. The same label is
// used while the work runs and after it settles, because it is the same place.
const logLocationLabel = "Logs"

// LifecyclePlanPresenter writes the frozen plan before confirmation, so an
// operator sees exactly what an operation would do before authorizing it.
type LifecyclePlanPresenter struct {
	out   io.Writer
	model *lifecyclePresentation
}

const destroyVerb = "destroy"

func NewLifecyclePlanPresenter(out io.Writer) *LifecyclePlanPresenter {
	return &LifecyclePlanPresenter{out: out}
}

func (p *LifecyclePlanPresenter) PresentLifecyclePlan(ctx context.Context, result lifecycle.PlanResult) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p == nil || p.out == nil {
		return diagnostics.NewFailure("runtime.internal", "lifecycle plan presentation is not configured", "")
	}
	var text display
	text.headline("", lifecycleHeadline(p.out, result))
	writeLifecycleSteps(&text, result)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := text.writeTo(p.out); err != nil {
		return &lifecycleOutputFailure{}
	}
	if p.model != nil {
		p.model.seed(result)
	}
	return nil
}

// lifecycleOutputFailure is a plan that could not be written. Nothing written
// after it could be trusted, so the runner exits with no further output.
type lifecycleOutputFailure struct{}

func (*lifecycleOutputFailure) Error() string { return "lifecycle plan output failed" }

// LifecycleProgressPresenter streams each block and presentation group while
// the operation runs, because a silent process is indistinguishable from a
// stuck one. A group is a sub-step of its block.
type LifecycleProgressPresenter struct {
	progress progressPresenter
	model    *lifecyclePresentation
	meters   byteMeters
}

// NewLifecycleProgressPresenter streams to out. Given a terminal width reader
// the running row is rewritten in place within it; anywhere else rows are
// appended.
func NewLifecycleProgressPresenter(out io.Writer, columns func() int) *LifecycleProgressPresenter {
	return &LifecycleProgressPresenter{progress: progressPresenter{
		out: sectionPresentation(out), clock: systemProgressClock(), columns: selectedProgressColumns(out, columns),
	}}
}

// Finish terminates a row a terminal is still rewriting. The runner calls it
// once the operation returns, before any result or diagnostic is written.
func (p *LifecycleProgressPresenter) Finish() {
	if p != nil {
		p.progress.finish()
	}
}

func (p *LifecycleProgressPresenter) Interrupting(out io.Writer, escalates, relays bool) {
	if p != nil {
		p.progress.interrupting(out, escalates, relays)
	}
}

func (p *LifecycleProgressPresenter) WithPrompt(read func()) {
	p.progress.withPrompt(read)
}

func (p *LifecycleProgressPresenter) ReportProgress(ctx context.Context, event lifecycle.ProgressEvent) {
	if p == nil || p.progress.out == nil || ctx.Err() != nil || event.Block == "" {
		return
	}
	if event.Bytes.ToolLog != "" {
		p.progress.toolLog(event.Bytes.ToolLog)
		if event.Declared == 0 {
			return
		}
	}
	identity := ""
	label, detail := event.Description, event.Detail
	if p.model != nil {
		if event.Phase == lifecycle.EffectPhase {
			if action, object := p.model.action(event.Block); action != "" {
				label, identity = action, object
			}
		}
	}
	if label == "" {
		label = event.Block
	}
	if detail == "" {
		detail = event.Group
	}
	heading := lifecyclePhaseHeading(event.Phase)
	if heading == "Checks" && p.progress.opened("Progress") {
		heading = "Progress"
	}
	p.progress.report(ctx, progressEvent{
		Key: event.Block, Heading: heading, Label: label, Identity: identity, Detail: detail, Status: event.Status,
		Position: event.Position, Total: event.Total, Nested: event.Group != "",
		Completed: event.Completed, Declared: event.Declared, Measure: p.meters.text(p.progress.clock.now(), event),
	})
}

// lifecyclePhaseHeading separates what an operation proves before it registers
// from what it then does. A check settles under its own heading while no
// operation and no log exist, so Progress opens on the first effect, after the
// Logs field that says where to follow the work; a check the run makes once
// Progress is open, such as a readiness re-proof, stays under Progress.
func lifecyclePhaseHeading(phase string) string {
	if phase == lifecycle.CheckPhase {
		return "Checks"
	}
	return "Progress"
}

// ReportLogLocation names where the operation writes, before its first effect.
// It is a field of its own so it survives the progress rows a terminal redraws
// over each other, and an operator can follow the work as it happens.
func (p *LifecycleProgressPresenter) ReportLogLocation(ctx context.Context, location lifecycle.LogLocation) {
	if p == nil || p.progress.out == nil || ctx.Err() != nil || location.Path == "" {
		return
	}
	p.progress.fields(logFields(location.Path, logsHint{Context: location.Context, Operation: location.Operation, Run: location.Run, Running: true})...)
}

func lifecycleDisplayVerb(out io.Writer, verb string) string {
	if label := specFor(presentationFor(out).Command).lifecycleLabel; label != "" {
		return label
	}
	return strings.ToUpper(verb[:1]) + verb[1:]
}

func lifecycleHeadline(out io.Writer, result lifecycle.PlanResult) string {
	verb := lifecycleDisplayVerb(out, result.Verb)
	if result.Finalizes {
		return verb + " finalization"
	}
	if result.Continuation {
		return verb + " continuation plan"
	}
	return verb + " plan"
}

func writeLifecycleSteps(text *display, result lifecycle.PlanResult) {
	for _, section := range []struct{ id, title string }{{"listener-firewall", "Controller listener firewall"}, {"host-port", "Host firewall requirements"}, {"public-origin", "Public origins"}} {
		shown := false
		for _, check := range result.Checks {
			if check.ID != section.id {
				continue
			}
			if !shown {
				text.section(section.title)
				shown = true
			}
			text.lines([]string{check.Summary})
			if check.Remedy != "" {
				text.lines([]string{check.Remedy})
			}
		}
	}
	if result.KeepGoing && result.Verb == destroyVerb {
		writeCleanupPreview(text, result)
	} else if result.KeepGoing {
		text.section("Keep going")
		text.lines([]string{"Independent apply steps can continue after a recorded failure confined to its target."})
	}
	if opening := planOpening(&result); opening != "" && (len(result.Steps) != 0 || result.Restores != "") {
		text.section("")
		text.lines([]string{opening})
	}
	writePlannedUpdates(text, result.Updates)
	if len(result.Steps) == 0 {
		text.section("Plan")
		text.lines([]string{"no blocks"})
		return
	}
	text.section("Plan")
	text.lifecycleSteps(result)
	var closing []field
	if len(result.Stages) != 0 {
		closing = append(closing, field{Label: "Stages", Value: strings.Join(result.Stages, ", ")})
	}
	if len(result.Clusters) != 0 {
		closing = append(closing, field{Label: "Clusters", Value: strings.Join(result.Clusters, ", ")})
	}
	if len(result.Machines) != 0 {
		closing = append(closing, field{Label: "Machines", Value: strings.Join(result.Machines, ", ")})
	}
	if result.Until != "" {
		closing = append(closing, field{Label: "Until", Value: result.Until})
	}
	selected := len(result.Stages) != 0 || result.Until != "" || len(result.Clusters) != 0 || len(result.Machines) != 0
	if selected {
		closing = append(closing, field{Label: "Starts", Value: startSummary(result)})
	}
	if summary := concurrencySummary(result); summary != "" {
		closing = append(closing, field{Label: "Concurrency", Value: summary})
	}
	if build := result.AnotherBuild; build != nil {
		closing = append(closing, field{Label: "Build", Value: anotherBuildSummary(*build)})
	}
	// A fresh removal refuses while any Machine it takes back runs, after the
	// prompt, so the plan names them before it is confirmed.
	if len(result.TakesBack) != 0 {
		closing = append(closing, field{Label: "Takes back", Value: strings.Join(result.TakesBack, ", then ")})
	}
	for _, line := range result.PowersOn {
		closing = append(closing, field{Label: "Bootwright starts and stops again", Value: line})
	}
	if scope := result.Scope; scope != nil {
		closing = append(closing, seedField(scope))
		if len(scope.Clusters) != 0 {
			closing = append(closing, field{Label: "Clusters", Value: strings.Join(scope.Clusters, ", ")})
		}
		if len(scope.Kept) != 0 {
			closing = append(closing, field{Label: "Keeps", Value: strings.Join(scope.Kept, ", ")})
		}
		if len(scope.KeptPowerTargets) != 0 {
			closing = append(closing, field{Label: "Kept power", Value: strings.Join(scope.KeptPowerTargets, "; ")})
		}
		if result.Continuation {
			closing = append(closing, field{Label: "Afterwards", Value: "once this staged destroy ends, a destroy without --from-stage takes back the whole context"})
		}
		closing = append(closing, field{Label: "Restore", Value: fmt.Sprintf("the next apply restores the %d steps this takes back over the %d it keeps, whose frozen values change only once a destroy takes them back", len(scope.Removed), len(scope.Kept))})
	}
	if len(result.External) != 0 {
		closing = append(closing, field{Label: "External", Value: strings.Join(displayLines(result.External), ", ") + ", run outside this context; no step waits for them"})
	}
	closing = append(closing, powerFields(result, selected)...)
	closing = append(closing, planClosing(result)...)
	writeRemains(text, result.Remains, remainsTitle)
	if len(closing) != 0 {
		text.section("")
		text.fields(closing...)
	}
}

// planClosing is what requires authorization and the digest that closes the
// plan, which the confirmation that follows names. A finalization runs no
// block, so the apply that completes it consumes, and requires, none.
func planClosing(result lifecycle.PlanResult) []field {
	var closing []field
	if required := requiredAuthorizations(result.Steps, result.Authorizations, result.AuthorizationSteps); required != "" && !result.Finalizes {
		closing = append(closing, field{Label: "Requires", Value: required})
	}
	if result.ReviewDigest != "" {
		closing = append(closing, field{Label: "Review digest", Value: result.ReviewDigest})
	}
	if result.InputDigest != "" {
		closing = append(closing, field{Label: "Selected input digest", Value: ShownDigest(result.InputDigest)})
	}
	if result.Plan != "" {
		closing = append(closing, field{Label: "Plan digest", Value: ShownDigest(result.Plan)})
	}
	return closing
}

// anotherBuildSummary says which build registered a continuation and which steps this build runs.
func anotherBuildSummary(build lifecycle.AnotherBuild) string {
	registered := build.RegisteredBy
	if registered == "" {
		registered = "another build"
	}
	places := make([]string, 0, len(build.Steps))
	for _, position := range build.Steps {
		places = append(places, strconv.Itoa(position))
	}
	steps := "steps " + strings.Join(places, ", ") + " run"
	if len(places) == 1 {
		steps = "step " + places[0] + " runs"
	}
	return registered + " registered this operation; " + steps + " under this build"
}

// waitMarker names the steps one step waits for, by their place in the plan, so
// the list itself says what orders the work. A step that waits for nothing
// carries no marker, which is what marks it as one of the first to start.
func waitMarker(planned lifecycle.PlanStep) string {
	if len(planned.After) == 0 {
		return ""
	}
	places := make([]string, 0, len(planned.After))
	for _, position := range planned.After {
		places = append(places, strconv.Itoa(position))
	}
	return "[after " + strings.Join(places, ", ") + "]"
}

// requiredAuthorizations names each token the plan consumes, bound to the
// digest of its steps where the plan carries one, and the steps that consume
// it, by their place in the plan, so the closing field says what the
// invocation must acknowledge and for which steps.
func requiredAuthorizations(steps []lifecycle.PlanStep, bound []string, positions []int) string {
	var tokens []string
	consumers := map[string][]string{}
	for _, position := range positions {
		if position < 1 || position > len(steps) {
			continue
		}
		for _, token := range steps[position-1].Consumes {
			if _, seen := consumers[token]; !seen {
				tokens = append(tokens, token)
			}
			consumers[token] = append(consumers[token], strconv.Itoa(position))
		}
	}
	required := make([]string, 0, len(tokens))
	for _, token := range tokens {
		flag := token
		for _, authorization := range bound {
			if strings.HasPrefix(authorization, token+"=") {
				flag = authorization
			}
		}
		required = append(required, "--authorize "+escapeDisplayLine(flag)+" (step "+strings.Join(consumers[token], ", ")+")")
	}
	return strings.Join(required, "; ")
}

// concurrencySummary says how wide the plan's own shape is and, when this
// build starts fewer blocks at a time than that, how many it starts. A plan
// whose steps are one long chain says so, which is the difference between a
// long queue and a wide one, and a wide plan never reads as running wider than
// the build does.
func concurrencySummary(result lifecycle.PlanResult) string {
	if result.Waves == 0 || len(result.Steps) == 0 {
		return ""
	}
	summary := fmt.Sprintf("%d %s, widest %d %s", result.Waves, plural(result.Waves, "wave", "waves"), result.Widest, plural(result.Widest, "step", "steps"))
	if result.Bound > 0 && result.Bound < result.Widest {
		summary += fmt.Sprintf("; this invocation starts %d %s at a time", result.Bound, plural(result.Bound, "block", "blocks"))
	}
	return summary
}

func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}

// selectionMarker says what a stage selection would do with one step, so the
// operator sees the consequence of the selection before confirming it.
func selectionMarker(planned lifecycle.PlanStep) string {
	switch planned.Selection {
	case lifecycle.StepStart:
		return "start"
	case lifecycle.StepResolve:
		return "resolve"
	case lifecycle.StepRetry:
		return "retry"
	case lifecycle.StepNotSelected:
		return "not selected"
	case lifecycle.StepBlocked:
		return "blocked: prerequisite " + planned.WaitsOn
	case lifecycle.StepWaiting:
		return "deferred: waits on " + planned.WaitsOn
	}
	return ""
}

func startSummary(result lifecycle.PlanResult) string {
	return fmt.Sprintf("%d ready, %d later, %d blocked, %d outside scope", result.Startable, result.Later, result.Blocked, result.Excluded)
}

func writeLifecyclePlan(out io.Writer, result *lifecycle.PlanResult) error {
	var text display
	text.headline("", lifecycleHeadline(out, *result))
	text.lines([]string{"Preview only; no changes have been made."})
	if result.Settled {
		text.lines([]string{"Nothing to do."})
		if result.InputDigest != "" {
			text.fields(field{Label: "Selected input digest", Value: ShownDigest(result.InputDigest)})
		}
		if err := text.writeTo(out); err != nil {
			return err
		}
		return writeReceipt(out, result.Receipt)
	}
	if result.Finalizes {
		text.section("")
		text.lines([]string{"Nothing to run: every block is done, so bootwright " + result.Verb + " only completes this operation's interrupted finalization."})
	}
	writeLifecycleSteps(&text, *result)
	if err := text.writeTo(out); err != nil {
		return err
	}
	return writeReceipt(out, result.Receipt)
}

func writeLifecycleOperation(out io.Writer, result *lifecycle.OperationResult) error {
	return writeLifecycleOperationAs(out, result, false)
}

func writeLifecycleOperationAs(out io.Writer, result *lifecycle.OperationResult, stopped bool) error {
	var text display
	status := "OK"
	if result.Receipt.State != "done" && result.Receipt.State != "paused" {
		status = "FAIL"
	}
	if result.Receipt.State == "unknown" {
		status = "UNKNOWN"
	}
	verb := lifecycleDisplayVerb(out, result.Verb)
	title := verb + " " + result.Receipt.State
	if stopped && result.Receipt.State == "paused" {
		status, title = "PAUSED", title+" until the operator acts on the error below"
	}
	var tally string
	if result.Receipt.State == "failed" || result.Receipt.State == "unknown" {
		title, tally = stoppedStepTitle(title, result.Blocks)
	}
	text.headline(status, title)
	if tally != "" {
		text.lines([]string{tally})
	}
	if result.Settled {
		text.section("")
		text.lines([]string{settledNote(result)})
	}
	if result.KeepGoing && result.Verb == destroyVerb && result.Receipt.State != "done" && len(result.Blocks) != 0 {
		writeRemainingCleanup(&text, result)
	} else if len(result.Blocks) != 0 {
		text.section("Result")
		text.lifecycleOutcomes(result.Blocks)
	}
	if len(result.UnstartedBranches) != 0 {
		text.section("Unstarted independent branches")
		text.lines(displayLines(result.UnstartedBranches))
	}
	if result.Receipt.State == "done" {
		writeRemains(&text, result.Remains, remainsTitle)
	}
	closing := logFields(result.LogLocation, logsHint{Context: result.Context.Name, Operation: result.Receipt.Operation, Running: result.Receipt.State == "running"})
	if result.Remaining != nil {
		closing = append(closing, field{Label: "Remaining", Value: remainingLine(result.Remaining)})
	}
	if result.NextCommand != "" {
		closing = append(closing, field{Label: "Next", Value: result.NextCommand, Tone: "command"})
	}
	if len(closing) != 0 {
		text.section("")
		text.verbatimFields(closing...)
	}
	if err := text.writeTo(out); err != nil {
		return err
	}
	return writeReceipt(out, result.Receipt)
}

func stoppedStepTitle(title string, blocks []lifecycle.BlockResult) (string, string) {
	counts := map[string]int{}
	first := -1
	for index, block := range blocks {
		counts[block.State]++
		if first < 0 && block.State != "done" {
			first = index
		}
	}
	if first < 0 {
		return title, ""
	}
	var tally []string
	for _, state := range []string{"done", "failed", "unknown", "running", "pending"} {
		if count := counts[state]; count != 0 {
			label := state
			if state == "pending" {
				label = "not started"
			}
			tally = append(tally, fmt.Sprintf("%d %s", count, label))
		}
	}
	return fmt.Sprintf("%s at step %d of %d: %s", title, stepPosition(blocks[first].Position, first), len(blocks), blocks[first].Description),
		strings.Join(tally, " · ")
}

// settledNote says why an operation performed nothing, and names what it
// completed first when that was all it did. Without it a result listing only
// completed blocks reads as though this invocation did that work.
func settledNote(result *lifecycle.OperationResult) string {
	verb, recovered := result.Verb, result.Recovered
	if verb == destroyVerb && result.Scope != nil && recovered != lifecycle.RecoveredBeforeStart {
		whole := "; repeat bootwright destroy --context " + result.Context.Name + " to remove the whole context."
		if recovered == lifecycle.RecoveredFinalization {
			return "Completed the staged destroy " + result.Receipt.Operation + whole
		}
		return "Nothing more to remove at this floor: the staged destroy " + result.Receipt.Operation + " already ended" + whole
	}
	switch recovered {
	case lifecycle.RecoveredBeforeStart:
		return "This invocation completed an interrupted finalization. Review the plan and repeat your original command to start the new operation."
	case lifecycle.RecoveredFinalization:
		if verb == destroyVerb {
			return "Nothing to remove: this invocation only completed an interrupted finalization."
		}
		return "Nothing to do: this invocation only completed an interrupted finalization."
	case lifecycle.RecoveredRelease:
		return "Nothing to remove: this invocation only released what an interrupted registration left."
	}
	if verb == destroyVerb {
		return "Nothing to remove: this context owns no realized state."
	}
	return "Nothing to do; bootwright diff --observe compares the records with the hosts."
}

// writeReceipt emits the stable machine-readable tail. Its labels, order and
// final newline are a public contract.
func writeReceipt(out io.Writer, receipt lifecycle.Receipt) error {
	_, err := fmt.Fprintf(out, "operation: %s\nverb: %s\nstate: %s\nnext: %s\n",
		escapeDisplayLine(receipt.Operation), escapeDisplayLine(receipt.Verb),
		escapeDisplayLine(receipt.State), escapeDisplayLine(receipt.Next))
	if err == nil && receipt.Stop != "" {
		_, err = fmt.Fprintf(out, "stop: %s\n", escapeDisplayLine(receipt.Stop))
	}
	return err
}

func blockStatusToken(state string) string {
	switch state {
	case "done":
		return "[DONE]"
	case "pending":
		return "[PENDING]"
	case "running":
		return "[RUNNING]"
	case "unknown":
		return "[UNKNOWN]"
	}
	return "[FAIL]"
}

func seedField(scope *lifecycle.StagedScope) field {
	if len(scope.Objects) != 0 {
		return field{Label: "Objects", Value: strings.Join(scope.Objects, ", ") + " and everything built on them"}
	}
	return field{Label: "Floor", Value: scope.Floor + " and every stage built on it"}
}

func seedName(floor string, clusters, objects []string) string {
	switch len(objects) {
	case 0:
		return floorName(floor, clusters)
	case 1:
		return "the object " + objects[0]
	}
	return "the objects " + strings.Join(objects, ", ")
}

func floorName(floor string, clusters []string) string {
	switch len(clusters) {
	case 0:
		return "the " + floor + " stage"
	case 1:
		return "the " + floor + " stage of cluster " + clusters[0]
	}
	return "the " + floor + " stage of clusters " + strings.Join(clusters, ", ")
}

func planOpening(result *lifecycle.PlanResult) string {
	switch {
	case result.AddsTo != "":
		return "adds to operation " + result.AddsTo + "; runs none of its blocks"
	case result.Restores != "" && len(result.Steps) == 0:
		return "settles what operation " + result.Restores + " took back: runs no step, releases " + strings.Join(result.Releases, ", ") + " and ends the trimmed state for good"
	case result.Restores != "" && len(result.Releases) != 0:
		return "restores what operation " + result.Restores + " took back; runs none of the steps the context keeps; releases " + strings.Join(result.Releases, ", ") + " for good"
	case result.Restores != "":
		return "restores what operation " + result.Restores + " took back; runs none of the steps the context keeps"
	case result.Widens != nil && result.Scope != nil:
		return "this destroy widens the unfinished staged destroy " + result.Widens.Operation + " from " + seedName(result.Widens.From, result.Widens.FromClusters, result.Widens.FromObjects) + " to " + seedName(result.Scope.Floor, result.Scope.Clusters, result.Scope.Objects)
	}
	return ""
}

func powerFields(result lifecycle.PlanResult, selected bool) []field {
	var fields []field
	if len(result.PowerOff) != 0 {
		label := "Power off before running"
		if selected {
			label = "Power off before running (fleet)"
		}
		fields = append(fields, field{Label: label, Value: strings.Join(result.PowerOff, ", ")})
	}
	if len(result.PowerOffAfterOnline) != 0 {
		fields = append(fields, field{Label: "Bootwright starts and stops again", Value: strings.Join(result.PowerOffAfterOnline, ", ")})
	}
	if len(result.StartsKeptOn) != 0 {
		fields = append(fields, field{Label: "Bootwright starts and keeps on", Value: strings.Join(result.StartsKeptOn, ", ")})
	}
	return fields
}

func writePlannedUpdates(text *display, updates []lifecycle.PlannedUpdate) {
	if len(updates) == 0 {
		return
	}
	text.section("Updates first")
	for _, update := range updates {
		text.lines([]string{"step " + escapeDisplayLine(update.Step) + " places the current version of " + escapeDisplayLine(strings.Join(update.Secrets, ", "))})
	}
}
