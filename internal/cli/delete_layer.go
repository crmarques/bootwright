package cli

import (
	"context"
	"errors"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func (c *command) deleteLayer(ctx context.Context) error {
	if c.name == "" {
		return invalid("--name required")
	}
	if c.name == api.Blueprint {
		return errors.New("destroy.in-use")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	release, err := active.PublishLock()
	if err != nil {
		return err
	}
	defer release()
	if point, err := active.Recovery(); err != nil {
		return err
	} else if point != nil {
		return errors.New("state.recovery-required")
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	if state.Last != nil && !state.Last.Complete {
		return errors.New("apply.pending-object")
	}
	c.context = active.Name
	b, head, err := c.load(ctx)
	if err != nil {
		return err
	}
	object := "GitRepository/" + c.name
	for _, o := range b.Objects {
		if o.Identity() == object {
			return errors.New("destroy.in-use")
		}
	}
	for _, r := range state.Records {
		if r.Object == object || slices.Contains(r.Needs, object) {
			return errors.New("destroy.in-use: retire recorded consumers and publication first")
		}
	}
	review, err := active.InspectRemoval(ctx, c.name)
	if err != nil {
		return err
	}
	// With no active publication authority every remaining commit is at risk.
	effect := map[string]any{"class": "data-loss", "object": object, "head": review.Head, "branch": review.Branch, "commits": review.Commits, "blueprint": head}
	preview := map[string]any{"repository": c.name, "local": true}
	if err = c.sensitive(active.ID, c.name, nil, []map[string]any{effect}, preview); err != nil || c.dry {
		return err
	}
	if err = active.RemoveLayer(ctx, review); err != nil {
		return err
	}
	c.result = map[string]any{"removed": c.name, "local": true}
	return nil
}
