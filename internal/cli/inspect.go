package cli

import (
	"context"

	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) controllerInfo(ctx context.Context) error {
	if c.Controller == nil {
		return controller.NotInstalled
	}
	if c.path == "controller check" {
		check, err := c.Controller.Check(ctx, func(report *controller.Check) { c.checkContext(ctx, report) })
		if err != nil {
			return err
		}
		c.controllerReport(check)
		return nil
	}
	status, err := c.Controller.Status()
	if err != nil {
		return err
	}
	c.result = map[string]any{"controller": status}
	return ctx.Err()
}

func (c *command) contextInfo(ctx context.Context) error {
	a, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = a.Name
	if c.path == "context current" {
		c.result = a
		return nil
	}
	repos, err := a.LocalRevisions(ctx)
	if err != nil {
		return err
	}
	state, err := a.Records()
	if err != nil {
		return err
	}
	managed := 0
	for _, r := range state.Records {
		if r.Creator != "" {
			managed++
		}
	}
	c.result = map[string]any{"context": a, "repositories": repos, "managedRecords": managed, "otherRecords": len(state.Records) - managed}
	return nil
}

func (c *command) recoveryStatus(ctx context.Context) error {
	if err := c.status(ctx); err != nil {
		return err
	}
	status := c.result.(map[string]any)
	for _, key := range []string{"desired", "applied", "state", "operationLockHeld"} {
		delete(status, key)
	}
	if status["recoveryRequired"] == nil {
		delete(status, "next")
	}
	return nil
}

func (c *command) archive(ctx context.Context) error {
	data, err := c.Reader.ReadFile(ctx, c.file, desiredstate.MaxAllFileBytes)
	if err != nil {
		return err
	}
	pass, err := c.password(ctx)
	if err != nil {
		return err
	}
	defer clear(pass)
	verify := c.path == "recovery verify"
	point, err := c.Store.ArchivePoint(ctx, data, pass, verify)
	if err != nil {
		return err
	}
	c.result = map[string]any{"point": point, "localDependenciesChecked": verify}
	if verify && len(point.Gaps) > 0 {
		c.code = 3
		c.notes = append(c.notes, diagnostic{Code: "state.recovery-incomplete", Class: "refused", Message: "archive has outstanding coverage gaps"})
	}
	return nil
}

func (c *command) preflight(ctx context.Context) error {
	c.lifecycle = "diff"
	c.dry = true
	return c.apply(ctx)
}

func unboundCause(d engine.Driver) error {
	if u, ok := d.(interface{ Unbound() error }); ok {
		return u.Unbound()
	}
	return nil
}

func (c *command) readiness(ctx context.Context, run engine.Execution, decisions []engine.Decision) error {
	mode := "offline"
	if c.observe {
		mode = "observe"
	}
	counts := map[string]int{"blocked": 0, "unverified": 0, "passed": 0}
	checks := make([]map[string]string, 0, len(decisions))
	for i, d := range decisions {
		step := run.Operation.Plan.Steps[i]
		driver := run.Drivers[d.Step]
		status := "passed"
		reason := d.Reason
		switch {
		case d.Decision == "blocked":
			status = "blocked"
		case driver == nil:
			status, reason = "blocked", "no driver for this step"
		case unboundCause(driver) != nil:
			status, reason = "blocked", unboundCause(driver).Error()
		case !c.observe:
			// Only the local keyring driver can be consulted in offline mode.
			if local, ok := driver.(workspace.SecretDriver); ok {
				o, err := local.Observe(ctx, step, run.State.Records[d.Step])
				if err != nil {
					status, reason = "blocked", err.Error()
				} else if o.State == "absent" && !o.Stopped && step.OptionalSecret {
					status, reason = "unverified", o.Note
				} else if !o.Verified {
					status, reason = "unverified", "credential awaits generation"
				} else {
					reason = o.Note
				}
			} else {
				status, reason = "unverified", "native state not observed"
			}
		case d.Decision == "prepare" || d.Decision == "observe" || d.Decision == "review":
			status = "unverified"
			if reason == "" {
				reason = "requires prerequisite steps or review"
			}
		}
		counts[status]++
		row := map[string]string{"step": d.Step, "status": status}
		if reason != "" {
			row["reason"] = reason
		}
		if d.Note != "" {
			row["note"] = d.Note
		}
		checks = append(checks, row)
	}
	for _, name := range run.Operation.PendingEnrollment {
		counts["unverified"]++
		checks = append(checks, map[string]string{"step": "Secret/" + name, "status": "unverified", "reason": "enroll after managed Git installation"})
	}
	c.result = map[string]any{"mode": mode, "counts": counts, "checks": checks, "commits": run.Operation.Commits, "tools": run.Operation.Tools}
	if counts["blocked"] > 0 {
		c.code = 1
	}
	return ctx.Err()
}
