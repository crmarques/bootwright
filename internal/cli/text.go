package cli

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
	"github.com/crmarques/bootwright/specs"
)

func (c *command) title(label string) string { return c.style(c.Out, accent, label) }
func (c *command) outcomeLabel(value string) string {
	style := accent
	switch strings.ToLower(strings.Trim(value, "[]")) {
	case "done", "in-sync", "unexpired", "present", "unchanged", "pass", "passed", "verified", "ready", "current":
		style = success
	case "stopped", "failed", "diverged", "lost", "unreachable", "blocked", "unknown", "expired", "missing", "fail":
		style = failure
	case "waiting", "ahead", "behind", "expires-soon", "unverified", "incomplete":
		style = attention
	}
	return c.style(c.Out, style, plain(value))
}

func quantity(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func (c *command) textPlan(b *strings.Builder, values map[string]any, p *reviewPlan) error {
	title := "Plan"
	if c.context != "" {
		title += "  context " + plain(c.context)
	}
	c.section(b, title)
	counts := map[string]int{}
	for _, o := range p.Objects {
		for _, step := range o.Steps {
			counts[step.Decision]++
		}
	}
	fmt.Fprintf(b, "    %s", quantity(len(p.Objects), "object"))
	for _, k := range slices.Sorted(maps.Keys(counts)) {
		fmt.Fprintf(b, "  %d %s", counts[k], c.outcomeLabel(k))
	}
	b.WriteByte('\n')
	rest := maps.Clone(values)
	delete(rest, "plan")
	delete(rest, "acceptanceId")
	delete(rest, "inputChanges")
	delete(rest, "selections")
	if rows, ok := values["selections"].([]api.SelectionReport); ok {
		c.textSelections(b, rows, true)
	}
	if rest["continuation"] == false {
		delete(rest, "continuation")
	}
	if files, ok := rest["seedFiles"].(map[string][]string); ok && len(files) > 0 {
		delete(rest, "seedFiles")
		c.section(b, "Initial Git files")
		for _, repo := range slices.Sorted(maps.Keys(files)) {
			fmt.Fprintf(b, "    %s  %s\n", plain(repo), quantity(len(files[repo]), "file"))
		}
	}
	if len(rest) > 0 {
		gap(b)
		if err := c.details(b, rest); err != nil {
			return err
		}
	}
	c.section(b, "Steps")
	if len(p.Objects) == 0 {
		b.WriteString("    No steps.\n")
	}
	for _, obj := range p.Objects {
		fmt.Fprintf(b, "    %s\n", c.style(c.Out, identity, plain(obj.Kind+"/"+obj.Name)))
		for _, step := range obj.Steps {
			name := step.Name
			if step.Binding != nil && step.Binding.BindingRef != obj.Name {
				name = step.Binding.BindingRef + "/" + name
			}
			if step.Target != "" && step.Target != step.Object {
				name += " on " + step.Target
			}
			fmt.Fprintf(b, "      %s  %s", plain(name), c.outcomeLabel(step.Decision))
			for _, detail := range []string{step.Reason, step.Note, step.Pin} {
				if detail != "" {
					fmt.Fprintf(b, "  %s", plain(detail))
				}
			}
			b.WriteByte('\n')
			if step.Progress != nil {
				fmt.Fprintf(b, "        %s\n", plain(step.Progress.Error()))
			}
			contentLine(b, "Application", step.Application)
			contentLine(b, "Candidate", step.Candidate)
		}
	}
	if files, ok := values["seedFiles"].(map[string][]string); ok && len(files) > 0 {
		fmt.Fprintln(b, "    For all file paths, digests and dependencies, repeat the preview with -o json.")
	}
	if changes, ok := values["inputChanges"].([]inputChange); ok {
		c.textChanges(b, changes)
	}
	if len(p.Effects) > 0 {
		c.section(b, "Sensitive effects")
		if err := c.details(b, p.Effects); err != nil {
			return err
		}
	}
	return nil
}

func contentLine(b *strings.Builder, label string, v *plan.Content) {
	if v == nil {
		return
	}
	status := "new"
	if v.Existing {
		status = "existing"
	}
	if v.Edited {
		status += " modified"
	}
	if v.Pending {
		status += " pending"
	}
	fmt.Fprintf(b, "        %s  %s  %s  %s\n", label, plain(v.Path), plain(v.Renderer), status)
}

func (c *command) textStatus(b *strings.Builder, v map[string]any, s *engine.State) {
	active := v["context"].(workspace.Context)
	backup := v["recoverable"].(workspace.BackupStatus)
	c.section(b, "Context  "+plain(active.Name))
	c.fields(b, 4, field{"ID", plain(active.ID)})
	heads := v["desired"].(map[string]workspace.RepositoryStatus)
	c.section(b, "Local repositories")
	for _, name := range slices.Sorted(maps.Keys(heads)) {
		r := heads[name]
		fmt.Fprintf(b, "    %s  %s  last sync: %s", c.style(c.Out, identity, plain(name)), plain(r.Head), plain(r.SyncState))
		if !r.LastSync.IsZero() {
			fmt.Fprintf(b, "  %s", r.LastSync.Format(time.RFC3339))
		}
		b.WriteByte('\n')
		if !r.LastFailure.IsZero() {
			fmt.Fprintf(b, "      Last failure  %s\n", r.LastFailure.Format(time.RFC3339))
		}
		if r.Applied != "" {
			delta := "diverged"
			if r.CommitsAfter != nil {
				delta = quantity(*r.CommitsAfter, "commit") + " after"
			}
			fmt.Fprintf(b, "      Applied  %s  %s\n", plain(r.Applied), delta)
		}
		if r.Compatible != "" {
			fmt.Fprintf(b, "      Compatible  %s\n", plain(r.Compatible))
		}
	}
	if op := s.Last; op != nil {
		c.section(b, "Operation")
		fields := []field{{"ID", plain(op.ID)}, {"Command", plain(op.Command)}, {"Account", plain(op.Account)}, {"Complete", yesNo(op.Complete)}, {"Busy", yesNo(v["operationLockHeld"].(bool))}}
		c.fields(b, 4, append(fields, c.logFields(c.Out, nil)...)...)
		for _, repo := range slices.Sorted(maps.Keys(op.Commits)) {
			fmt.Fprintf(b, "    %s  %s\n", plain(repo), plain(op.Commits[repo]))
		}
	} else {
		gap(b)
		b.WriteString("  No recorded operation.\n")
	}
	if s.Checkpoint != nil {
		fmt.Fprintf(b, "\n  Checkpoint  %s  %s\n", plain(s.Checkpoint.ID), s.Checkpoint.Ended.Format(time.RFC3339))
	}
	if p, ok := v["recoveryRequired"].(*workspace.Point); ok {
		c.section(b, "Recovery held  "+plain(p.ID)+"  "+plain(p.Activation))
		fmt.Fprintf(b, "    Controller  %s\n    Review  %s\n", plain(v["controller"].(string)), plain(v["controllerReviewFile"].(string)))
		for _, gap := range p.Gaps {
			fmt.Fprintf(b, "    Gap  %s\n", plain(gap))
		}
	}
	if s.OpenIntents().HasReplacement() {
		fmt.Fprintf(b, "\n  Replacement pending  %s\n", plain(s.OpenIntents().Replacement().Cluster))
	}
	if s.OpenIntents().HasRotation() {
		b.WriteString("\n  Credential rotation pending.\n")
	}
	objects := map[string]string{}
	for _, r := range s.Records {
		objects[r.Object] = combinedOutcome(objects[r.Object], r.Outcome)
	}
	if len(objects) > 0 {
		c.section(b, fmt.Sprintf("Objects  %d", len(objects)))
		for _, key := range slices.Sorted(maps.Keys(objects)) {
			fmt.Fprintf(b, "    %s  %s\n", plain(key), c.outcomeLabel(objects[key]))
		}
	}
	c.section(b, "Backup")
	c.fields(b, 4, field{"Due", yesNo(backup.Due)}, field{"Independently verified", yesNo(backup.Independent)})
	if backup.Point.ID != "" {
		fmt.Fprintf(b, "    %s  %s\n", plain(backup.Point.ID), backup.Point.Created.Format(time.RFC3339))
		if checked := backup.Point.GitOpsChecked; !checked.IsZero() {
			fmt.Fprintf(b, "    GitOps checked  %s\n", checked.Format(time.RFC3339))
		}
		for _, gap := range backup.Point.Gaps {
			fmt.Fprintf(b, "    Gap  %s\n", plain(gap))
		}
	} else {
		b.WriteString("    No recorded recovery point.\n")
	}
	if last := backup.LatestCopy; last != nil {
		fmt.Fprintf(b, "    Latest independent point  %s  captured %s  verified %s\n", plain(last.Copy.ID), last.Captured.Format(time.RFC3339), last.Copy.Verified.Format(time.RFC3339))
		for _, gap := range last.Gaps {
			fmt.Fprintf(b, "    Copy gap  %s\n", plain(gap))
		}
		if r := last.Rehearsal; r != nil {
			fmt.Fprintf(b, "    Rehearsal  %s  %s\n", plain(r.Result), r.Tested.Format(time.RFC3339))
			for _, gap := range r.Gaps {
				fmt.Fprintf(b, "    Gap  %s\n", plain(gap))
			}
		} else {
			b.WriteString("    Rehearsal unknown for this point.\n")
		}
	} else {
		b.WriteString("    No verified independent copy on record.\n")
	}
	gap(b)
	c.fields(b, 4, field{"Details", c.style(c.Out, "1", "bootwright status --context "+plain(active.Name)+" -o json")}, field{"Next", c.style(c.Out, "1", plain(v["next"].(string)))})
}

func (c *command) body(b *strings.Builder, result any) error {
	if c.path == "get" || strings.HasSuffix(c.path, " list") {
		c.textList(b, result)
		return nil
	}
	switch v := result.(type) {
	case copyCheck:
		c.headline(b, "Git check", c.code)
		if len(v.Commits) > 0 {
			gap(b)
			var rows [][]string
			for _, name := range slices.Sorted(maps.Keys(v.Commits)) {
				rows = append(rows, []string{name, v.Sources[name], v.Commits[name]})
			}
			c.table(b, []string{"Repository", "Source", "Commit"}, rows)
		}
		if v.plan != nil {
			checks := v.Checks
			c.section(b, "Readiness")
			c.fields(b, 4, field{"Candidate", c.outcomeLabel(checks.Readiness.Candidate)}, field{"Live", c.outcomeLabel(checks.Readiness.Live)}, field{"Recovery", c.outcomeLabel(checks.Readiness.Recovery)}, field{"Rendered", fmt.Sprint(checks.Rendered)}, field{"Findings", fmt.Sprint(len(checks.Failures))})
			if len(checks.Failures) > 0 {
				c.section(b, "Findings")
				for _, item := range checks.Failures {
					fmt.Fprintf(b, "    %s  %s\n      %s\n", c.style(c.Out, identity, plain(item.Step)), plain(item.Level), wrap(plain(item.Reason), lineWidth(c.Out)-6, 6))
				}
			}
			evidence := map[string]any{}
			if len(checks.Differences) > 0 {
				evidence["differences"] = checks.Differences
			}
			if len(checks.Installed) > 0 {
				evidence["installed"] = checks.Installed
			}
			if len(checks.Releases) > 0 {
				evidence["releases"] = checks.Releases
			}
			if len(checks.Renders) > 0 {
				evidence["renders"] = checks.Renders
			}
			if len(checks.Tools) > 0 {
				evidence["tools"] = checks.Tools
			}
			if len(evidence) > 0 {
				return c.details(b, evidence)
			}
		}
		return nil
	case providers.Preparation:
		c.printPreparation(b, v)
		return nil
	case controller.Check:
		c.printCheck(b, v)
		return nil
	case nil:
		return nil
	case specs.Diagnostic:
		c.section(b, plain(v.Code)+"  "+plain(v.Class))
		for _, pair := range []field{{"When", v.When}, {"Action", v.Action}} {
			c.section(b, pair.label)
			fmt.Fprintf(b, "    %s\n", wrap(plain(prose(pair.value)), lineWidth(c.Out)-4, 4))
		}
		return nil
	case workspace.Context:
		if c.path == "context init" {
			c.headline(b, "Context initialized", 0)
			gap(b)
		}
		fields := []field{{"Name", plain(v.Name)}, {"ID", plain(v.ID)}}
		if c.path == "context init" {
			next := "bootwright controller check --context " + plain(v.Name)
			fields = append(fields, field{"Current", yesNo(c.makeDefault)}, field{"Next", c.style(c.Out, "1", next)})
		}
		c.fields(b, 4, fields...)
		return nil
	case map[string]string:
		switch c.path {
		case "version":
			c.fields(b, 4, field{"Bootwright", plain(v["version"])}, field{"Commit", plain(v["build"])}, field{"Source", plain(v["source"])}, field{"API", plain(v["apiVersion"])})
			return nil
		case "context use":
			c.headline(b, "Current context selected", 0)
			gap(b)
			c.fields(b, 4, field{"Name", plain(v["current"])}, field{"Next", c.style(c.Out, "1", "bootwright controller check --context "+plain(v["current"]))})
			return nil
		}
	case map[string]any:
		switch c.path {
		case "controller status":
			c.section(b, "Controller installation")
			if err := c.details(b, v["controller"]); err != nil {
				return err
			}
			gap(b)
			c.next(b, "bootwright controller check")
			return nil
		case "context show":
			active, ok := v["context"].(workspace.Context)
			if ok {
				c.section(b, "Context  "+plain(active.Name))
				c.fields(b, 4, field{"ID", plain(active.ID)}, field{"Managed records", fmt.Sprint(v["managedRecords"])}, field{"Other records", fmt.Sprint(v["otherRecords"])})
				return c.details(b, map[string]any{"repositories": v["repositories"]})
			}
		case "machine bmc info":
			c.printBMCInfo(b, v["machines"].([]providers.BMCInfo))
			return nil
		case "machine check":
			if machines, ok := v["machines"].([]providers.MachineState); ok && len(machines) > 1 {
				c.headline(b, "Machine check", c.code)
				var rows [][]string
				for _, m := range machines {
					rows = append(rows, []string{plain(m.Name), plain(m.Power), plain(m.Media)})
				}
				c.table(b, []string{"Machine", "Power", "Media"}, rows)
				return nil
			}
		case "preflight":
			counts := v["counts"].(map[string]int)
			code := c.code
			if code == 0 && counts["unverified"] > 0 {
				code = 4
			}
			c.headline(b, fmt.Sprintf("Preflight  %s  %d passed  %d unverified  %d blocked", v["mode"], counts["passed"], counts["unverified"], counts["blocked"]), code)
			for _, row := range v["checks"].([]map[string]string) {
				if row["status"] == "passed" && row["reason"] == "" && row["note"] == "" {
					continue
				}
				fmt.Fprintf(b, "    %s  %s", c.outcomeLabel(row["status"]), plain(row["step"]))
				for _, msg := range []string{row["reason"], row["note"]} {
					if msg != "" {
						fmt.Fprintf(b, "  %s", plain(msg))
					}
				}
				b.WriteByte('\n')
			}
			if !c.observe && counts["unverified"] > 0 {
				gap(b)
				b.WriteString("    Use --observe to include native observations.\n")
			}
			return nil
		case "git log":
			c.section(b, plain(c.name))
			marks := v["marks"].(map[string]string)
			for _, k := range slices.Sorted(maps.Keys(marks)) {
				fmt.Fprintf(b, "    %s  %s\n", plain(k), plain(marks[k]))
			}
			entries := v["commits"].([]string)
			if len(entries) == 0 {
				b.WriteString("    No matching commits.\n")
			}
			for _, entry := range entries {
				fmt.Fprintln(b, "    "+plain(entry))
			}
			return nil
		}
		if p, ok := v["plan"].(*reviewPlan); ok {
			return c.textPlan(b, v, p)
		}
		if state, ok := v["state"].(*engine.State); ok && c.path == "status" {
			c.textStatus(b, v, state)
			return nil
		}
		if list, ok := v["objects"].([]objectResult); ok {
			c.headline(b, "Result  "+quantity(len(list), "object"), c.code)
			for _, o := range list {
				fmt.Fprintf(b, "    %s  %s\n", c.style(c.Out, identity, plain(o.Kind+"/"+o.Name)), c.outcomeLabel(o.Outcome))
			}
			return nil
		}
		if c.path == "validate" && !c.effective && !c.portable {
			c.headline(b, "Valid  "+quantity(v["count"].(int), "object")+"  "+plain(v["input"].(string)), 0)
			if disks, ok := v["physicalOSDisks"].(map[string]int); ok {
				fmt.Fprintf(b, "    Physical OS disks  %d overwrite, %d requireBlank\n", disks["overwrite"], disks["requireBlank"])
			}
			if rows, ok := v["selections"].([]api.SelectionReport); ok {
				c.textSelections(b, rows, false)
			}
			if runs, ok := v["bindings"].([]api.BindingPlan); ok && len(runs) > 0 {
				gap(b)
				var rows [][]string
				for _, run := range runs {
					rows = append(rows, []string{run.BindingRef, string(run.TargetKind) + "/" + run.TargetName, run.Delivery, run.RepositoryRef})
				}
				c.table(b, []string{"Binding", "Target", "Delivery", "Repository"}, rows)
			}
			return nil
		}
		if events, ok := v["events"].([]workspace.Event); ok {
			for _, e := range events {
				b.WriteString(c.eventLine(e))
			}
			if len(events) == 0 {
				b.WriteString("  No recorded events.\n")
			}
			return nil
		}
		if _, ok := v["acceptanceId"]; ok {
			v = maps.Clone(v)
			delete(v, "acceptanceId")
			result = v
		}
	}
	label := fieldLabel(c.path)
	if c.dry {
		c.headline(b, label+" preview", 4)
	} else if c.path == "catalog verify" {
		c.headline(b, label, c.code)
	} else {
		c.section(b, label)
	}
	return c.details(b, result)
}

func (c *command) render(result any) (string, error) {
	var b strings.Builder
	if err := c.body(&b, result); err != nil {
		return "", err
	}
	if values, ok := result.(map[string]any); ok {
		if id, ok := values["acceptanceId"].(string); ok {
			gap(&b)
			c.fields(&b, 4, field{"Acceptance ID", plain(id)})
		}
	}
	return blockText(&b), nil
}

func (c *command) previewText(preview any) error {
	if c.output != "text" {
		return nil
	}
	text, err := c.render(preview)
	if err != nil {
		return err
	}
	previous := c.shown != "" || c.progressShown
	c.shown = text
	c.progressShown = false
	if previous && text != "" {
		text = "\n" + text
	}
	_, err = io.WriteString(c.Out, text)
	return err
}

func (c *command) printResult(afterDiagnostic bool) error {
	text, err := c.render(c.result)
	if err != nil {
		return err
	}
	var b strings.Builder
	if c.finished && c.operationInfo != nil && c.operationInfo.ID != "" {
		c.fields(&b, 4, field{"Operation", plain(c.operationInfo.ID)})
	}
	if c.path == "machine enroll" && c.shown != "" {
		result, _ := c.result.(map[string]any)
		if machines, ok := result["machines"].([]map[string]any); ok {
			var rows [][]string
			for _, m := range machines {
				state := "not started"
				if verified, started := m["verified"].(bool); started {
					state = "failed"
					if verified {
						state = "verified"
					}
				}
				rows = append(rows, []string{plain(m["machine"].(string)), plain(m["account"].(string)), state})
			}
			c.table(&b, []string{"Machine", "Account", "Lifecycle login"}, rows)
		} else if result["verified"] == true {
			message := "Lifecycle login verified for " + plain(result["machine"].(string))
			if result["alreadyReady"] == true {
				message += " (already enrolled)"
			}
			c.headline(&b, message, 0)
		}
		text = ""
	}
	if text != "" && text != c.shown {
		gap(&b)
		b.WriteString(text)
	}
	if c.shown != "" && text == c.shown && c.code == 0 && !c.finished && !c.dry {
		c.headline(&b, fieldLabel(c.path)+" completed", 0)
	}
	if c.dry && c.path != "preflight" {
		c.headline(&b, "Dry run. Nothing changed.", 4)
	}
	var footer []field
	if c.code == 0 && c.path != "status" {
		footer = c.logFields(c.Out, nil)
	}
	if c.finished && (c.verb() == "apply" || c.verb() == "destroy" || c.verb() == "forget") {
		footer = append(footer, field{"Next", c.style(c.Out, "1", c.nextCommand())})
	}
	if len(footer) > 0 {
		gap(&b)
		c.fields(&b, 4, footer...)
	}
	if b.Len() == 0 {
		return nil
	}
	if afterDiagnostic || c.shown != "" || c.progressShown {
		if _, err = io.WriteString(c.Out, "\n"); err != nil {
			return err
		}
	}
	_, err = io.WriteString(c.Out, blockText(&b))
	return err
}

func (c *command) eventLine(e workspace.Event) string {
	step := ""
	if e.Step != "" {
		step = plain(e.Step) + "  "
	}
	return fmt.Sprintf("  %s  %s  %s%s\n", e.Time.Format(time.RFC3339), plain(e.Operation), step, c.outcomeLabel(e.Outcome))
}

func (c *command) promptScope() string {
	var parts []string
	if v, ok := c.result.(map[string]any); ok {
		if p, ok := v["plan"].(*reviewPlan); ok {
			for _, obj := range p.Objects {
				parts = append(parts, obj.Kind+"/"+obj.Name)
			}
		}
	}
	if len(parts) == 0 && c.path == "machine enroll" && c.selector != "" {
		parts = append(parts, "machines matching "+c.selector)
	}
	if len(parts) == 0 && c.selector != "" {
		parts = append(parts, "labels matching "+c.selector)
	}
	if len(parts) == 0 && c.name != "" {
		parts = append(parts, c.name)
	}
	scope := ""
	if len(parts) > 0 {
		scope = " for " + plain(strings.Join(parts, ", "))
	}
	if c.context != "" {
		scope += " in context " + plain(c.context)
	}
	return scope
}

func (c *command) nextCommand() string {
	if c.code == 0 {
		if result, ok := c.result.(map[string]any); ok {
			if next, ok := result["next"].(string); ok {
				return next
			}
		}
		return "none"
	}
	args := "bootwright " + c.path
	if c.context != "" {
		args += " --context " + plain(c.context)
	}
	if c.recoverPoint != "" {
		return args + " --point " + plain(c.recoverPoint) + " --dry-run"
	}
	if c.expectedOperation != "" && c.operationInfo != nil && c.operationInfo.ID != "" {
		return "bootwright operation resume --context " + plain(c.context) + " --id " + plain(c.operationInfo.ID) + " --dry-run"
	}
	if c.rotationSecret != "" {
		return args + " --name " + plain(c.rotationSecret) + " --dry-run"
	}
	if c.all {
		args += " --all"
	}
	if c.undeclared {
		args += " --undeclared"
	}
	if c.bindings {
		args += " --with-bindings"
	}
	for _, item := range []struct{ flag, value string }{
		{"kind", c.kind}, {"name", c.name}, {"selector", c.selector}, {"target", c.target}, {"disposition", c.disposition}, {"release-rebuild", c.releaseRebuild},
	} {
		if item.value == "" {
			continue
		}
		value := plain(item.value)
		if strings.ContainsAny(value, " \t!()'\"$&*;<>?`|\\") {
			value = "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
		}
		args += " --" + item.flag + " " + value
	}
	return args + " --dry-run"
}

func (c *command) textSelections(b *strings.Builder, rows []api.SelectionReport, preview bool) {
	var lines [][]string
	for _, r := range rows {
		if !preview && r.Field == "spec.targets" && len(r.Targets) > 0 {
			continue
		}
		targets := strings.Join(r.Targets, ", ")
		if targets == "" {
			targets = "(none)"
		}
		var info []string
		if r.ActiveHub != "" {
			info = append(info, "hub "+r.ActiveHub)
		}
		for _, target := range r.Targets {
			if dest := r.Destinations[target]; dest != "" && dest != target {
				info = append(info, target+" -> "+dest)
			}
		}
		if len(r.Added) > 0 {
			info = append(info, "added "+strings.Join(r.Added, ", "))
		}
		if len(r.Removed) > 0 {
			info = append(info, "removed "+strings.Join(r.Removed, ", "))
		}
		if r.PreviousAccess != nil {
			info = append(info, "grant changed")
		}
		if r.PreviousHub != "" {
			info = append(info, "previous hub "+r.PreviousHub)
		}
		if len(r.PreviousDestinations) > 0 {
			info = append(info, "destinations changed")
		}
		lines = append(lines, []string{r.Source, r.Field, targets, strings.Join(info, ", ")})
	}
	if len(lines) > 0 {
		c.section(b, "Blueprint selections")
		c.table(b, []string{"Source", "Field", "Targets", "Routing and changes"}, lines)
	}
}
