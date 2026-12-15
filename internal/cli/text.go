package cli

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/addons"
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
	case "done", "present", "unchanged", "pass", "passed", "verified", "ready", "current":
		style = success
	case "failed", "blocked", "unknown", "expired", "missing", "fail":
		style = failure
	case "waiting", "expires-soon", "unverified", "incomplete":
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
	b.WriteString("  " + c.title("Plan"))
	if c.context != "" {
		fmt.Fprintf(b, "  context %s", plain(c.context))
	}
	b.WriteByte('\n')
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
		c.fields(b, 4, field{"ID", plain(op.ID)}, field{"Command", plain(op.Command)}, field{"Account", plain(op.Account)}, field{"Complete", yesNo(op.Complete)}, field{"Busy", yesNo(v["operationLockHeld"].(bool))})
		for _, repo := range slices.Sorted(maps.Keys(op.Commits)) {
			fmt.Fprintf(b, "    %s  %s\n", plain(repo), plain(op.Commits[repo]))
		}
	} else {
		b.WriteString("\n  No recorded operation.\n")
	}
	if s.Checkpoint != nil {
		fmt.Fprintf(b, "\n  Checkpoint  %s  %s\n", plain(s.Checkpoint.ID), s.Checkpoint.Ended.Format(time.RFC3339))
	}
	if p, ok := v["recoveryRequired"].(*workspace.Point); ok {
		fmt.Fprintf(b, "\n  Recovery held  %s  %s\n    Controller  %s\n    Review  %s\n", plain(p.ID), plain(p.Activation), plain(v["controller"].(string)), plain(v["controllerReviewFile"].(string)))
		for _, gap := range p.Gaps {
			fmt.Fprintf(b, "    Gap  %s\n", plain(gap))
		}
	}
	if s.Replacement != nil {
		fmt.Fprintf(b, "\n  Replacement pending  %s\n", plain(s.Replacement.Cluster))
	}
	if s.Rotation != nil {
		b.WriteString("\n  Credential rotation pending.\n")
	}
	objects := map[string]string{}
	for _, r := range s.Records {
		objects[r.Object] = combinedOutcome(objects[r.Object], r.Outcome)
	}
	if len(objects) > 0 {
		fmt.Fprintf(b, "\n  %s  %d\n", c.title("Objects"), len(objects))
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
	switch v := result.(type) {
	case copyCheck:
		c.headline(b, "Git check", c.code)
		if len(v.Commits) > 0 {
			gap(b)
			var rows [][]string
			for _, name := range slices.Sorted(maps.Keys(v.Commits)) {
				rows = append(rows, []string{name, v.Sources[name], v.Commits[name]})
			}
			c.table(b, []string{"Repository", "Source", "Commit"}, rows, -1)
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
	case []workspace.OperationSummary:
		var rows [][]string
		for _, op := range v {
			status := "incomplete"
			if op.Complete {
				status = "done"
			}
			rows = append(rows, []string{op.ID, op.Started.UTC().Format(time.RFC3339), op.Command, status, op.Account})
		}
		if len(rows) == 0 {
			c.section(b, "No recorded operations.")
		} else {
			c.table(b, []string{"Operation", "Started", "Command", "Status", "Account"}, rows, 3)
		}
		return nil
	case []workspace.Entry:
		var rows [][]string
		for _, e := range v {
			rows = append(rows, []string{e.Name, yesNo(e.Current), e.ID, yesNo(e.Keyring), e.Head})
		}
		if len(rows) == 0 {
			c.section(b, "No contexts. Run bootwright context init --help to create one.")
		} else {
			c.table(b, []string{"Name", "Current", "ID", "Keyring readable", "Head"}, rows, -1)
		}
		return nil
	case []workspace.Artifact:
		var rows [][]string
		for _, a := range v {
			rows = append(rows, []string{a.Name, fmt.Sprint(a.Size), a.Digest, a.Origin})
		}
		if len(rows) == 0 {
			c.section(b, "No artifacts.")
		} else {
			c.table(b, []string{"Name", "Bytes", "Digest", "Origin"}, rows, -1)
		}
		return nil
	case []addons.Package:
		var rows [][]string
		for _, p := range v {
			rows = append(rows, []string{p.Ref.Name, p.Ref.Version, fmt.Sprint(p.Size), p.Digest})
		}
		if len(rows) == 0 {
			c.section(b, "No add-ons.")
		} else {
			c.table(b, []string{"Name", "Version", "Bytes", "Digest"}, rows, -1)
		}
		return nil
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
				b.WriteString("\n    Use --observe to include native observations.\n")
			}
			return nil
		case "secret list":
			c.secretRows(b, v)
			return nil
		case "git list":
			for _, row := range v["repositories"].([]map[string]string) {
				gap(b)
				fmt.Fprintf(b, "  %s  %s  %s\n", c.style(c.Out, identity, plain(row["name"])), plain(row["branch"]), c.outcomeLabel(row["state"]))
				var fields []field
				for _, k := range []string{"server", "head", "applied", "compatible", "lastSync", "lastFailure"} {
					if row[k] != "" {
						fields = append(fields, field{fieldLabel(k), plain(row[k])})
					}
				}
				c.fields(b, 4, fields...)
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
				fmt.Fprintf(b, "    %s  %s\n", plain(o.Kind+"/"+o.Name), c.outcomeLabel(o.Outcome))
			}
			return nil
		}
		if c.path == "get" {
			list := v["objects"].([]map[string]any)
			fmt.Fprintf(b, "  %s  %s\n", c.title("Blueprint"), plain(v["commit"].(string)))
			for _, item := range list {
				fmt.Fprintf(b, "    %s  %s\n", plain(fmt.Sprint(item["kind"], "/", item["name"])), c.outcomeLabel(item["outcome"].(string)))
			}
			if len(list) == 0 {
				b.WriteString("    No matching objects.\n")
			}
			return nil
		}
		if c.path == "validate" && !c.effective {
			c.headline(b, "Valid  "+quantity(v["count"].(int), "object")+"  "+plain(v["input"].(string)), 0)
			if runs, ok := v["bindings"].([]api.BindingPlan); ok && len(runs) > 0 {
				gap(b)
				var rows [][]string
				for _, run := range runs {
					rows = append(rows, []string{run.BindingRef, string(run.TargetKind) + "/" + run.TargetName, run.Delivery, run.RepositoryRef})
				}
				c.table(b, []string{"Binding", "Target", "Delivery", "Repository"}, rows, -1)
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
	return b.String(), nil
}

func (c *command) previewText(preview any) error {
	if c.output != "text" {
		return nil
	}
	text, err := c.render(preview)
	if err != nil {
		return err
	}
	c.shown = text
	_, err = io.WriteString(c.Out, text)
	return err
}

func (c *command) printResult() error {
	text, err := c.render(c.result)
	if err != nil {
		return err
	}
	var b strings.Builder
	if c.finished && c.operationInfo != nil && c.operationInfo.ID != "" {
		c.fields(&b, 4, field{"Operation", plain(c.operationInfo.ID)})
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
	if c.finished && (c.verb() == "apply" || c.verb() == "destroy" || c.verb() == "forget") {
		gap(&b)
		c.next(&b, c.nextCommand())
	}
	if b.Len() == 0 {
		return nil
	}
	if c.shown != "" || c.progressShown {
		if _, err = io.WriteString(c.Out, "\n"); err != nil {
			return err
		}
	}
	_, err = io.WriteString(c.Out, b.String())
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

// Only display an event after its durable write, using the same facts as logs.
// A broken output stream must not change the recorded outcome of a step.
func (c *command) recordProgress(active workspace.Context) func(*engine.State) error {
	if c.output != "text" || c.dry {
		return active.Save
	}
	var last workspace.Event
	return func(state *engine.State) error {
		event, err := active.SaveWithEvent(state)
		if err != nil {
			return err
		}
		if event.Step != "" && (event.Outcome != last.Outcome || event.Step != last.Step) {
			if last.Step == "" {
				if c.shown != "" {
					fmt.Fprintln(c.Out)
				}
				fmt.Fprintln(c.Out, "  "+c.title("Progress"))
				c.progressShown = true
			}
			fmt.Fprintf(c.Out, "    %s   %s\n", c.outcomeLabel("["+strings.ToUpper(event.Outcome)+"]"), plain(event.Step))
			last = event
		}
		return nil
	}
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

func (c *command) secretRows(b *strings.Builder, v map[string]any) {
	key := "secrets"
	headers := []string{"Name", "Status", "Type", "Parts", "Expiry", "Expires"}
	if c.produced {
		key = "produced"
		headers = []string{"Object", "Version", "Parts"}
	}
	var rows [][]string
	for _, row := range v[key].([]map[string]any) {
		parts, _ := row["parts"].([]string)
		if c.produced {
			rows = append(rows, []string{row["object"].(string), row["version"].(string), strings.Join(parts, ",")})
			continue
		}
		expiry, _ := row["expiry"].(string)
		var expires string
		if at, ok := row["expires"].(time.Time); ok {
			expires = at.Format(time.RFC3339)
		}
		rows = append(rows, []string{row["name"].(string), row["status"].(string), fmt.Sprint(row["type"]), strings.Join(parts, ","), expiry, expires})
	}
	if len(rows) == 0 {
		c.section(b, "No matching credentials.")
		return
	}
	state := 1
	if c.produced {
		state = -1
	}
	c.table(b, headers, rows, state)
}
