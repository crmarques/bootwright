package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
)

// Both named and selected contexts follow this path. Never run apply or
// preflight here: even a preview may stage layers or populate tool caches.
func (c *command) checkContext(ctx context.Context, report *controller.Check) {
	active, err := c.Store.OptionalContext(c.context)
	if err != nil {
		report.Record("context selection", false, "unknown, stale or unreadable context", "Run bootwright context list and select a valid context with bootwright context use --name <name>.")
		return
	}
	if active.Name == "" {
		return
	}
	c.context = active.Name
	report.Context = active.Name
	release, err := active.Inspect()
	report.Record("context identity", err == nil, "context busy or identity changed", "Check the selected context and retry when its operation has finished.")
	if err != nil {
		return
	}
	defer release()
	_, err = active.Keyring()
	report.Record("context keyring", err == nil, "unable to verify the keyring", "Check access to the controller secret store and verify the recovery copy.")
	state, err := active.Records()
	report.Record("operation records", err == nil, "invalid operation records", "Preserve the records and verify the recovery archive.")
	if err != nil {
		return
	}
	op := state.Last
	pending := op != nil && !op.Complete
	var head string
	var files []desiredstate.SourceFile
	if pending {
		files, err = active.Files(ctx, op.Commit)
	} else {
		head, files, err = active.Read(ctx)
	}
	report.Record("blueprint revision", err == nil, "local revision unavailable", "Check the local blueprint repository and recorded commits.")
	if err != nil {
		return
	}
	packages, err := c.Store.Packages()
	if err != nil {
		report.Record("context packages", false, "unreadable add-on catalog", "Check catalog integrity with bootwright catalog verify.")
		return
	}
	b, err := blueprint.Resolve(ctx, files, packages)
	report.Record("blueprint", err == nil, "invalid inputs or missing add-ons", "Run bootwright validate --context "+active.Name+" and verify the add-on catalog.")
	if err != nil {
		return
	}
	if pending {
		checked := map[string]bool{}
		for _, s := range op.Plan.Steps {
			if s.Binding == nil || checked[s.Binding.ID()] {
				continue
			}
			id := s.Binding.ID()
			run, ok := b.Runs[id]
			checked[id] = true
			report.Record("package "+id, ok && b.Packages[run.Binding.Addon].Digest == s.PackageDigest, "pinned package unavailable", "Restore the reviewed package before resuming this operation.")
		}
	} else {
		p, e := plan.Build(b, nil, false)
		report.Record("context plan", e == nil, "unable to plan the local blueprint", "Review bootwright validate --context "+active.Name+".")
		if e != nil {
			return
		}
		commits, e := active.Pins(ctx, b.Objects, p, head)
		if e == nil {
			e = pinLocalContent(ctx, active, b, p, commits, state)
		}
		report.Record("local Git layers", e == nil, "missing or inconsistent local content", "Review bootwright git list --context "+active.Name+" and the selected input revisions.")
		if e != nil {
			commits = nil
		}
		op = &engine.Operation{Command: "apply", Commit: head, Plan: p, Commits: commits}
	}
	providers.CheckTools(ctx, c.Store, active, b, op, state, report.Record)
}

func (c *command) controllerReport(check controller.Check) {
	c.result = check
	if n := len(check.Failed()); n != 0 {
		c.code = 1
		c.notes = append(c.notes, diagnostic{Code: "controller.not-ready", Class: "blocked", Message: fmt.Sprintf("%d of %d readiness checks failed.", n, len(check.Items)), Next: "Follow the remedies in the report and repeat bootwright controller check."})
	}
}

func (c *command) printCheck(b *strings.Builder, v controller.Check) {
	fmt.Fprint(b, c.title("Controller readiness"))
	if v.Context != "" {
		fmt.Fprintf(b, "  context %s", plain(v.Context))
	}
	fmt.Fprintln(b)
	fmt.Fprintf(b, "  Installed  %t    Matches build  %t\n", v.Installed, v.MatchesBuild)
	if v.Installed {
		fmt.Fprintf(b, "  Build      %s\n  Runtime    %s\n", plain(v.Build), plain(v.Runtime))
	}
	fmt.Fprintln(b)
	width := lineWidth(c.Out)
	var remedies []string
	for _, item := range v.Items {
		if item.OK {
			fmt.Fprintf(b, "  %s  %s\n", c.outcomeLabel("passed"), plain(item.Item))
			continue
		}
		index := slices.Index(remedies, item.Remedy)
		if index < 0 {
			index = len(remedies)
			remedies = append(remedies, item.Remedy)
		}
		line := fmt.Sprintf("%s — %s [%d]", plain(item.Item), plain(item.Problem), index+1)
		fmt.Fprintf(b, "  %s  %s\n", c.outcomeLabel("failed"), wrap(line, width-10, 10))
	}
	if len(remedies) > 0 {
		fmt.Fprintln(b, "\n"+c.title("Remedies"))
		for i, remedy := range remedies {
			fmt.Fprintf(b, "  [%d] %s\n", i+1, wrap(plain(remedy), width-6, 6))
		}
	}
}
