package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// NewLifecyclePresenters shares a frozen preview; it never schedules work.
func NewLifecyclePresenters(out io.Writer, columns func() int, jsonMode bool) (*LifecyclePlanPresenter, InvocationProgress) {
	out = sectionPresentation(out)
	plan := NewLifecyclePlanPresenter(out)
	if jsonMode {
		return plan, silentProgress{}
	}
	progress := NewLifecycleProgressPresenter(out, columns)
	model := &lifecyclePresentation{}
	plan.model, progress.model = model, model
	progress.progress.overview = func() []string { return model.rows(presentationFor(out)) }
	progress.progress.planned = model.visible
	progress.progress.observe = func(event progressEvent) {
		if event.Heading == "Progress" && !event.Nested {
			model.report(lifecycle.ProgressEvent{Phase: lifecycle.EffectPhase, Block: event.Key, Status: event.Status})
		}
	}
	if presentationFor(out).Progress == "never" {
		return plan, quietInvocationProgress{presenter: progress}
	}
	return plan, progress
}

// lifecyclePresentation owns copies read by concurrent events and heartbeat.
type lifecyclePresentation struct {
	mu     sync.Mutex
	verb   string
	steps  []lifecycle.PlanStep
	states map[string]string
}

func (p *lifecyclePresentation) seed(result lifecycle.PlanResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.verb = result.Verb
	p.steps = make([]lifecycle.PlanStep, len(result.Steps))
	p.states = make(map[string]string, len(result.Steps))
	for i, step := range result.Steps {
		p.steps[i] = step
		p.steps[i].After = append([]int(nil), step.After...)
		p.steps[i].Impacts = append([]string(nil), step.Impacts...)
		p.steps[i].Consumes = append([]string(nil), step.Consumes...)
		p.steps[i].Retains = append([]string(nil), step.Retains...)
		p.steps[i].LeavesWith = append([]string(nil), step.LeavesWith...)
		p.steps[i].Survivors = append([]lifecycle.Survivor(nil), step.Survivors...)
		p.states[step.ID] = step.State
	}
}

func (p *lifecyclePresentation) report(event lifecycle.ProgressEvent) {
	if event.Phase != lifecycle.EffectPhase || event.Group != "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, known := p.states[event.Block]; known {
		p.states[event.Block] = event.Status
	}
}

// visible reveals the frozen prefix through the highest position reported.
// Observed rows supply the current substep and outcome for their plan entry.
func (p *lifecyclePresentation) visible(observed []*progressStep) []*progressStep {
	p.mu.Lock()
	defer p.mu.Unlock()
	matched := make(map[int]*progressStep, len(observed))
	extra := make([]*progressStep, 0)
	highest := 0
	for _, step := range observed {
		index := step.position - 1
		if index < 0 || index >= len(p.steps) || step.key != p.steps[index].ID {
			extra = append(extra, step)
			continue
		}
		matched[index] = step
		highest = max(highest, step.position)
	}
	if highest == 0 {
		return observed
	}
	rows := make([]*progressStep, 0, highest+len(extra))
	for index, frozen := range p.steps[:highest] {
		if step := matched[index]; step != nil {
			rows = append(rows, step)
			continue
		}
		status, detail := frozen.State, ""
		switch {
		case frozen.Selection == lifecycle.StepNotSelected && status != "done":
			status, detail = "pending", "outside invocation selection"
		case status == "running":
			detail = "recorded before this run"
		case status == "deferred":
			detail = "deferred"
		case status == "":
			status = "pending"
		}
		label := frozen.Description
		if label == "" {
			label = frozen.ID
		}
		rows = append(rows, &progressStep{key: frozen.ID, label: label, identity: frozen.Object,
			position: index + 1, total: len(p.steps), settled: status, detail: detail})
	}
	rows = append(rows, extra...)
	slices.SortStableFunc(rows, func(a, b *progressStep) int { return cmp.Compare(a.position, b.position) })
	return rows
}

func (p *lifecyclePresentation) rows(opts PresentationOptions) []string {
	if opts.Format != "" && opts.Format != "text" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.steps) == 0 {
		return nil
	}
	done := 0
	for _, step := range p.steps {
		if p.states[step.ID] == "done" {
			done++
		}
	}
	rows := []string{progressMeter(done, len(p.steps), "steps done", opts)}
	if opts.Detail != "full" {
		return rows
	}
	waiting := 0
	// Keep the live block bounded; the static full plan retains every edge.
	const visibleWaits = 3
	for _, step := range p.steps {
		state := p.states[step.ID]
		if step.Selection == lifecycle.StepNotSelected || (state != "pending" && state != "") {
			continue
		}
		var waits []string
		for _, position := range step.After {
			if position > 0 && position <= len(p.steps) && p.states[p.steps[position-1].ID] != "done" {
				waits = append(waits, fmt.Sprint(position))
			}
		}
		if len(waits) != 0 {
			waiting++
			if waiting <= visibleWaits {
				rows = append(rows, displayIndent+styleMuted(escapeDisplayLine(step.Description)+" · waiting on steps "+strings.Join(waits, ", "), opts))
			}
		}
	}
	if waiting > visibleWaits {
		rows = append(rows, displayIndent+styleMuted(fmt.Sprintf("%d more waiting on dependencies", waiting-visibleWaits), opts))
	}
	return rows
}

func progressMeter(completed, total int, label string, opts PresentationOptions) string {
	filled := completed * 10 / total
	on, off, separator := "■", "□", " · "
	if opts.ASCII {
		on, off, separator = "#", "-", " / "
	}
	meter := styleAccent(strings.Repeat(on, filled), opts) + styleMuted(strings.Repeat(off, 10-filled), opts)
	return displayIndent + meter + fmt.Sprintf(" %d%%", completed*100/total) +
		styleMuted(fmt.Sprintf("%s%d/%d %s", separator, completed, total, label), opts)
}

// lifecycleSteps preserves frozen order and always discloses impacts and authorizations.
func (d *display) lifecycleSteps(result lifecycle.PlanResult) {
	d.custom(func(r *displayRenderer) {
		previousStage := ""
		keepGoing := result.KeepGoing && result.Verb == destroyVerb && !cleanupPreviewBlocked(result)
		blockedBy := retryDependents(result.Steps)
		for index, planned := range result.Steps {
			if planned.Stage != previousStage {
				if index != 0 {
					r.gap()
				}
				count := 1
				for next := index + 1; next < len(result.Steps) && result.Steps[next].Stage == planned.Stage; next++ {
					count++
				}
				r.line(displayIndent + styleAccent(escapeDisplayLine(lifecycleStageTitle(planned.Stage)), r.options) + styleMuted(fmt.Sprintf(" · %d %s", count, plural(count, "step", "steps")), r.options))
				previousStage = planned.Stage
			}
			state := planned.State
			if state == "" {
				state = "pending"
			}
			marker := planStateMarker(state, r.options.ASCII)
			detail := styleMuted(" · "+escapeDisplayLine(state), r.options)
			if planned.DeclaredStage != "" {
				detail += styleMuted(" · raised from "+escapeDisplayLine(lifecycleStageTitle(planned.DeclaredStage)), r.options)
			}
			if keepGoing && state != "done" {
				detail += styleMuted(" · "+cleanupPreviewAction(planned), r.options)
			} else if selected := selectionMarker(planned); selected != "" {
				detail += styleMuted(" · "+escapeDisplayLine(selected), r.options)
			}
			if len(planned.Consumes) != 0 {
				detail += styleMuted(" · ", r.options) + presentationStyle(escapeDisplayLine(strings.Join(planned.Consumes, ", ")), stateStyleCode("warning"), r.options)
			}
			if result.KeepGoing || r.options.Detail == "full" {
				if waiting := waitMarker(planned); waiting != "" {
					detail += styleMuted(" · "+escapeDisplayLine(waiting), r.options)
				}
			}
			action := lifecycleActionLabel(planned.Description, planned.Object, r.options)
			if planned.Site != "" {
				action += styleMuted(" · site "+escapeDisplayLine(planned.Site), r.options)
			}
			r.styledParagraph(action+detail, fmt.Sprintf("    %s %d. ", marker, index+1), "plain")
			if planned.Kind != reconciliation.StopGateKind {
				switch planned.Phase {
				case reconciliation.PhasePreStop:
					r.paragraph("before Machines stop", "      ", "muted")
				case reconciliation.PhaseOnline:
					r.paragraph("while hosts run", "      ", "muted")
				case reconciliation.PhaseDeferredStop:
					r.paragraph("after Machines stop", "      ", "muted")
				}
			}
			if cause := planned.PreviousFailure; cause != nil {
				r.paragraph("Last attempt failed. "+cause.Message, "      ", "muted")
				if cause.Remedy != "" {
					r.paragraph(cause.Remedy, "      ", "muted")
				}
				if keepGoing && len(blockedBy[index+1]) != 0 {
					r.paragraph("If this retry fails, steps "+strings.Join(blockedBy[index+1], ", ")+" still wait.", "      ", "muted")
				}
			}
			for _, impact := range planned.Impacts {
				r.paragraph(impact, "      ", "muted")
			}
			if renewal := planned.Renewal; renewal != nil {
				r.paragraph(lifecycle.RenewalLine(*renewal), "      ", "muted")
			}
			for _, retained := range planned.Retains {
				r.paragraph("keeps "+retained, "      ", "muted")
			}
			if len(planned.LeavesWith) != 0 {
				r.paragraph("leaves with "+strings.Join(planned.LeavesWith, ", "), "      ", "muted")
			}
			if planned.Nothing != "" {
				r.paragraph("nothing to take back: "+planned.Nothing, "      ", "muted")
			}
			if planned.Basis != "" {
				r.paragraph(lifecycle.DeclaredSettlement, "      ", "muted")
			}
			for _, survivor := range planned.Survivors {
				r.paragraph("on surviving "+lifecycle.SurvivorLine(survivor), "      ", "muted")
			}
		}
	})
}

func selectedProgressColumns(out io.Writer, columns func() int) func() int {
	opts := presentationFor(out)
	if opts.Progress == "never" || opts.Dumb {
		return nil
	}
	if columns == nil && opts.Progress != "always" {
		return nil
	}
	return func() int {
		if columns != nil {
			if width := columns(); width > 0 {
				if opts.Width > 0 {
					return min(width, opts.Width)
				}
				return width
			}
		}
		if opts.Progress == "always" {
			return opts.columns() + progressWrapGuard
		}
		return 0
	}

}

// Keep log locations available even when an operator suppresses progress.
type quietInvocationProgress struct{ presenter *LifecycleProgressPresenter }

func (quietInvocationProgress) ReportProgress(context.Context, lifecycle.ProgressEvent) {}
func (p quietInvocationProgress) ReportLogLocation(ctx context.Context, location lifecycle.LogLocation) {
	p.presenter.ReportLogLocation(ctx, location)
}
func (p quietInvocationProgress) Finish() { p.presenter.Finish() }
func (p quietInvocationProgress) Interrupting(out io.Writer, escalates, relays bool) {
	p.presenter.Interrupting(out, escalates, relays)
}

func (quietInvocationProgress) WithPrompt(read func()) { read() }

func (p *lifecyclePresentation) action(id string) (string, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, step := range p.steps {
		if step.ID == id {
			return step.Description, step.Object
		}
	}
	return "", ""
}

func planStateMarker(state string, ascii bool) string {
	switch state {
	case "failed", "unknown":
		return "!"
	case "done":
		if ascii {
			return "+"
		}
		return "✓"
	case "running":
		if ascii {
			return "..."
		}
		return "…"
	default:
		if ascii {
			return "o"
		}
		return "○"
	}
}

// lifecycleOutcomes retains durable order regardless of callback order.
func (d *display) lifecycleOutcomes(blocks []lifecycle.BlockResult) {
	positions := stepPositions(blocks)
	d.custom(func(r *displayRenderer) {
		previousStage := ""
		for _, block := range blocks {
			if block.Stage != previousStage {
				r.line(displayIndent + styleAccent(escapeDisplayLine(lifecycleStageTitle(block.Stage)), r.options))
				previousStage = block.Stage
			}
			description := fmt.Sprintf("%d. %s", positions[block.ID], block.Description)
			if block.Outcome != "" && block.Outcome != block.State {
				description += " (" + block.Outcome + ")"
			}
			if len(block.WaitsFor) != 0 {
				description += ", waiting for " + stepReferences(positions, block.WaitsFor)
			}
			r.styledParagraph(escapeDisplayLine(description), "    "+styleState(blockStatusToken(block.State), r.options)+" ", "plain")
			switch {
			case block.State == "failed" && block.Failure != nil:
				r.paragraph(block.Failure.Message, "      ", "muted")
			case (block.State == "unknown" || block.State == "running") && block.Unresolved != nil:
				r.paragraph(block.Unresolved.Reason, "      ", "muted")
			}
		}
	})
}

func stepPositions(blocks []lifecycle.BlockResult) map[string]int {
	positions := make(map[string]int, len(blocks))
	for index, block := range blocks {
		positions[block.ID] = stepPosition(block.Position, index)
	}
	return positions
}

func stepPosition(position, index int) int {
	if position > 0 {
		return position
	}
	return index + 1
}

func stepReferences(positions map[string]int, ids []string) string {
	numbers := make([]string, 0, len(ids))
	for _, id := range ids {
		if number := positions[id]; number > 0 {
			numbers = append(numbers, fmt.Sprint(number))
		}
	}
	var groups []string
	if len(numbers) != 0 {
		groups = append(groups, plural(len(numbers), "step", "steps")+" "+strings.Join(numbers, ", "))
	}
	if unlisted := len(ids) - len(numbers); unlisted > 0 {
		groups = append(groups, fmt.Sprintf("%d unlisted %s", unlisted, plural(unlisted, "step", "steps")))
	}
	return strings.Join(groups, " and ")
}

func lifecycleStageTitle(stage string) string {
	switch stage {
	case "controller":
		return "Controller"
	case "infrastructure-services":
		return "Infrastructure"
	case "substrates":
		return "Substrates"
	case "machines":
		return "Machines"
	case "add-ons":
		return "Add-ons"
	case "clusters":
		return "Clusters"
	}
	return stage
}
