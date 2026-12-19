package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/trust"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) retirementSelection(b *blueprint.Admission, state *engine.State) (*plan.Plan, error) {
	if err := c.checkDisposition(); err != nil {
		return nil, err
	}
	named := map[string]bool{}
	if c.selector != "" {
		names, err := labelNames(b.Objects, api.Kind(c.kind), c.selector, false)
		if err != nil {
			return nil, err
		}
		if c.target != "" && len(names) != 1 {
			return nil, invalid("--target requires exactly one selected AddonBinding")
		}
		for _, n := range names {
			named[c.kind+"/"+n] = true
		}
	} else if c.name != "" {
		ids, err := c.namedObjects()
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if named[id] {
				return nil, invalid("invalid name list")
			}
			named[id] = true
		}
	}
	declared := map[string]bool{}
	for _, o := range b.Objects {
		declared[o.Identity()] = true
	}
	recorded := map[string]bool{}
	for _, rec := range state.Records {
		recorded[rec.Object] = true
	}
	for id := range named {
		if !declared[id] && !recorded[id] {
			return nil, fmt.Errorf("cli.unknown-object: %s", id)
		}
	}
	selected := map[string]bool{}
	targets := map[string]bool{}
	hasObjects := false
	for id, r := range state.Records {
		if c.kind != "" && !strings.HasPrefix(r.Object, c.kind+"/") || len(named) > 0 && !named[r.Object] {
			continue
		}
		if strings.HasPrefix(r.Object, "AddonBinding/") {
			if r.Recipe == nil || r.Recipe.Binding == nil || r.Recipe.ID != id || r.Recipe.Object != r.Object || r.Recipe.Target == "" {
				return nil, errors.New("destroy.in-use: missing target record")
			}
			if c.target != "" && c.target != r.Recipe.Binding.TargetName {
				continue
			}
			if _, ok := b.Runs[r.Recipe.Binding.ID()]; c.undeclared && ok {
				continue
			}
			targets[r.Recipe.Binding.ID()] = true
		} else if c.undeclared && declared[r.Object] {
			continue
		}
		if strings.HasPrefix(id, "Secret/") || strings.HasPrefix(id, "MachineImage/") {
			if len(named) > 0 {
				return nil, errors.New("catalog and keyring content are retained")
			}
			continue
		}
		if r.Recipe == nil {
			hasObjects = true
		}
		selected[id] = true
	}
	if hasObjects && (c.disposition == "retain" || c.disposition == "detach") {
		return nil, errors.New("destroy.disposition-required: ordinary resources only support removal")
	}
	if c.target != "" && len(targets) != 1 || len(targets) > 0 && !c.all && c.verb() == "destroy" && c.disposition == "" {
		return nil, errors.New("destroy.disposition-required")
	}
	// A native cluster purge removes owned Ceph resources in the same
	// operation. Never fold external consumers or replication into it.
	members := map[string][]string{}
	grouped := map[string]bool{}
	if c.verb() == "destroy" {
		for parent := range selected {
			// MACHINES-68: the install step deletes the VM its allocation made.
			if alloc := parent + "/allocate"; selected[alloc] && state.Records[alloc].Action == "allocate" && state.Records[alloc].Object == parent && state.Records[parent].Object == parent {
				members[parent] = []string{alloc}
				grouped[alloc] = true
				continue
			}
			if !strings.HasPrefix(parent, "CephCluster/") {
				continue
			}
			ids, err := providers.OwnedCephResources(parent, state)
			if err != nil {
				return nil, err
			}
			members[parent] = ids
			for _, id := range ids {
				selected[id] = true
				grouped[id] = true
			}
		}
	}
	released := map[string]bool{}
	if c.all && c.verb() == "destroy" {
		var err error
		if released, err = c.teardownRuns(b, state, selected, members, grouped); err != nil {
			return nil, err
		}
	}
	var users []string
	check := func(id string, needs []string) {
		if selected[id] || !hasObjects && c.disposition == "retain" {
			return
		}
		for _, need := range needs {
			if selected[need] {
				// These two edges describe the previous publication itself.
				// Withdrawal verifies the root and branch before releasing them.
				child, parent := state.Records[need], state.Records[id]
				if !hasObjects && (c.disposition == "detach" || c.disposition == "remove") && child.Action == "reconcile" && child.Recipe != nil && child.Recipe.Binding != nil &&
					(parent.Action == "publish" && id == "GitRepository/"+child.Recipe.Binding.RepositoryRef || parent.Action == "activate" && strings.HasSuffix(id, " on "+child.Recipe.Target+"/activate")) {
					continue
				}
				users = append(users, id+" uses "+need)
			}
		}
	}
	for id, r := range state.Records {
		check(id, r.Needs)
	}
	for id, history := range state.Retired {
		if len(history) > 0 && history[len(history)-1].Outcome == "detached" {
			check("detached "+id, history[len(history)-1].Needs)
		}
	}
	for id, needs := range b.Needs {
		if c.all || c.verb() == "forget" {
			continue
		}
		if _, recorded := state.Records[id]; !recorded && len(state.Retired[id]) == 0 {
			needs = slices.DeleteFunc(slices.Clone(needs), func(need string) bool { return neverCreated(state, need) })
		}
		check(id, needs)
	}
	if len(users) > 0 {
		slices.Sort(users)
		return nil, fmt.Errorf("destroy.in-use: retire dependents first (%s)", strings.Join(slices.Compact(users), ", "))
	}
	p := &plan.Plan{Goals: slices.Sorted(maps.Keys(selected))}
	order := revertOrder(state, p.Goals)
	visiting, done := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if !selected[id] || done[id] || grouped[id] {
			return nil
		}
		if visiting[id] {
			return errors.New("plan.cycle")
		}
		visiting[id] = true
		r := state.Records[id]
		needs := slices.DeleteFunc(slices.Clone(order[id]), func(dep string) bool { return slices.Contains(members[id], dep) })
		for _, child := range members[id] {
			for _, dep := range state.Records[child].Needs {
				if dep != id && !slices.Contains(members[id], dep) && !slices.Contains(needs, dep) {
					needs = append(needs, dep)
				}
			}
		}
		for _, dep := range needs {
			if err := visit(dep); err != nil {
				return err
			}
		}
		action := "destroy"
		if c.verb() == "forget" {
			action = "forget"
		} else if r.Recipe != nil {
			if !c.all {
				action = c.disposition
			} else if released[id] {
				action = "release"
			}
		} else if r.Creator == "" || r.Action == "inventory" {
			action = "release"
		}
		if action == "destroy" {
			original := plan.Step{Object: r.Object, Action: r.Action}
			if err := original.CheckRemoval(); err != nil {
				return err
			}
		}
		step := plan.Step{ID: id, RetireWith: members[id], Object: r.Object, Action: action, Request: r.Request, Needs: needs, Initial: r.Initial, Immutable: r.Immutable}
		if action == "destroy" && strings.HasPrefix(id, "Machine/") {
			step.Timeout = "5h"
		}
		if r.Recipe != nil {
			step.Target, step.Binding, step.PackageDigest, step.Timeout = r.Recipe.Target, r.Recipe.Binding, r.Recipe.PackageDigest, r.Recipe.Timeout
		}
		p.Steps = append(p.Steps, step)
		done[id] = true
		return nil
	}
	for _, id := range p.Goals {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	slices.Reverse(p.Steps)
	return p, nil
}

// PACKAGES-25: a removal that runs an undo names its playbook in the data-loss effect.
func retirementEffects(s plan.Step, rec engine.Record, driver engine.Driver, receiver string) []map[string]any {
	var effects []map[string]any
	if rec.Action == "ansible" && s.Action == "remove" {
		effects = append(effects, map[string]any{"class": "access", "object": rec.Object, "action": "revoke", "step": s.ID, "identity": rec.Identity, "request": rec.Request})
	}
	loss := map[string]any{"class": "data-loss", "object": s.Object, "step": s.ID, "action": s.Action, "request": rec.Request, "identity": rec.Identity, "receiver": receiver, "inventory": rec.Receipts}
	if u, ok := driver.(engine.Undoer); ok && s.Action == "remove" {
		loss["undo"] = u.Undo()
	}
	return append(effects, loss)
}

// PACKAGES-56: the reverted step retires first, so no reconciler holds what
// the undo reverts. Steps that retired before the undo retire before it too.
// A dependent acts only after what it needs is done, so a step that never
// finished an attempt cannot have a declared dependent in use (DESTROY-6).
func neverCreated(state *engine.State, step string) bool {
	r := state.Records[step]
	return r.Outcome != "done" && r.Identity == "" && r.PriorAttempt == 0 && len(r.Receipts) == 0 && len(state.Retired[step]) == 0
}

func revertOrder(state *engine.State, selected []string) map[string][]string {
	needs := map[string][]string{}
	for _, id := range selected {
		needs[id] = slices.Clone(state.Records[id].Needs)
	}
	for _, id := range selected {
		r := state.Records[id]
		k := ""
		if r.Recipe != nil {
			k = r.Recipe.Reverts
		}
		if _, ok := needs[k]; !ok || !slices.Contains(r.Needs, k) {
			continue
		}
		for _, other := range selected {
			if other != k && slices.Contains(state.Records[other].Needs, id) {
				needs[other] = append(needs[other], k)
			}
		}
		needs[id] = append(slices.DeleteFunc(needs[id], func(dep string) bool { return dep == k }), state.Records[k].Needs...)
		needs[k] = append(needs[k], id)
	}
	return needs
}

// Rebuild the recorded request from its immutable Git tree, including
// dependencies removed from the current blueprint. Never redirect deletion
// to an endpoint from a newer revision.
func (c *command) removal(ctx context.Context, active workspace.Context, r engine.Record, s plan.Step, run *engine.Retirement, moved *[]engine.Rebind, current *blueprint.Admission, effects *[]map[string]any) error {
	files, err := active.Files(ctx, r.Commit)
	if err != nil {
		return err
	}
	catalog, err := c.Store.PackagesContext(ctx)
	if err != nil {
		return err
	}
	b, err := blueprint.Resolve(ctx, files, catalog)
	if err != nil {
		return err
	}
	kind, name, ok := strings.Cut(r.Object, "/")
	if !ok || s.ID != r.Object {
		return errors.New("unsupported retirement scope")
	}
	p, err := plan.Build(b, &api.TargetSet{Kind: api.Kind(kind), Names: []string{name}}, false)
	if err != nil {
		return err
	}
	// Keep the historical request and endpoints. Only removal policy comes
	// from the blueprint pinned by this destroy (MACHINES-47).
	if kind == "Machine" {
		if err := diskPolicy(b, current, r, effects); err != nil {
			return err
		}
	}
	op := &engine.Operation{Plan: p, ID: r.Creator}
	drivers, err := providers.Bind(ctx, c.Store, active, b, op, c.Local, false)
	if err != nil {
		return err
	}
	if err = providers.ResolveServiceImages(ctx, p, drivers, run.State, false); err != nil {
		return err
	}
	if err = active.AdoptUnproduced(r.Object, r.Pins, op.SecretVersions); err != nil {
		return err
	}
	rebinds, err := providers.RemovalRebinds(b.Objects, b.Needs, p, s.ID, r.Pins, op.SecretVersions)
	if err != nil {
		return err
	}
	*moved = append(*moved, rebinds...)
	if len(p.Steps) == 0 || p.Steps[len(p.Steps)-1].ID != s.ID || p.Steps[len(p.Steps)-1].Request != r.Request {
		return errors.New("recorded request unavailable")
	}
	run.Drivers[s.ID] = drivers[s.ID]
	for _, id := range s.RetireWith {
		child := run.State.Records[id]
		if child.Object == r.Object {
			// Another step of this object, bound and checked with it. It
			// presents the same logins, so its own pins need the same review.
			grouped, err := providers.RemovalRebinds(b.Objects, b.Needs, p, id, child.Pins, op.SecretVersions)
			if err != nil {
				return err
			}
			*moved = append(*moved, grouped...)
			run.Drivers[id], run.Check[id] = drivers[id], func(context.Context, engine.Record) error { return nil }
			continue
		}
		if err := c.removal(ctx, active, child, plan.Step{ID: id, Object: id, Request: child.Request}, run, moved, current, effects); err != nil {
			return err
		}
	}
	run.Check[s.ID] = func(ctx context.Context, current engine.Record) error {
		if len(s.RetireWith) > 0 && current.Outcome == "done" {
			for _, id := range s.RetireWith {
				rec := run.State.Records[id]
				driver := run.Drivers[id]
				if driver == nil || run.Check[id](ctx, rec) != nil {
					return errors.New("destroy.in-use: unverified cluster resource")
				}
				o, err := driver.Observe(ctx, plan.Step{ID: id, Object: rec.Object, Action: rec.Action, Request: rec.Request, Immutable: rec.Immutable}, rec)
				if err != nil || !o.Verified || o.Identity != rec.Identity || o.Pin != rec.ApprovedPin || !slices.Equal(o.Receipts, rec.Receipts) {
					return errors.New("destroy.in-use: unverified cluster resource")
				}
			}
		}
		for _, step := range p.Steps[:len(p.Steps)-1] {
			if slices.Contains(s.RetireWith, step.ID) {
				continue
			}
			rec := run.State.Records[step.ID]
			if drivers[step.ID] == nil || rec.Identity == "" || rec.Request != step.Request {
				return fmt.Errorf("unverified dependency %s", step.ID)
			}
			o, err := drivers[step.ID].Observe(ctx, step, rec)
			if err != nil || o.State != "present" || !o.Verified || o.Identity != rec.Identity {
				return diagnostics.ErrIdentityMismatch.Detailf("%s", step.ID)
			}
		}
		return nil
	}
	return nil
}

func destroyLosesData(id string) bool {
	kind, _, _ := strings.Cut(id, "/")
	contract, ok := plan.Contract(api.Kind(kind))
	return ok && contract.DataLoss
}

func (c *command) checkRetirement() error {
	if c.selector != "" {
		if c.undeclared || c.all || c.name != "" || c.kind == "" {
			return invalid("use --selector with --kind alone, removed declarations require explicit names")
		}
		if _, err := api.ParseSelector(c.selector); err != nil {
			return invalid(err.Error())
		}
	}
	filtered := c.name != "" || c.selector != ""
	if c.all && (c.undeclared || filtered || c.kind != "") || !c.all && !c.undeclared && !filtered || c.selector != "" && c.kind == "" || c.kind != "" && api.Kind(c.kind).Location() != api.Input {
		return invalid("select --all, --kind with --name or --selector, --name with <Kind>/<name> entries, or --undeclared with optional filters")
	}
	if c.name != "" {
		_, err := c.namedObjects()
		return err
	}
	return nil
}

// DESTROY-57: without --kind every entry of --name carries its own kind.
func (c *command) namedObjects() ([]string, error) {
	var ids []string
	for n := range strings.SplitSeq(c.name, ",") {
		kind, name, qualified := strings.Cut(n, "/")
		switch {
		case n == "" || strings.TrimSpace(n) != n:
		case c.kind != "" && !qualified:
			ids = append(ids, c.kind+"/"+n)
			continue
		case c.kind == "" && qualified && name != "" && !strings.Contains(name, "/") && api.Kind(kind).Location() == api.Input:
			ids = append(ids, n)
			continue
		}
		return nil, invalid("use --kind with plain names, or <Kind>/<name> entries of blueprint kinds without --kind")
	}
	return ids, nil
}

// DESTROY-58: name the removal that also selects every record it missed.
func (c *command) coverMissed(err error, p *plan.Plan) error {
	var missed *engine.Uncovered
	if !errors.As(err, &missed) {
		return err
	}
	var retained []string
	for _, id := range missed.Objects {
		kind, _, ok := strings.Cut(id, "/")
		if !ok || kind == string(api.Secret) || kind == string(api.MachineImage) || api.Kind(kind).Location() != api.Input {
			retained = append(retained, id)
		}
	}
	if len(retained) > 0 {
		next := "bootwright operation resume --context " + c.context + " --id " + missed.Operation + " --dry-run"
		return engine.Remedy{Next: next, Err: fmt.Errorf("%w; no removal selects %s, continue the unfinished operation instead", err, strings.Join(retained, ", "))}
	}
	objects := slices.Clone(missed.Objects)
	for _, s := range p.Steps {
		objects = append(objects, s.Object)
	}
	slices.Sort(objects)
	next := "bootwright " + c.verb() + " --context " + c.context + " --name " + strings.Join(slices.Compact(objects), ",")
	if c.disposition != "" {
		next += " --disposition " + c.disposition
	}
	next += " --dry-run"
	return engine.Remedy{Next: next, Err: fmt.Errorf("%w; preview the removal that also selects them", err)}
}

func (c *command) retire(ctx context.Context) error {
	if c.verb() == "forget" && !c.dry && (!c.terminal() || c.output != "text") {
		return errors.New("cli.not-confirmed: forget requires an attended terminal")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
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
	if state.OpenIntents().HasRotation() || state.Last != nil && providers.TrustPending(state.Last) {
		return errors.New("apply.pending-object: finish credential rotation before retirement")
	}
	point, err := active.Recovery()
	if err != nil || point != nil {
		return errors.New("state.recovery-required")
	}
	if err = c.checkDisposition(); err != nil {
		return err
	}
	fields := []any{c.all, c.undeclared, c.kind, c.name, c.target, c.disposition}
	if c.selector != "" {
		fields = append(fields, c.selector)
	}
	scope, _ := json.Marshal(fields)
	var prior, superseded *engine.Operation
	if c.replan == "" {
		superseded = state.Supersedable(c.verb(), string(scope))
	}
	if superseded == nil {
		if prior, err = state.PendingPlan(c.verb(), string(scope), c.replan); err != nil {
			return err
		}
	}
	if c.verb() == "destroy" && (prior == nil || c.replan != "") {
		if err = c.syncBefore(ctx, active, state); err != nil {
			return err
		}
	}
	c.context = active.Name
	b, head, err := c.load(ctx)
	if err != nil {
		return err
	}
	op := &engine.Operation{ID: fmt.Sprintf("op-%x", operationID()), Started: time.Now().UTC(), Account: c.Store.Account, Command: c.verb(), Commit: head, Commits: map[string]string{api.Blueprint: head}, Scope: string(scope)}
	op.ReplannedFrom = c.replan
	if prior != nil {
		c.consentOperation = prior.ID
	}
	if prior != nil && c.replan == "" {
		if prior.Commit != head {
			return errors.New("apply.pending-object: resume the unfinished operation")
		}
		op.ContinuedFrom = prior.PlanID()
		op.Plan = prior.Plan
	} else {
		op.Plan, err = c.retirementSelection(b, state)
		if err != nil {
			return err
		}
	}
	if superseded != nil {
		op.Supersedes = superseded.ID
		if err = state.Supersede(op); err != nil {
			return c.coverMissed(err, op.Plan)
		}
	}
	run := engine.Retirement{Receivers: map[string]string{}, State: state, Operation: op, Drivers: map[string]engine.Driver{}, Check: map[string]func(context.Context, engine.Record) error{}, Save: active.Save, Track: c.operationProgress(op).tracker(), Output: retainOutput(active, op.ID)}
	run.CheckStopped, run.Dispatch = c.workerCheck(active.ID, run.Drivers), c.dispatcher()
	run.Cleanup = func(id string, r engine.Record) error {
		name, machine := strings.CutPrefix(id, "Machine/")
		if !machine {
			return nil
		}
		hosts, err := active.Hosts()
		if err != nil {
			return err
		}
		if _, found := hosts.Find(name); found {
			hosts.Hosts = slices.DeleteFunc(hosts.Hosts, func(h trust.Record) bool { return h.Machine == name })
			if err = active.SaveHosts(hosts); err != nil {
				return err
			}
		}
		return c.Store.ReleaseRecorded(active.ID, r.Object, providers.RecordedClaim(r))
	}
	// Reconstruct each reviewed inverse in isolation. No driver may see a
	// half-populated registry, and effects must retain their plan order.
	parts := make([]engine.Retirement, len(op.Plan.Steps))
	reviews := make([][]map[string]any, len(parts))
	rebinds := make([][]engine.Rebind, len(parts))
	err = parallel.Each(ctx, len(parts), func(ctx context.Context, i int) error {
		s := op.Plan.Steps[i]
		run := engine.Retirement{State: state, Receivers: map[string]string{}, Drivers: map[string]engine.Driver{}, Check: map[string]func(context.Context, engine.Record) error{}}
		var effects []map[string]any
		rec, ok := state.Records[s.ID]
		if !ok {
			return nil
		}
		if s.Binding != nil && s.Action != "forget" && s.Action != "release" {
			if s.Action != "retain" {
				if s.Action != "detach" && s.Action != "remove" {
					return errors.New("destroy.in-use: verified withdrawal required")
				}
				files, err := active.Files(ctx, rec.Commit)
				if err != nil {
					return err
				}
				catalog, err := c.Store.PackagesContext(ctx)
				if err != nil {
					return err
				}
				original, err := blueprint.Resolve(ctx, files, catalog)
				if err != nil {
					return err
				}
				driver, receiver, err := providers.BindingRetirement(c.Store, active, original, rec, s, c.Local)
				if err != nil {
					return err
				}
				run.Drivers[s.ID] = driver
				run.Receivers[s.ID] = receiver
				if writer, ok := driver.(engine.Withdrawer); ok {
					effects = append(effects, map[string]any{"class": "trust", "action": "withdraw", "object": s.Object, "step": s.ID, "repository": s.Binding.RepositoryRef, "base": rec.Sources[s.Binding.RepositoryRef], "commit": writer.Withdrawal()})
				}
				effects = append(effects, retirementEffects(s, rec, driver, receiver)...)
			}
			run.Check[s.ID] = func(ctx context.Context, current engine.Record) error { return c.checkRecipe(ctx, active, rec, state) }
		}
		if s.Action == "destroy" {
			for _, id := range s.RetireWith {
				child := state.Records[id]
				action := "purge-with-cluster"
				if child.Recipe != nil {
					action = "remove-with-target"
				} else if child.Object == s.Object {
					action = "remove-with-machine"
				}
				effects = append(effects, map[string]any{"class": "data-loss", "object": id, "identity": child.Identity, "request": child.Request, "inventory": child.Receipts, "step": s.ID, "action": action})
			}
			var moved []engine.Rebind
			if err := c.removal(ctx, active, rec, ownParts(s, state), &run, &moved, b, &effects); err != nil {
				if errors.Is(err, engine.AwaitingInput) {
					return fmt.Errorf("%s: %w", s.ID, engine.RemovalInput(s, err))
				}
				return err
			}
			rebinds[i] = moved
			effects = append(effects, providers.RebindEffects(op.Plan, moved, "")...)
		}
		if s.Action == "forget" || s.Action == "destroy" && destroyLosesData(s.ID) {
			effects = append(effects, map[string]any{"class": "data-loss", "object": s.Object, "identity": rec.Identity, "request": rec.Request, "creator": rec.Creator, "action": s.Action, "step": s.ID, "inventory": rec.Receipts})
		}
		parts[i], reviews[i] = run, effects
		return nil
	})
	if err != nil {
		return err
	}
	var effects []map[string]any
	for i, part := range parts {
		maps.Copy(run.Drivers, part.Drivers)
		maps.Copy(run.Check, part.Check)
		maps.Copy(run.Receivers, part.Receivers)
		effects = append(effects, reviews[i]...)
		op.Rebound = append(op.Rebound, rebinds[i]...)
	}
	decisions, err := run.Preview(ctx)
	if err != nil {
		return err
	}
	for _, effect := range effects {
		if id, ok := effect["step"].(string); ok {
			for _, d := range decisions {
				if d.Step == id {
					effect["review"] = d.Pin
					break
				}
			}
		}
	}
	view := review(op.Plan, decisions)
	preview := map[string]any{"plan": view, "commit": head}
	if op.Supersedes != "" {
		preview["supersedes"] = op.Supersedes
	}
	if c.replan != "" {
		changes := state.Compare(op)
		preview["changes"], preview["replannedFrom"], preview["previousCommits"] = changes, c.replan, state.Last.Commits
		if len(changes.Protected) > 0 && !c.dry {
			return errors.New("apply.pending-object: protected attempt or prerequisite changed")
		}
	}
	var retained []string
	for _, s := range op.Plan.Steps {
		if state.Records[s.ID].Action == "claim" || s.Action == "release" && strings.HasPrefix(s.ID, "Machine/") && state.Records[s.ID].Action != "inventory" {
			retained = append(retained, s.ID+" and its disks")
		}
	}
	if c.all && c.verb() == "destroy" {
		goals := map[string]bool{}
		for _, id := range op.Plan.Goals {
			goals[id] = true
		}
		t := teardown{b, state, goals}
		retained = append(retained, t.leftInPlace(op.Plan)...)
		if lines := t.overridden(op.Plan); len(lines) > 0 {
			preview["overriddenChoices"] = lines
		}
	}
	if len(retained) > 0 {
		preview["leftInPlace"] = retained
	}
	if c.verb() == "forget" {
		preview["mayStillExist"] = append(slices.Clone(op.Plan.Goals), registrationsLeft(op.Plan.Steps, state.Records)...)
	}
	c.result = preview
	if len(decisions) == 0 && c.replan == "" {
		if c.all && c.verb() == "destroy" {
			reserved, held, err := c.Store.InspectClaims(active.ID)
			if err != nil {
				return err
			}
			if len(held) > 0 {
				return fmt.Errorf("destroy.in-use: empty plan with installation claims for %s. Reconcile these claims with operation history before deleting the context", strings.Join(held, ", "))
			}
			if len(reserved) > 0 {
				preview["hardware"] = quantity(len(reserved), "pre-install reservation") + " retained until context deletion"
				preview["next"] = "bootwright context delete --name " + active.Name + " --dry-run"
			}
		}
		// An empty removal still closes the operation it supersedes.
		if superseded == nil {
			return nil
		}
	}
	if err = c.sensitive(active.ID, op.Scope, nil, op.Commits, effects, preview); err != nil || c.dry {
		return err
	}
	unlock, err := active.Hold()
	if err != nil {
		return err
	}
	defer unlock()
	active.NoteOperation(op.ID)
	current, err := c.planRecords(ctx, active)
	if err != nil || !reflect.DeepEqual(current, state) {
		return errors.New("operation changed during review")
	}
	tip, err := active.Head(ctx)
	if err != nil || tip != head {
		return errors.New("blueprint changed during review")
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
	return err
}

// OS-56: forget names each recorded consumer that may still be registered.
func registrationsLeft(steps []plan.Step, records map[string]engine.Record) []string {
	var left []string
	for _, s := range steps {
		for _, rc := range records[s.ID].Receipts {
			if rc.Kind == providers.ConsumerReceipt {
				left = append(left, s.ID+" subscription consumer "+rc.UID+" at "+rc.Name)
			}
		}
	}
	return left
}

func diskPolicy(recorded, current *blueprint.Admission, r engine.Record, effects *[]map[string]any) error {
	hardware := func(b *blueprint.Admission) (*api.MachineHardware, bool) {
		for _, o := range b.Objects {
			if o.Identity() == r.Object {
				return o.Spec.(*api.MachineSpec).Hardware, true
			}
		}
		return nil, false
	}
	h, _ := hardware(recorded)
	if h == nil || h.HostRef == "" || h.RootDisk == nil {
		return nil
	}
	if now, ok := hardware(current); ok {
		if err := matchPolicies(h, now); err != nil {
			return fmt.Errorf("%s: %w", r.Object, err)
		}
	}
	add := func(serial, wwn, method string) {
		if method == "" {
			method = "retain"
		}
		*effects = append(*effects, map[string]any{"class": "data-loss", "step": r.Object, "object": r.Object, "identity": r.Identity, "action": method, "serialNumber": serial, "wwn": wwn})
	}
	serial, wwn := h.RootDisk.SerialNumber, h.RootDisk.WWN
	for _, rc := range r.Receipts {
		if rc.Kind == "RootDisk" && rc.Basis == r.Identity {
			serial, wwn = rc.Name, rc.UID
		}
	}
	add(serial, wwn, h.RootDisk.OnRemoval)
	for _, d := range h.DataDisks {
		add(d.SerialNumber, d.WWN, d.OnRemoval)
	}
	return nil
}

func matchPolicies(h, now *api.MachineHardware) error {
	mismatch := errors.New("destroy.in-use: physical disk identity changed")
	if now == nil || now.HostRef != h.HostRef || now.RootDisk == nil || len(h.DataDisks) != len(now.DataDisks) {
		return mismatch
	}
	a, b := *h.RootDisk, *now.RootDisk
	a.OnRemoval = b.OnRemoval
	if !reflect.DeepEqual(a, b) {
		return mismatch
	}
	bySerial := map[string]api.DataDisk{}
	for _, d := range now.DataDisks {
		bySerial[d.SerialNumber] = d
	}
	for i, d := range h.DataDisks {
		next, ok := bySerial[d.SerialNumber]
		if !ok || d.SerialNumber == "" || d.WWN != next.WWN || d.SizeBytes != next.SizeBytes {
			return mismatch
		}
		delete(bySerial, d.SerialNumber)
		h.DataDisks[i].OnRemoval = next.OnRemoval
	}
	h.RootDisk.OnRemoval = b.OnRemoval
	return nil
}
