package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

func operationID() (id [16]byte) { rand.Read(id[:]); return id }

func (c *command) status(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	head, err := active.Head(ctx)
	if err != nil {
		return err
	}
	backup, err := active.BackupStatus(ctx)
	if err != nil {
		return err
	}
	recovery, err := active.Recovery()
	if err != nil {
		return err
	}
	if recovery != nil {
		for id, r := range state.Records {
			r.Outcome = "unknown"
			state.Records[id] = r
		}
	}
	result := map[string]any{"context": active, "desired": head, "state": state, "backup": backup}
	if backup.Due {
		result["note"] = "state.backup-due"
	}
	switch {
	case recovery != nil:
		result["recoveryRequired"] = recovery
		result["next"] = "bootwright apply --context " + active.Name + " --recover " + recovery.ID + " --dry-run"
	case state.Last != nil && !state.Last.Complete:
		result["next"] = "bootwright logs --context " + active.Name + " --operation " + state.Last.ID
	case state.Last == nil || state.Last.Commit != head:
		result["next"] = "bootwright apply --context " + active.Name + " --dry-run"
	case backup.Due:
		result["next"] = "bootwright context backup --context " + active.Name + " --output-file <file>"
	default:
		result["next"] = "bootwright diff --context " + active.Name + " --observe"
	}
	c.result = result
	return nil
}

func (c *command) apply(ctx context.Context) error {
	if c.releaseRebuild != "" && c.releaseRebuild != "direct" && c.releaseRebuild != "replay" {
		return invalid("--release-rebuild accepts replay or direct")
	}
	if c.replan != "" && c.recoverPoint != "" {
		return invalid("--replan and --recover are mutually exclusive")
	}
	scope, err := c.scope()
	if err != nil {
		return err
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	point, err := active.Recovery()
	if err != nil {
		return err
	}
	if point != nil && c.path == "apply" && (point.ID != c.recoverPoint || scope != nil || c.bindings) {
		return errors.New("state.recovery-required: use --recover with the restored point and full scope")
	}
	if point == nil && c.recoverPoint != "" {
		return errors.New("state.recovery-incomplete: point is not active")
	}
	selection, err := json.Marshal([]any{scope, c.bindings})
	if err != nil {
		return err
	}
	var reviewedHead string
	var reviewedPins map[string]string
	var b *blueprint.Admission
	working := active
	if point != nil && c.path == "apply" && len(point.Gaps) == 0 {
		var cleanup func()
		working, cleanup, err = active.RecoveryView(ctx, point)
		if err != nil {
			return err
		}
		defer cleanup()
	}
	var seeds *workspace.LayerStage
	// Diff has no selection flags. Preview the pinned scope of a pending apply.
	requested := string(selection)
	if c.path == "diff" && state.Last != nil && !state.Last.Complete {
		requested = state.Last.Scope
	}
	op, err := state.PendingPlan("apply", requested, c.replan)
	if err != nil {
		return err
	}
	pending := op != nil
	continuing := pending && c.replan == ""
	if c.path == "apply" && point == nil && !continuing {
		if err = c.syncBefore(ctx, active, state); err != nil {
			return err
		}
	}
	if continuing {
		next := *op
		next.ContinuedFrom = op.PlanID()
		next.ReplannedFrom = ""
		next.ID = fmt.Sprintf("op-%x", operationID())
		next.Started = time.Now().UTC()
		next.Account = c.Store.Account
		op = &next
		files, err := active.Files(ctx, op.Commit)
		if err != nil {
			return err
		}
		packages, err := c.Store.Packages()
		if err != nil {
			return err
		}
		b, err = blueprint.Resolve(ctx, files, packages)
		if err != nil {
			return err
		}
		c.selectorNotes(b)
		for _, s := range op.Plan.Steps {
			if s.Binding == nil {
				continue
			}
			run, ok := b.Runs[s.Binding.ID()]
			if !ok || b.Packages[run.Binding.Addon].Digest != s.PackageDigest {
				return errors.New("pinned package unavailable")
			}
		}
	} else {
		var head string
		c.context = active.Name
		if point != nil && c.path == "apply" {
			reviewedHead, err = active.Head(ctx)
			if err != nil {
				return err
			}
			head = point.Selected[api.Blueprint]
			files, e := active.Files(ctx, head)
			if e != nil {
				return errors.New("state.recovery-incomplete: archived blueprint unavailable")
			}
			pkgs, e := c.Store.Packages()
			if e != nil {
				return e
			}
			b, err = blueprint.Resolve(ctx, files, pkgs)
		} else {
			b, head, scope, err = c.selected(ctx)
		}
		if err != nil {
			return err
		}
		p, err := plan.Build(b, scope, c.bindings)
		if err != nil {
			return err
		}
		if point != nil && c.path == "apply" {
			reviewedPins, err = active.Pins(ctx, b.Objects, p, reviewedHead)
			if err != nil {
				return err
			}
		}
		commits, err := working.Pins(ctx, b.Objects, p, head)
		if err != nil {
			return err
		}
		if point == nil {
			working, seeds, err = active.StageLayers(ctx, b, p, commits, state)
			if err != nil {
				return err
			}
			defer seeds.Close()
		}
		branches := map[string]string{}
		for _, o := range b.Objects {
			if spec, ok := o.Spec.(*api.GitRepositorySpec); ok {
				branches[o.Metadata.Name] = spec.Branch
			}
		}
		read := func(repo, commit string) ([]desiredstate.SourceFile, error) {
			layer, exists, err := working.Layer(ctx, repo, branches[repo])
			if err != nil || !exists {
				return nil, errors.New("pinned Git layer unavailable")
			}
			return layer.Files(ctx, commit)
		}
		if err = p.PinContent(b, commits, read, func(id string) bool { return state.Records[id].Outcome != "" || len(state.Retired[id]) > 0 }); err != nil {
			return err
		}
		op = &engine.Operation{Command: "apply", ReplannedFrom: c.replan, Account: c.Store.Account, Started: time.Now().UTC(), Commits: commits, ID: fmt.Sprintf("op-%x", operationID()), Commit: head, Scope: requested, Plan: p}
	}
	if point != nil && c.path == "apply" {
		if !slices.Equal(point.Survivors, workspace.Survivors(b.Objects)) || len(point.Gaps) > 0 || point.Selected[api.Blueprint] != op.Commit || !maps.Equal(point.Selected, op.Commits) {
			if c.dry {
				c.result = map[string]any{"point": point, "desired": op.Commit, "blocked": "state.recovery-incomplete", "plan": op.Plan}
				return nil
			}
			return errors.New("state.recovery-incomplete: verify recovery gaps and pinned commits")
		}
	}
	if !continuing {
		if err = providers.ExpandWorkers(working, b, op, state); err != nil {
			return err
		}
	}
	if err = c.releases(ctx, working, b, op, state, continuing); err != nil {
		return err
	}
	drivers, err := providers.Bind(c.Store, working, b, op, c.Local, continuing)
	if err != nil {
		return err
	}
	if point != nil && !continuing {
		if err = providers.RecoverTrust(active, op, state); err != nil {
			return err
		}
	}
	if !continuing && point == nil && c.path == "apply" {
		if err = providers.PlanTrust(ctx, active, op, state, scope == nil && !c.bindings && !pending); err != nil {
			return err
		}
	}
	if !continuing {
		if err = providers.ResolveServiceImages(ctx, op.Plan, drivers, state, point == nil && (c.path == "apply" || c.observe)); err != nil {
			return err
		}
	}
	run := engine.Execution{State: state, Operation: op, Drivers: drivers, Save: active.Save}
	verifyOnly := point != nil && c.path == "apply" && len(point.Survivors) > 0
	var claims providers.RecoveredClaims
	if verifyOnly {
		claims, err = providers.VerifySurvivors(&run)
		if err != nil {
			return err
		}
		history, err := providers.PrepareHistory(ctx, point, drivers, state)
		if err != nil {
			return err
		}
		if history != nil {
			return c.restoreHistory(ctx, active, point, state, op, history)
		}
	}
	var rotation *providers.Rotation
	if point == nil && c.path == "apply" && !continuing {
		rotation, err = providers.PlanRotation(ctx, &run, scope == nil && !c.bindings && !pending)
		if err != nil {
			return err
		}
		if rotation != nil && len(op.Trust) > 0 {
			return errors.New("apply.pending-object: finish CA rotation separately")
		}
		if rotation != nil && len(rotation.Record.NewIDs) == 0 {
			return c.rotate(ctx, active, &run, rotation, nil)
		}
	}
	decisions := run.Preview(ctx, c.path == "apply" || c.observe || point != nil)
	if rotation != nil && !slices.ContainsFunc(decisions, func(d engine.Decision) bool { return d.Decision != "unchanged" }) {
		return c.rotate(ctx, active, &run, rotation, decisions)
	}
	if seeds != nil && len(seeds.Pending) > 0 {
		pending := make(map[string]bool, len(seeds.Pending))
		for _, id := range seeds.Pending {
			pending[id] = true
		}
		for i, d := range decisions {
			if pending[d.Step] {
				decisions[i].Decision, decisions[i].Reason = "blocked", "git.invalid"
			}
		}
	}
	var effects []map[string]any
	if c.path == "apply" {
		effects, err = providers.ReviewEffects(run, decisions)
		if err != nil {
			return err
		}
	}
	view := review(op.Plan, decisions)
	preview := map[string]any{"commits": op.Commits, "plan": view, "continuation": continuing}
	if c.path == "diff" && c.observe {
		if notes := providers.OperatorDifferences(ctx, run); len(notes) > 0 {
			preview["operatorDifferences"] = notes
		}
	}
	if len(op.ReleaseTargets) > 0 {
		preview["releaseTargets"] = op.ReleaseTargets
		if op.ReleaseRebuild != "" {
			preview["releaseRebuild"] = op.ReleaseRebuild
			if len(op.Rebuilds) > 0 {
				preview["rebuilds"] = op.Rebuilds
			}
		}
	}
	if verifyOnly {
		preview["recoveryMode"] = "verify-in-place"
		preview["previousOperation"] = state.Last.ID
	}
	if reviewedHead != "" && reviewedHead != op.Commit {
		preview["preservedBlueprint"] = reviewedHead
	}
	if reviewedPins != nil && !maps.Equal(op.Commits, reviewedPins) {
		preview["preservedHeads"] = reviewedPins
	}
	if seeds != nil && len(seeds.Files) > 0 {
		preview["seedFiles"] = seeds.Files
	}
	if seeds != nil && len(seeds.Pending) > 0 {
		preview["pendingSeedInputs"] = seeds.Pending
	}
	if continuing {
		preview["continuedFrom"] = op.ContinuedFrom
		head, err := active.Head(ctx)
		if err != nil {
			return err
		}
		if head != op.Commit {
			preview["newerBlueprint"] = head
		}
	}
	if c.replan != "" {
		changes := state.Compare(op)
		preview["replannedFrom"] = c.replan
		preview["previousCommits"] = state.Last.Commits
		preview["changes"] = changes
		if len(changes.Protected) > 0 && !c.dry {
			return errors.New("apply.pending-object: protected attempt or prerequisite changed")
		}
	}
	c.result = preview
	if point != nil && c.path == "apply" {
		data, err := json.Marshal(preview)
		if err != nil {
			return err
		}
		effects = append(effects, map[string]any{"class": "trust", "object": active.Name, "identity": active.ID, "planSHA256": fmt.Sprintf("%x", sha256.Sum256(data)), "independentCopy": "unverified"})
	}
	if len(effects) > 0 && c.path == "apply" && !slices.ContainsFunc(decisions, func(d engine.Decision) bool { return d.Decision == "blocked" }) {
		if err = c.sensitive(active.ID, op.Scope, point, effects, preview); err != nil {
			return err
		}
	} else if len(effects) == 0 && c.accept != "" && !c.dry {
		return errors.New("safety.acceptance-required: no matching sensitive effect")
	}
	if c.path == "diff" || c.dry {
		if c.exitCode && slices.ContainsFunc(decisions, func(d engine.Decision) bool { return d.Decision != "unchanged" }) {
			c.code = 1
		}
		return ctx.Err()
	}
	var blocked []string
	for _, d := range decisions {
		if d.Decision == "blocked" {
			blocked = append(blocked, d.Step+" ("+d.Reason+")")
		}
	}
	if len(blocked) > 0 {
		for _, d := range decisions {
			if d.Decision == "blocked" && d.Progress.Step != "" {
				return &d.Progress
			}
		}
		return fmt.Errorf("safety.unknown-state: %d blocked steps, first %s", len(blocked), blocked[0])
	}
	if point == nil && c.replan == "" && (len(decisions) == 0 || !continuing && !slices.ContainsFunc(decisions, func(d engine.Decision) bool { return d.Decision != "unchanged" })) {
		c.finish(view, state, nil)
		return nil
	}
	if len(effects) == 0 {
		if err = c.authorize(c.result); err != nil {
			return err
		}
	}
	if verifyOnly {
		release, err := active.Maintenance()
		if err != nil {
			return err
		}
		defer release()
	} else {
		lock, err := active.OperationLock()
		if err != nil {
			return err
		}
		defer lock.Close()
		ctx = runner.WithOperationLock(ctx, lock)
	}
	held, err := active.Recovery()
	if err != nil || !reflect.DeepEqual(held, point) {
		return errors.New("state.recovery-required")
	}
	current, err := active.Records()
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(state, current) {
		return errors.New("operation changed during review")
	}
	if !continuing {
		latest, err := active.Head(ctx)
		if err != nil {
			return err
		}
		if point != nil {
			if latest != reviewedHead {
				return errors.New("context changed during review")
			}

		}
		pins, err := active.Pins(ctx, b.Objects, op.Plan, latest)
		if err != nil {
			return err
		}
		expected := op.Commits
		if reviewedPins != nil {
			expected = reviewedPins
		}
		if seeds != nil {
			expected = seeds.Base
		}
		if !reflect.DeepEqual(pins, expected) {
			return errors.New("context changed during review")
		}
	}
	if point == nil {
		if err = providers.VerifyTrust(ctx, active, op, state); err != nil {
			return err
		}
	}
	if seeds != nil {
		if err = seeds.Install(ctx, active); err != nil {
			return err
		}
	}
	if verifyOnly {
		check := *op
		if err = active.PinCredentials(&check, false); err != nil || providers.RecoverTrust(active, &check, state) != nil || !maps.Equal(check.SecretVersions, op.SecretVersions) ||
			!slices.Equal(decisions, run.Preview(ctx, true)) {
			return errors.New("state.recovery-incomplete: survivor evidence changed during review")
		}
		if err = claims.Restore(ctx); err != nil {
			return err
		}
	}
	err = run.Execute(ctx, decisions)
	if state.Last == op && c.Controller != nil {
		if scheduleErr := c.syncTimers(ctx, active, state); scheduleErr != nil {
			err = errors.Join(err, scheduleErr)
		}
	}
	if state.Last == op {
		c.finish(view, state, op)
	}
	if err != nil {
		return err
	}
	if point == nil && providers.TrustPending(op) {
		return errors.New("apply.pending-object: verify the CA rollout for every consumer and repeat full apply")
	}
	if state.Rotation != nil && point == nil {
		return errors.New("apply.pending-object: verify an independent backup of the new credentials and repeat full apply to retire previous managed Git grants")
	}
	if point == nil && op.Command == "apply" && op.Complete && scope == nil && !c.bindings {
		if err = active.MarkApplied(ctx, op.Commits); err != nil {
			return err
		}
	}
	if point != nil {
		if err = active.FinishRecovery(point); err != nil {
			return err
		}
	}
	return nil
}

func (c *command) logs(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	id := c.operation
	if id == "" {
		if state.Last == nil {
			return errors.New("no recorded operation")
		}
		id = state.Last.ID
	}
	sent := 0
	for {
		running := c.follow && state.Last != nil && state.Last.ID == id && active.Running()
		events, err := active.Events(id)
		if err != nil {
			return err
		}
		if c.output == "text" && c.follow {
			for ; sent < len(events); sent++ {
				e := events[sent]
				if _, err = fmt.Fprintln(c.Out, e.Time.Format(time.RFC3339), e.Operation, e.Step, e.Outcome); err != nil {
					return err
				}
			}
			if !running {
				c.path = ""
				return nil
			}
		} else if !running {
			c.result = map[string]any{"events": events}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Keep recovery active until a separate pass proves all surviving consumers.
func (c *command) restoreHistory(ctx context.Context, active workspace.Context, point *workspace.Point, state *engine.State, op *engine.Operation, history *providers.HistoryRestore) error {
	preview := map[string]any{"recoveryMode": "restore-git-history", "next": "Remove the temporary review and repeat recovery with reconciliation held."}
	if err := c.sensitive(active.ID, op.Scope, point, history.Effects, preview); err != nil || c.dry {
		return err
	}
	release, err := active.Maintenance()
	if err != nil {
		return err
	}
	defer release()
	current, err := active.Records()
	if err != nil || !reflect.DeepEqual(current, state) {
		return errors.New("state.recovery-incomplete: recorded effects changed")
	}
	check := *op
	if err = active.PinCredentials(&check, false); err != nil || providers.RecoverTrust(active, &check, state) != nil || !maps.Equal(check.SecretVersions, op.SecretVersions) {
		return errors.New("state.recovery-incomplete: credentials changed")
	}
	if err = active.RecordHistoryIntent(point, history.Effects); err != nil {
		return err
	}
	return history.Restore(ctx)
}
