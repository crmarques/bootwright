package cli

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

var pendingReplacement = workspace.ErrReplacementPending

func (c *command) checkReplacement() error {
	member := c.newMember != "" && c.oldDisk == "" && c.newDisk == "" && c.newMember != c.oldMember
	disk := c.kind == "CephCluster" && c.newMember == "" && c.oldDisk != "" && c.newDisk != "" && c.oldDisk != c.newDisk
	capability, ok := plan.Contract(api.Kind(c.kind))
	if c.name == "" || !ok || capability.Replace != plan.ReplaceAttended || c.oldMember == "" || !member && !disk {
		return invalid("select one cluster with --kind and --name, distinct --from and --to values, and --machine for a disk")
	}
	return nil
}

func (c *command) maintenance(ctx context.Context) error {
	a, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = a.Name
	state, err := a.Records()
	if err != nil {
		return err
	}
	x := state.OpenIntents().Replacement()
	if c.path == "maintenance status" {
		c.result = map[string]any{"pending": x != nil, "replacement": x}
		return nil
	}
	if x == nil || x.ID != c.id {
		return pendingReplacement
	}
	c.kind, c.name, _ = strings.Cut(x.Cluster, "/")
	c.oldMember = x.From
	if x.Disk != "" {
		c.oldDisk, c.newDisk = x.Disk, x.NewDisk
	} else {
		c.newMember = x.To
	}
	if err = c.checkReplacement(); err != nil {
		return err
	}
	return c.replaceMember(ctx)
}

func (c *command) replaceMember(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = active.Name
	x := engine.Replacement{Cluster: c.kind + "/" + c.name, From: c.oldMember, To: c.newMember, Disk: c.oldDisk, NewDisk: c.newDisk}
	if x.Disk != "" {
		x.To = x.From
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	if c.id != "" && (!state.OpenIntents().HasReplacement() || state.OpenIntents().Replacement().ID != c.id) {
		return pendingReplacement
	}
	if state.Last == nil || !state.Last.Complete || state.OpenIntents().HasRotation() || providers.TrustPending(state.Last) {
		return pendingReplacement
	}
	action := providers.ReviewSwap
	switch c.path {
	case "maintenance resume":
		action = providers.ResumeSwap
	case "maintenance cancel":
		action = providers.CancelSwap
	}
	check := func() (providers.ReplacementReview, *engine.Operation, error) {
		var empty providers.ReplacementReview
		if point, e := active.Recovery(); e != nil || point != nil {
			return empty, nil, errors.New("state.recovery-required")
		}
		if c.path == "maintenance recover" {
			return providers.RecoverReplacement(ctx, c.Store, active, state, c.Local)
		}
		b, head, e := c.load(ctx)
		if e != nil {
			return empty, nil, e
		}
		graph, e := plan.Build(b, nil, false)
		if e != nil {
			return empty, nil, e
		}
		pins, e := active.Pins(ctx, b.Objects, graph, head)
		if e != nil {
			return empty, nil, e
		}
		op := &engine.Operation{Command: c.path, Scope: x.Cluster, Commit: head, Commits: pins, Plan: graph}
		review, e := providers.ReviewReplacement(ctx, c.Store, active, b, op, state, c.Local, x, action)
		return review, op, e
	}
	review, checked, err := check()
	if err != nil {
		return err
	}
	preview := map[string]any{"tools": checked.Tools, "transition": review.Intent, "phase": review.Phase, "evidenceFile": review.File, "requiredChecks": review.Required}
	if review.Evidence == "" {
		preview["blocked"] = "missing or invalid independent maintenance evidence"
		c.result = preview
		if c.dry {
			return nil
		}
		return errors.New("safety.unknown-state: inspect the required maintenance evidence with --dry-run")
	}
	effects := []map[string]any{{"class": "trust", "object": x.Cluster, "phase": review.Phase, "intent": review.Intent.ID, "proof": review.Evidence}}
	if err = c.sensitive(active.ID, x.Cluster, nil, checked.Commits, effects, preview); err != nil || c.dry {
		return err
	}
	release, err := active.Maintenance()
	if err != nil {
		return err
	}
	defer release()
	current, err := active.Records()
	if err != nil || current.Revision != state.Revision {
		return pendingReplacement
	}
	again, op, err := check()
	if err != nil || !reflect.DeepEqual(again, review) || !reflect.DeepEqual(checked.Tools, op.Tools) || !reflect.DeepEqual(checked.SecretVersions, op.SecretVersions) || !reflect.DeepEqual(checked.Commits, op.Commits) {
		return errors.New("safety.unknown-state: replacement changed during review")
	}
	now := time.Now().UTC()
	if err = again.Record(state, now); err != nil {
		return err
	}
	op.ID, op.Started, op.Ended, op.Complete, op.Account = fmt.Sprintf("op-%x", operationID()), now, now, true, c.Store.Account
	state.Last = op
	return active.Save(state)
}
