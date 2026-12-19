package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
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
	c.context = active.Name
	state, err := active.Records()
	if err != nil {
		return err
	}
	heads, err := active.LocalRevisions(ctx)
	if err != nil {
		return err
	}
	head := heads[api.Blueprint].Head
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
	result := map[string]any{"context": active, "desired": heads, "applied": appliedRevisions(state), "state": state, "recoverable": backup, "operationLockHeld": active.Running()}
	if backup.Due {
		result["note"] = "state.backup-due"
	}
	switch {
	case recovery != nil:
		result["recoveryRequired"] = recovery
		host, e := os.Hostname()
		if e != nil {
			return e
		}
		result["controller"] = host
		result["controllerReviewFile"] = providers.ControllerReviewFile(recovery)
		result["next"] = "bootwright recovery activate --context " + active.Name + " --point " + recovery.ID + " --dry-run"
	case state.OpenIntents().HasReplacement():
		result["next"] = "bootwright maintenance resume --context " + active.Name + " --id " + state.OpenIntents().Replacement().ID + " --dry-run"
	case state.Last != nil && !state.Last.Complete:
		result["next"] = "bootwright operation show --context " + active.Name + " --id " + state.Last.ID
	case state.Last != nil && state.Last.Commit == head && len(state.Last.PendingEnrollment) > 0:
		ring, err := active.Keyring()
		if err != nil {
			return err
		}
		result["next"] = "bootwright apply --context " + active.Name + " --dry-run"
		for _, name := range state.Last.PendingEnrollment {
			if ring.Current(name).ID == "" {
				result["next"] = enrollmentCommand(active.Name, name)
				break
			}
		}
	case state.Last == nil || state.Last.Commit != head:
		result["next"] = "bootwright apply --context " + active.Name + " --dry-run"
	case backup.Due:
		result["next"] = "bootwright recovery backup --context " + active.Name + " --output-file <file>"
	default:
		result["next"] = "bootwright diff --context " + active.Name + " --observe"
	}
	if c.output == "text" {
		c.loadLogHints(active, state)
	}
	c.result = result
	return nil
}

func (c *command) apply(ctx context.Context) error {
	scope, err := c.scope()
	if err != nil {
		return err
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = active.Name
	state, err := c.planRecords(ctx, active)
	if err != nil {
		return err
	}
	if c.expectedOperation != "" && (state.Last == nil || state.Last.Complete || state.Last.ID != c.expectedOperation) {
		return staleOperation
	}
	if state.OpenIntents().HasReplacement() {
		return pendingReplacement
	}
	point, err := active.Recovery()
	if err != nil {
		return err
	}
	if point != nil && c.verb() == "apply" && (point.ID != c.recoverPoint || scope != nil || c.bindings) {
		return errors.New("state.recovery-required: use recovery activate --point with the restored point")
	}
	if point != nil {
		if c.verb() != "apply" {
			return errors.New("state.recovery-required: inspect status before recovery")
		}
		if len(point.Gaps) > 0 {
			if c.dry {
				c.result = map[string]any{"point": point, "blocked": "state.recovery-incomplete"}
				return nil
			}
			return diagnostics.ErrRecoveryIncomplete.Detail("inspect the gaps in the restored point")
		}
		if err = c.checkController(point); err != nil {
			return err
		}
	}
	if point == nil && c.recoverPoint != "" {
		return diagnostics.ErrRecoveryIncomplete.Detail("point is not active")
	}
	selection, err := json.Marshal([]any{scope, c.bindings})
	if err != nil {
		return err
	}
	var reviewedHead string
	var reviewedPins map[string]string
	var rebinds []engine.Rebind
	var b *blueprint.Admission
	working := active
	if point != nil && c.verb() == "apply" && len(point.Gaps) == 0 {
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
	if c.path == "preflight" && state.Last != nil && !state.Last.Complete {
		return unfinishedOperation(active.Name, state.Last)
	}
	var superseded *engine.Operation
	if c.replan == "" && c.path == "apply" {
		superseded = state.Supersedable(c.operationCommand(), requested)
	}
	var op *engine.Operation
	if superseded == nil {
		if op, err = state.PendingPlan(c.operationCommand(), requested, c.replan); err != nil {
			return err
		}
	}
	pending := op != nil
	if pending {
		c.consentOperation = op.ID
	}
	if pending && c.rotationSecret != "" {
		return errors.New("apply.pending-object: inspect the unfinished operation with operation list")
	}
	continuing := pending && c.replan == ""
	if c.verb() == "apply" && point == nil && !continuing && c.rotationSecret == "" {
		if err = c.syncBefore(ctx, active, state); err != nil {
			return err
		}
	}
	if continuing {
		next := *op
		next.ContinuedFrom = op.PlanID()
		// The original takeover was already consumed by the first invocation.
		next.Supersedes = ""
		next.ReplannedFrom, next.Stops = "", nil
		next.ID = fmt.Sprintf("op-%x", operationID())
		next.Started = time.Now().UTC()
		next.Account = c.Store.Account
		op = &next
		files, err := active.Files(ctx, op.Commit)
		if err != nil {
			return err
		}
		packages, err := c.Store.PackagesContext(ctx)
		if err != nil {
			return err
		}
		c.inputCommit = op.Commit
		b, err = blueprint.Resolve(ctx, files, packages)
		if err != nil {
			return err
		}
		c.selectorNotes(b)
		if err = c.retainedBindings(ctx, active, b, state, scope); err != nil {
			return err
		}
		for _, s := range op.Plan.Steps {
			if s.Binding == nil {
				continue
			}
			run, ok := b.Runs[s.Binding.ID()]
			if !ok || b.Packages[run.Binding.Addon].Digest != s.PackageDigest {
				return errors.New("pinned package unavailable")
			}
		}
		ring, err := active.Keyring()
		if err != nil {
			return err
		}
		rebinds = providers.PlanRebind(ring, b.Objects, b.Needs, op)
	} else {
		var head string
		c.context = active.Name
		if point != nil && c.verb() == "apply" {
			reviewedHead, err = active.Head(ctx)
			if err != nil {
				return err
			}
			head = point.Selected[api.Blueprint]
			files, e := active.Files(ctx, head)
			if e != nil {
				return diagnostics.ErrRecoveryIncomplete.Detail("archived blueprint unavailable")
			}
			pkgs, e := c.Store.PackagesContext(ctx)
			if e != nil {
				return e
			}
			c.inputCommit = head
			b, err = blueprint.Resolve(ctx, files, pkgs)
		} else {
			b, head, scope, err = c.selected(ctx)
		}
		if err != nil {
			return err
		}
		if err = c.retainedBindings(ctx, active, b, state, scope); err != nil {
			return err
		}
		if len(api.SeparatedKeyPairs(b.Objects)) != 0 {
			ring, e := active.Keyring()
			if e != nil {
				return e
			}
			if err = providers.SeparateKeys(b.Objects, ring); err != nil {
				return err
			}
		}
		if c.path == "preflight" && scope != nil && scope.Selector != nil && !slices.ContainsFunc(b.Objects, scope.Matches) {
			return c.readiness(ctx, engine.Execution{Operation: &engine.Operation{Commits: map[string]string{api.Blueprint: head}}}, nil)
		}
		var enrollment []string
		if scope == nil && point == nil && !state.OpenIntents().HasRotation() && c.rotationSecret == "" && (c.verb() == "apply" || c.path == "preflight") {
			ring, e := active.Keyring()
			if e != nil {
				return e
			}
			scope, enrollment = providers.InstallationScope(b, state, ring)
		}
		p, err := c.build(b, scope)
		if err != nil {
			return err
		}
		if point != nil && c.verb() == "apply" {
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
		if err = pinLocalContent(ctx, working, b, p, commits, state); err != nil {
			return err
		}
		op = &engine.Operation{Command: c.operationCommand(), ReplannedFrom: c.replan, Account: c.Store.Account, Started: time.Now().UTC(), Commits: commits, ID: fmt.Sprintf("op-%x", operationID()), Commit: head, Scope: requested, Plan: p, PendingEnrollment: enrollment}
		if superseded != nil {
			op.Supersedes = superseded.ID
			if err = state.Supersede(op); err != nil {
				return err
			}
		}
	}
	if point != nil && c.verb() == "apply" {
		if !slices.Equal(point.Survivors, workspace.Survivors(b.Objects)) || len(point.Gaps) > 0 || point.Selected[api.Blueprint] != op.Commit || !maps.Equal(point.Selected, op.Commits) {
			if c.dry {
				c.result = map[string]any{"point": point, "desired": op.Commit, "blocked": "state.recovery-incomplete", "plan": op.Plan}
				return nil
			}
			return diagnostics.ErrRecoveryIncomplete.Detail("verify recovery gaps and pinned commits")
		}
	}
	if !continuing {
		if err = providers.ExpandWorkers(working, b, op, state); err != nil {
			return err
		}
	}
	// Embedded callers without a controller host have no package or
	// network installation authority. Resume and recovery retain their pins.
	if c.Controller != nil && (c.path == "apply" || c.inventory != nil) && !pending && point == nil && c.rotationSecret == "" {
		stop, e := c.prepareDependencies(ctx, working, b, op, state)
		if e != nil || stop {
			return e
		}
	}
	if err = c.releases(ctx, working, b, op, state, continuing); err != nil {
		return err
	}
	drivers, err := providers.Bind(ctx, c.Store, working, b, op, c.Local, continuing)
	if err != nil {
		return err
	}
	c.drivers = drivers
	progress := c.operationProgress(op)
	var prompt providers.CredentialPrompt
	if c.terminal() && (c.path == "apply" || c.inventory != nil || c.path == "preflight" && c.observe ||
		c.verb() == "apply" && (c.path == "operation resume" || c.path == "operation replan")) {
		prompt = func(ctx context.Context, label, part string) ([]byte, error) {
			resume := progress.pause()
			defer resume()
			value, err := c.hiddenPrompt(ctx, plain(label)+" "+part)
			if errors.Is(err, diagnostics.ErrLoggedInput) {
				return nil, diagnostics.ErrLoggedInput
			}
			return value, err
		}
	}
	logins := providers.BindAuthorization(drivers, prompt)
	defer logins.Close()
	if point != nil && !continuing {
		if err = providers.RecoverTrust(active, op, state); err != nil {
			return err
		}
	}
	if !continuing && point == nil && c.verb() == "apply" {
		if err = providers.PlanServiceCredentials(ctx, active, b.Objects, op, state); err != nil {
			return err
		}
		if err = providers.PlanScopedTrust(ctx, active, b, op, state, !pending); err != nil {
			return err
		}
	}
	if !continuing {
		if err = providers.ResolveServiceImages(ctx, op.Plan, drivers, state, point == nil && (c.verb() == "apply" || c.observe)); err != nil {
			return err
		}
	}
	run := engine.Execution{State: state, Operation: op, Drivers: drivers, Save: active.Save, Track: progress.tracker(), CheckStopped: c.workerCheck(active.ID, drivers), Dispatch: c.dispatcher(), Output: retainOutput(active, op.ID)}
	verifyOnly := point != nil && c.verb() == "apply" && len(point.Survivors) > 0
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
	if point == nil && c.verb() == "apply" && !continuing {
		rotation, err = providers.PlanRotation(ctx, &run, !pending)
		if err != nil {
			return err
		}
		if c.rotationSecret != "" {
			if rotation == nil {
				return errors.New("apply.pending-object: stage a new management credential with secret set first")
			}
			matched := false
			for _, obj := range b.Objects {
				if server, ok := obj.Spec.(*api.GitServerSpec); ok && obj.Metadata.Name == rotation.Record.Server && server.Managed != nil && server.Managed.ManagementTokenRef == c.rotationSecret {
					matched = true
				}
			}
			if !matched {
				return errors.New("apply.pending-object: the pending rotation belongs to another credential")
			}
		}
		if rotation != nil && len(op.Trust) > 0 {
			return errors.New("apply.pending-object: finish CA rotation separately")
		}
		if rotation != nil && len(rotation.Record.NewIDs) == 0 {
			return c.rotate(ctx, active, &run, logins, rotation, nil)
		}
	}
	decisions := run.Preview(ctx, c.verb() == "apply" || c.observe || point != nil)
	if rotation != nil && !slices.ContainsFunc(decisions, func(d engine.Decision) bool { return d.Decision != "unchanged" }) {
		return c.rotate(ctx, active, &run, logins, rotation, decisions)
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
	if c.rotationSecret != "" {
		return errors.New("apply.pending-object: review and apply pending consumer changes before retiring grants")
	}
	if len(op.PendingEnrollment) > 0 && c.dry {
		c.enrollmentNote(op.PendingEnrollment)
	}
	var effects []map[string]any
	if c.verb() == "apply" || c.path == "preflight" && c.observe {
		effects, err = providers.ReviewEffects(run, decisions)
		if err != nil {
			return err
		}
	}
	explainRootPolicy(decisions, op.Commit, continuing)
	if c.path == "preflight" {
		return c.readiness(ctx, run, decisions)
	}
	if point == nil {
		c.undeclaredNotes(b, state)
	}
	view := review(op.Plan, decisions)
	changes, earlier := c.inputChanges(ctx, working, b, op, state)
	annotateChanges(view, changes)
	preview := map[string]any{"commits": op.Commits, "plan": view, "continuation": continuing}
	rows := b.Selections(b.Objects)
	if state.Last != nil && state.Last.Commit != "" && state.Last.Commit != op.Commit {
		base := state.Last.Commit
		prior, ok := earlier[base]
		if !ok {
			prior = c.admissionAt(ctx, working, base)
		}
		if prior == nil {
			preview["selectionComparison"] = "unavailable"
		} else {
			rows = api.CompareSelections(prior.Selections(prior.Objects), rows)
			if len(rows) > 0 {
				preview["selectionBase"] = base
			}
		}
	}
	if len(rows) > 0 {
		preview["selections"] = rows
	}
	if len(changes) > 0 {
		preview["inputChanges"] = changes
	}
	if len(op.PendingEnrollment) > 0 {
		preview["pendingEnrollment"] = op.PendingEnrollment
	}
	if c.verb() == "diff" && c.observe {
		if notes := providers.OperatorDifferences(ctx, run); len(notes) > 0 {
			preview["operatorDifferences"] = notes
		}
	}
	if len(op.Tools) > 0 {
		preview["tools"] = op.Tools
	}
	if len(op.ReleaseTargets) > 0 {
		preview["releaseTargets"] = op.ReleaseTargets
		if len(op.ReleaseRebuild) > 0 {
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
	if len(op.Credentials) > 0 {
		preview["credentialChanges"] = op.Credentials
		for _, name := range slices.Sorted(maps.Keys(op.Credentials)) {
			effects = append(effects, map[string]any{"class": "access", "object": "Secret/" + name, "action": "switch", "transition": op.Credentials[name]})
		}
	}
	if len(rebinds) > 0 {
		preview["credentialRebinds"] = rebinds
		effects = append(effects, providers.RebindEffects(op.Plan, rebinds, op.ContinuedFrom)...)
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
	if point != nil && c.verb() == "apply" {
		data, err := json.Marshal(preview)
		if err != nil {
			return err
		}
		effects = append(effects, map[string]any{"class": "trust", "object": active.Name, "identity": active.ID, "planSHA256": fmt.Sprintf("%x", sha256.Sum256(data)), "independentCopy": "unverified"})
	}
	idle := point == nil && c.replan == "" && (len(decisions) == 0 || !continuing && !slices.ContainsFunc(decisions, func(d engine.Decision) bool { return d.Decision != "unchanged" }))
	if c.verb() == "apply" && (len(effects) > 0 || c.dry && !idle) && !slices.ContainsFunc(decisions, func(d engine.Decision) bool { return d.Decision == "blocked" }) {
		if err = c.sensitive(active.ID, op.Scope, point, op.Commits, effects, preview); err != nil {
			return err
		}
	} else if len(effects) == 0 && c.accept != "" && !c.dry && idle {
		return errors.New("safety.acceptance-required: the plan changes nothing")
	}
	if c.verb() == "diff" || c.dry {
		if c.verb() == "diff" && c.changesDir != "" {
			if err = writeChanges(c.changesDir, changes, earlier, b); err != nil {
				return err
			}
			preview["outputDir"] = c.changesDir
		}
		if c.exitCode && slices.ContainsFunc(decisions, func(d engine.Decision) bool { return d.Decision != "unchanged" }) {
			c.code = 1
		}
		return ctx.Err()
	}
	if err := c.blockedPreview(decisions); err != nil {
		return err
	}
	if idle && (len(op.PendingEnrollment) > 0 || scope != nil || c.bindings || len(decisions) == 0 || state.OpenIntents().HasRotation() || providers.TrustPending(op)) {
		c.finish(view, state, nil)
		c.enrollmentNote(op.PendingEnrollment)
		return nil
	}
	if !idle && len(effects) == 0 {
		if err = c.sensitive(active.ID, op.Scope, point, op.Commits, nil, preview); err != nil {
			return err
		}
	}
	if err = logins.Collect(ctx, decisions, c.announceLogins(progress)); err != nil {
		return err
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
		active.NoteOperation(op.ID)
		ctx = runner.WithOperationLock(ctx, lock)
	}
	held, err := active.Recovery()
	if err != nil || !reflect.DeepEqual(held, point) {
		return errors.New("state.recovery-required")
	}
	if err = c.checkController(point); err != nil {
		return err
	}
	current, err := c.planRecords(ctx, active)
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
	} else if len(rebinds) > 0 {
		ring, err := active.Keyring()
		if err != nil {
			return err
		}
		if !providers.CheckRebind(ring, rebinds) {
			return errors.New("operation changed during review")
		}
	}
	if point == nil {
		if err = providers.VerifyServiceCredentials(ctx, active, op, state); err != nil {
			return err
		}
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
			return diagnostics.ErrRecoveryIncomplete.Detail("survivor evidence changed during review")
		}
		if err = c.checkController(point); err != nil {
			return err
		}
		if err = claims.Restore(ctx); err != nil {
			return err
		}
	}
	if idle {
		// A full read-only pass can verify a new Git revision even when
		// every effective request was unchanged. Keep the last operation.
		if !slices.Equal(decisions, run.Preview(ctx, true)) {
			return errors.New("observations changed during verification")
		}
		before := state.Last
		op.Complete = true
		op.Ended = time.Now().UTC()
		state.Last = op
		workspace.CaptureCheckpoint(state)
		state.Last = before
		c.finish(view, state, nil)
		if err = active.Save(state); err != nil {
			return err
		}
		return active.MarkApplied(ctx, op.Commits)
	}
	err = run.Execute(ctx, decisions)
	if state.Last == op && c.Controller != nil {
		if scheduleErr := c.syncTimers(ctx, active, state); scheduleErr != nil {
			err = errors.Join(err, scheduleErr)
		}
	}
	if state.Last == op {
		c.loadLogHints(active, state)
		c.finish(view, state, op)
	}
	if err != nil {
		return err
	}
	if point == nil && providers.TrustPending(op) {
		return errors.New("apply.pending-object: verify the CA rollout for every consumer and repeat apply with all affected consumers")
	}
	if state.OpenIntents().HasRotation() && point == nil {
		return errors.New("apply.pending-object: verify an independent backup of the new credentials and repeat apply with all affected consumers to retire previous managed Git grants")
	}
	if op.Complete && len(op.PendingEnrollment) > 0 {
		c.enrollmentNote(op.PendingEnrollment)
		return nil
	}
	if point == nil && op.Command == "apply" && op.Complete && scope == nil && !c.bindings {
		workspace.CaptureCheckpoint(state)
		if err = active.Save(state); err != nil {
			return err
		}
		if err = active.MarkApplied(ctx, op.Commits); err != nil {
			return err
		}
	}
	if point != nil {
		if err = c.checkController(point); err != nil {
			return err
		}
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
	c.context = active.Name
	state, err := active.Records()
	if err != nil {
		return err
	}
	if c.raw || c.step != "" || c.attempt != 0 {
		return c.rawLogs(ctx, active, state)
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
		running := c.follow && active.RunningOperation(id)
		events, err := active.Events(id)
		if err != nil {
			return err
		}
		if c.output == "text" && c.follow {
			for ; sent < len(events); sent++ {
				e := events[sent]
				if _, err = fmt.Fprint(c.Out, c.eventLine(e)); err != nil {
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
	if err := c.sensitive(active.ID, op.Scope, point, op.Commits, history.Effects, preview); err != nil || c.dry {
		return err
	}
	release, err := active.Maintenance()
	if err != nil {
		return err
	}
	defer release()
	current, err := c.planRecords(ctx, active)
	if err != nil || !reflect.DeepEqual(current, state) {
		return diagnostics.ErrRecoveryIncomplete.Detail("recorded effects changed")
	}
	check := *op
	if err = active.PinCredentials(&check, false); err != nil || providers.RecoverTrust(active, &check, state) != nil || !maps.Equal(check.SecretVersions, op.SecretVersions) {
		return diagnostics.ErrRecoveryIncomplete.Detail("credentials changed")
	}
	if err = c.checkController(point); err != nil {
		return err
	}
	if err = active.RecordHistoryIntent(point, history.Effects); err != nil {
		return err
	}
	return history.Restore(ctx, func() error { return c.checkController(point) })
}

// pinLocalContent only reads the selected Git copies. A readiness check
// never stages initial content or publishes a branch.
func pinLocalContent(ctx context.Context, working workspace.Context, b *blueprint.Admission, p *plan.Plan, commits map[string]string, state *engine.State) error {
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
	return p.PinContent(b, commits, read, func(id string) bool { return state.Records[id].Outcome != "" || len(state.Retired[id]) > 0 })
}
