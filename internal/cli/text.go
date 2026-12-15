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
	"github.com/crmarques/bootwright/internal/workspace"
	"github.com/crmarques/bootwright/specs"
)

func (c *command) title(label string) string { return c.style(c.Out, "1", label) }
func (c *command) outcomeLabel(value string) string {
	style := "36"
	switch value {
	case "done", "present", "unchanged", "passed":
		style = "32"
	case "failed", "blocked", "unknown", "expired":
		style = "1;31"
	case "waiting", "expires-soon", "unverified":
		style = "33"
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
	b.WriteString(c.title("Plan"))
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
	fmt.Fprintf(b, "  %s", quantity(len(p.Objects), "object"))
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
	if files, ok := rest["seedFiles"].(map[string][]string); ok {
		delete(rest, "seedFiles")
		fmt.Fprintln(b, c.title("Initial Git files"))
		for _, repo := range slices.Sorted(maps.Keys(files)) {
			fmt.Fprintf(b, "  %s  %s\n", plain(repo), quantity(len(files[repo]), "file"))
		}
	}
	if len(rest) > 0 {
		if err := writeYAML(b, rest); err != nil {
			return err
		}
	}
	fmt.Fprintln(b, c.title("Steps"))
	if len(p.Objects) == 0 {
		b.WriteString("  No steps.\n")
	}
	for _, obj := range p.Objects {
		fmt.Fprintf(b, "  %s\n", c.title(plain(obj.Kind+"/"+obj.Name)))
		for _, step := range obj.Steps {
			name := step.Name
			if step.Binding != nil && step.Binding.BindingRef != obj.Name {
				name = step.Binding.BindingRef + "/" + name
			}
			if step.Target != "" && step.Target != step.Object {
				name += " on " + step.Target
			}
			fmt.Fprintf(b, "    %s  %s", plain(name), c.outcomeLabel(step.Decision))
			for _, detail := range []string{step.Reason, step.Note, step.Pin} {
				if detail != "" {
					fmt.Fprintf(b, "  %s", plain(detail))
				}
			}
			b.WriteByte('\n')
			if step.Progress != nil {
				fmt.Fprintf(b, "      %s\n", plain(step.Progress.Error()))
			}
			contentLine(b, "Application", step.Application)
			contentLine(b, "Candidate", step.Candidate)
		}
	}
	if _, ok := values["seedFiles"]; ok {
		fmt.Fprintln(b, "For all file paths, digests and dependencies, repeat the preview with -o json.")
	}
	if len(p.Effects) > 0 {
		fmt.Fprintln(b, c.title("Sensitive effects"))
		if err := writeYAML(b, p.Effects); err != nil {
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
	fmt.Fprintf(b, "      %s  %s  %s  %s\n", label, plain(v.Path), plain(v.Renderer), status)
}

func (c *command) textStatus(b *strings.Builder, v map[string]any, s *engine.State) {
	active := v["context"].(workspace.Context)
	backup := v["recoverable"].(workspace.BackupStatus)
	fmt.Fprintf(b, "%s  %s  %s\n", c.title("Context"), plain(active.Name), plain(active.ID))
	heads := v["desired"].(map[string]workspace.RepositoryStatus)
	fmt.Fprintln(b, c.title("Local repositories"))
	for _, name := range slices.Sorted(maps.Keys(heads)) {
		r := heads[name]
		fmt.Fprintf(b, "  %s  %s  last sync: %s", plain(name), plain(r.Head), plain(r.SyncState))
		if !r.LastSync.IsZero() {
			fmt.Fprintf(b, "  %s", r.LastSync.Format(time.RFC3339))
		}
		b.WriteByte('\n')
		if !r.LastFailure.IsZero() {
			fmt.Fprintf(b, "    Last failure  %s\n", r.LastFailure.Format(time.RFC3339))
		}
		if r.Applied != "" {
			delta := "diverged"
			if r.CommitsAfter != nil {
				delta = quantity(*r.CommitsAfter, "commit") + " after"
			}
			fmt.Fprintf(b, "    Applied  %s  %s\n", plain(r.Applied), delta)
		}
		if r.Compatible != "" {
			fmt.Fprintf(b, "    Compatible  %s\n", plain(r.Compatible))
		}
	}
	if op := s.Last; op != nil {
		fmt.Fprintf(b, "%s  %s  %s  account=%s  complete=%t  busy=%t\n", c.title("Operation"), plain(op.ID), plain(op.Command), plain(op.Account), op.Complete, v["operationLockHeld"])
		for _, repo := range slices.Sorted(maps.Keys(op.Commits)) {
			fmt.Fprintf(b, "  %s  %s\n", plain(repo), plain(op.Commits[repo]))
		}
	} else {
		b.WriteString("No recorded operation.\n")
	}
	if s.Checkpoint != nil {
		fmt.Fprintf(b, "Checkpoint  %s  %s\n", plain(s.Checkpoint.ID), s.Checkpoint.Ended.Format(time.RFC3339))
	}
	if p, ok := v["recoveryRequired"].(*workspace.Point); ok {
		fmt.Fprintf(b, "Recovery held  %s  %s\n  Controller  %s\n  Review  %s\n", plain(p.ID), plain(p.Activation), plain(v["controller"].(string)), plain(v["controllerReviewFile"].(string)))
		for _, gap := range p.Gaps {
			fmt.Fprintf(b, "  Gap  %s\n", plain(gap))
		}
	}
	if s.Replacement != nil {
		fmt.Fprintf(b, "Replacement pending  %s\n", plain(s.Replacement.Cluster))
	}
	if s.Rotation != nil {
		b.WriteString("Credential rotation pending.\n")
	}
	objects := map[string]string{}
	for _, r := range s.Records {
		objects[r.Object] = combinedOutcome(objects[r.Object], r.Outcome)
	}
	if len(objects) > 0 {
		fmt.Fprintf(b, "\n%s  %d\n", c.title("Objects"), len(objects))
		for _, key := range slices.Sorted(maps.Keys(objects)) {
			fmt.Fprintf(b, "  %s  %s\n", plain(key), c.outcomeLabel(objects[key]))
		}
	}
	fmt.Fprintf(b, "\n%s  due=%t  independently verified=%t\n", c.title("Backup"), backup.Due, backup.Independent)
	if backup.Point.ID != "" {
		fmt.Fprintf(b, "  %s  %s\n", plain(backup.Point.ID), backup.Point.Created.Format(time.RFC3339))
		if checked := backup.Point.GitOpsChecked; !checked.IsZero() {
			fmt.Fprintf(b, "  GitOps checked  %s\n", checked.Format(time.RFC3339))
		}
		for _, gap := range backup.Point.Gaps {
			fmt.Fprintf(b, "  Gap  %s\n", plain(gap))
		}
	} else {
		b.WriteString("  No recorded recovery point.\n")
	}
	if last := backup.LatestCopy; last != nil {
		fmt.Fprintf(b, "  Latest independent point  %s  captured %s  verified %s\n", plain(last.Copy.ID), last.Captured.Format(time.RFC3339), last.Copy.Verified.Format(time.RFC3339))
		for _, gap := range last.Gaps {
			fmt.Fprintf(b, "  Copy gap  %s\n", plain(gap))
		}
		if r := last.Rehearsal; r != nil {
			fmt.Fprintf(b, "  Rehearsal  %s  %s\n", plain(r.Result), r.Tested.Format(time.RFC3339))
			for _, gap := range r.Gaps {
				fmt.Fprintf(b, "  Gap  %s\n", plain(gap))
			}
		} else {
			b.WriteString("  Rehearsal unknown for this point.\n")
		}
	} else {
		b.WriteString("  No verified independent copy on record.\n")
	}
	fmt.Fprintf(b, "\nDetails  bootwright status --context %s -o json\n%s  %s\n", plain(active.Name), c.title("Next"), plain(v["next"].(string)))
}

func (c *command) body(b *strings.Builder, result any) error {
	switch v := result.(type) {
	case controller.Check:
		c.printCheck(b, v)
		return nil
	case nil:
		return nil
	case specs.Diagnostic:
		fmt.Fprintf(b, "%s  %s\n\n%s\n  %s\n\n%s\n  %s\n", c.title(v.Code), v.Class, c.title("When"), wrap(prose(v.When), lineWidth(c.Out)-2, 2), c.title("Action"), wrap(prose(v.Action), lineWidth(c.Out)-2, 2))
		return nil
	case map[string]string:
		if c.path == "version" {
			fmt.Fprintf(b, "%s  %s\nCommit      %s\nSource      %s\nAPI         %s\n", c.title("Bootwright"), plain(v["version"]), plain(v["build"]), plain(v["source"]), plain(v["apiVersion"]))
			return nil
		}
	case []workspace.OperationSummary:
		if len(v) == 0 {
			b.WriteString("No recorded operations.\n")
		}
		for _, op := range v {
			status := "incomplete"
			if op.Complete {
				status = "done"
			}
			fmt.Fprintf(b, "%s  %s  %s  %s  %s\n", plain(op.ID), op.Started.UTC().Format(time.RFC3339), plain(op.Command), c.outcomeLabel(status), plain(op.Account))
		}
		return nil
	case []workspace.Entry:
		for _, e := range v {
			mark := " "
			if e.Current {
				mark = "*"
			}
			fmt.Fprintf(b, "%s %s  %s  keyring readable=%t", mark, plain(e.Name), plain(e.ID), e.Keyring)
			if e.Head != "" {
				fmt.Fprintf(b, "  %s", plain(e.Head))
			}
			b.WriteByte('\n')
		}
		if len(v) == 0 {
			b.WriteString("No contexts. Run bootwright context init --help to create one.\n")
		}
		return nil
	case []workspace.Artifact:
		for _, a := range v {
			fmt.Fprintf(b, "%s  %d bytes  %s  %s\n", plain(a.Name), a.Size, plain(a.Digest), plain(a.Origin))
		}
		if len(v) == 0 {
			b.WriteString("No artifacts.\n")
		}
		return nil
	case []addons.Package:
		for _, p := range v {
			fmt.Fprintf(b, "%s  %s  %d bytes  %s\n", plain(p.Ref.Name), plain(p.Ref.Version), p.Size, plain(p.Digest))
		}
		if len(v) == 0 {
			b.WriteString("No add-ons.\n")
		}
		return nil
	case map[string]any:
		switch c.path {
		case "preflight":
			counts := v["counts"].(map[string]int)
			fmt.Fprintf(b, "%s  %s  %d passed  %d unverified  %d blocked\n", c.title("Preflight"), v["mode"], counts["passed"], counts["unverified"], counts["blocked"])
			for _, row := range v["checks"].([]map[string]string) {
				if row["status"] == "passed" && row["reason"] == "" && row["note"] == "" {
					continue
				}
				fmt.Fprintf(b, "%s  %s", c.outcomeLabel(row["status"]), plain(row["step"]))
				for _, msg := range []string{row["reason"], row["note"]} {
					if msg != "" {
						fmt.Fprintf(b, "  %s", plain(msg))
					}
				}
				b.WriteByte('\n')
			}
			if !c.observe && counts["unverified"] > 0 {
				b.WriteString("Use --observe to include native observations.\n")
			}
			return nil
		case "secret list":
			c.secretRows(b, v)
			return nil
		case "git list":
			for _, row := range v["repositories"].([]map[string]string) {
				fmt.Fprintf(b, "%s  %s  %s\n", c.title(plain(row["name"])), plain(row["branch"]), c.outcomeLabel(row["state"]))
				for _, k := range []string{"server", "head", "applied", "compatible", "lastSync", "lastFailure"} {
					if row[k] != "" {
						fmt.Fprintf(b, "  %-11s  %s\n", k, plain(row[k]))
					}
				}
			}
			return nil
		case "git log":
			fmt.Fprintln(b, c.title(plain(c.name)))
			marks := v["marks"].(map[string]string)
			for _, k := range slices.Sorted(maps.Keys(marks)) {
				fmt.Fprintf(b, "  %s  %s\n", plain(k), plain(marks[k]))
			}
			entries := v["commits"].([]string)
			if len(entries) == 0 {
				b.WriteString("No matching commits.\n")
			}
			for _, entry := range entries {
				fmt.Fprintln(b, plain(entry))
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
			fmt.Fprintf(b, "%s  %s\n", c.title("Result"), quantity(len(list), "object"))
			for _, o := range list {
				fmt.Fprintf(b, "  %s  %s\n", plain(o.Kind+"/"+o.Name), c.outcomeLabel(o.Outcome))
			}
			return nil
		}
		if c.path == "get" {
			list := v["objects"].([]map[string]any)
			fmt.Fprintf(b, "%s  %s\n", c.title("Blueprint"), plain(v["commit"].(string)))
			for _, item := range list {
				fmt.Fprintf(b, "  %s  %s\n", plain(fmt.Sprint(item["kind"], "/", item["name"])), c.outcomeLabel(item["outcome"].(string)))
			}
			if len(list) == 0 {
				b.WriteString("No matching objects.\n")
			}
			return nil
		}
		if c.path == "validate" && !c.effective {
			fmt.Fprintf(b, "%s  %s  %s\n", c.title("Valid"), quantity(v["count"].(int), "object"), plain(v["input"].(string)))
			if runs, ok := v["bindings"].([]api.BindingPlan); ok {
				for _, run := range runs {
					fmt.Fprintf(b, "  %s  %s/%s  %s", plain(run.BindingRef), plain(string(run.TargetKind)), plain(run.TargetName), plain(run.Delivery))
					if run.RepositoryRef != "" {
						fmt.Fprintf(b, "  %s", plain(run.RepositoryRef))
					}
					b.WriteByte('\n')
				}
			}
			return nil
		}
		if events, ok := v["events"].([]workspace.Event); ok {
			for _, e := range events {
				b.WriteString(c.eventLine(e))
			}
			if len(events) == 0 {
				b.WriteString("No recorded events.\n")
			}
			return nil
		}
		if _, ok := v["acceptanceId"]; ok {
			v = maps.Clone(v)
			delete(v, "acceptanceId")
			result = v
		}
	}
	return writeYAML(b, result)
}

func (c *command) render(result any) (string, error) {
	var b strings.Builder
	if err := c.body(&b, result); err != nil {
		return "", err
	}
	if values, ok := result.(map[string]any); ok {
		if id, ok := values["acceptanceId"].(string); ok {
			fmt.Fprintf(&b, "%s  %s\n", c.title("Acceptance ID"), plain(id))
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
		fmt.Fprintf(&b, "%s  %s\n", c.title("Operation"), plain(c.operationInfo.ID))
	}
	if text != c.shown {
		b.WriteString(text)
	}
	if c.dry && c.path != "preflight" {
		b.WriteString("Dry run. Nothing changed.\n")
	}
	if c.finished && (c.verb() == "apply" || c.verb() == "destroy" || c.verb() == "forget") {
		fmt.Fprintf(&b, "%s  %s\n", c.title("Next"), c.nextCommand())
	}
	if b.Len() == 0 {
		return nil
	}
	_, err = io.WriteString(c.Out, b.String())
	return err
}

func (c *command) eventLine(e workspace.Event) string {
	step := ""
	if e.Step != "" {
		step = plain(e.Step) + "  "
	}
	return fmt.Sprintf("%s  %s  %s%s\n", e.Time.Format(time.RFC3339), plain(e.Operation), step, c.outcomeLabel(e.Outcome))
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
				fmt.Fprintln(c.Out, c.title("Progress"))
			}
			fmt.Fprintf(c.Out, "  %s  %s\n", plain(event.Step), c.outcomeLabel(event.Outcome))
			last = event
		}
		return nil
	}
}

func (c *command) nextCommand() string {
	if c.code == 0 {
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
	if c.produced {
		key = "produced"
	}
	list := v[key].([]map[string]any)
	if len(list) == 0 {
		b.WriteString("No matching credentials.\n")
	}
	for _, row := range list {
		if c.produced {
			fmt.Fprintf(b, "%s  %s", plain(row["object"].(string)), plain(row["version"].(string)))
		} else {
			fmt.Fprintf(b, "%s  %s  %s", plain(row["name"].(string)), c.outcomeLabel(row["status"].(string)), plain(fmt.Sprint(row["type"])))
		}
		if parts := row["parts"].([]string); len(parts) > 0 {
			fmt.Fprintf(b, "  parts=%s", plain(strings.Join(parts, ",")))
		}
		if expiry, ok := row["expiry"].(string); ok {
			fmt.Fprintf(b, "  expiry=%s", c.outcomeLabel(expiry))
		}
		if expires, ok := row["expires"].(time.Time); ok {
			fmt.Fprintf(b, "  expires=%s", expires.Format(time.RFC3339))
		}
		b.WriteByte('\n')
	}
}
