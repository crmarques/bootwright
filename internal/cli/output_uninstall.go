package cli

import (
	"context"
	"io"
	"strings"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
)

var _ prerequisites.UninstallPresenter = (*ControllerPresenter)(nil)

const controllerUninstallHeadline = "Controller uninstall"

type uninstallPresentation struct {
	Outcome  string                        `json:"outcome"`
	Packages []string                      `json:"packages"`
	Paths    []string                      `json:"paths"`
	Kept     []string                      `json:"kept"`
	Actions  []uninstallActionPresentation `json:"actions,omitempty"`
}

type uninstallActionPresentation struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Items       []string `json:"items"`
}

func (uninstallPresentation) resultKind() string { return "Uninstall" }

func (p *ControllerPresenter) PresentUninstallPlan(ctx context.Context, plan prerequisites.UninstallPlan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p == nil || p.progress.out == nil || len(plan.Actions) == 0 {
		return &controllerOutputFailure{}
	}
	if err := writeUninstallPlan(p.progress.out, plan); err != nil {
		return &controllerOutputFailure{}
	}
	p.headline = true
	return nil
}

func writeUninstallPlan(out io.Writer, plan prerequisites.UninstallPlan) error {
	var text display
	text.headline("", controllerUninstallHeadline)
	if plan.Preview != nil {
		text.section("dnf preview")
		text.verbatim(previewLines(plan.Preview))
	}
	text.section("Planned changes")
	actions := make([]step, 0, len(plan.Actions))
	for _, action := range plan.Actions {
		actions = append(actions, step{Text: action.ID + ": " + action.Text})
	}
	text.steps(actions)
	text.section("Stays on this host")
	text.lines(displayLines(plan.Kept))
	return text.writeTo(out)
}

func (p *ControllerPresenter) RemovalOutput() prerequisites.RunOutput {
	if p == nil || p.progress.out == nil {
		return io.Discard
	}
	return escapedLines{out: p.progress.out}
}

type escapedLines struct{ out io.Writer }

func (w escapedLines) Write(p []byte) (int, error) {
	lines := strings.Split(string(p), "\n")
	for index, line := range lines {
		lines[index] = escapeDisplayLine(line)
	}
	if _, err := io.WriteString(w.out, strings.Join(lines, "\n")); err != nil {
		return 0, err
	}
	return len(p), nil
}

func validUninstall(result *prerequisites.UninstallResult) bool {
	return result != nil && (result.Outcome == "removed" || result.Outcome == "unchanged" || result.Outcome == "planned" && result.Plan != nil)
}

func displayUninstall(result *prerequisites.UninstallResult) uninstallPresentation {
	shown := uninstallPresentation{Outcome: escapeDisplayLine(result.Outcome), Packages: displayLines(result.Packages),
		Paths: displayLines(result.Paths), Kept: displayLines(result.Kept)}
	if result.Plan != nil {
		for _, action := range result.Plan.Actions {
			shown.Actions = append(shown.Actions, uninstallActionPresentation{ID: action.ID, Description: escapeDisplayLine(action.Text), Items: displayLines(action.Items)})
		}
	}
	return shown
}

func writeUninstall(out io.Writer, result *prerequisites.UninstallResult) error {
	if result.Plan != nil {
		return writeUninstallPlan(out, *result.Plan)
	}
	var text display
	if result.Outcome == "unchanged" {
		text.headline("OK", controllerUninstallHeadline)
		text.section("")
		text.lines([]string{"Nothing to do."})
		return text.writeTo(out)
	}
	shown := displayUninstall(result)
	text.headline("OK", "Controller uninstalled from this host")
	if len(shown.Packages) != 0 {
		text.section("Removed host packages")
		text.lines(shown.Packages)
	}
	if len(shown.Paths) != 0 {
		text.section("Removed paths")
		text.lines(shown.Paths)
	}
	if len(shown.Kept) != 0 {
		text.section("Kept")
		text.lines(shown.Kept)
	}
	return text.writeTo(out)
}
