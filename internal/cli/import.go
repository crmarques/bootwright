package cli

import (
	"context"
	"errors"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/providers"
)

func (c *command) importRepository(ctx context.Context) error {
	if c.name == "" {
		return invalid("--name required")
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
	if err = active.RequireActive(); err != nil {
		return err
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	if state.Last != nil && !state.Last.Complete {
		return errors.New("apply.pending-object")
	}
	record := state.Records["GitRepository/"+c.name]
	if len(record.Receipts) != 1 {
		return serverRequired
	}
	repo, reader, err := publishedCopy(ctx, c.Store, active, c.name, record)
	if err != nil {
		return onlineError(err)
	}
	p, err := repo.InspectImport(ctx, reader, record.Receipts[0].Basis)
	if err != nil {
		return onlineError(err)
	}
	defer p.Close()
	preview := map[string]any{"repository": c.name, "branch": reader.Branch, "head": p.Original, "server": p.Target}
	head, err := active.Head(ctx)
	if err != nil {
		return err
	}
	var effects []map[string]any
	if len(p.Lost) > 0 {
		effects = append(effects, map[string]any{"class": "data-loss", "object": record.Object, "head": p.Original, "server": p.Target, "commits": p.Lost, "project": record.Receipts[0].UID, "route": record.Receipts[0].Name})
	}
	if err = c.sensitive(active.ID, c.name, nil, map[string]string{api.Blueprint: head, c.name: p.Target}, effects, preview); err != nil || c.dry {
		return err
	}
	if err = providers.VerifyImport(ctx, c.Store, active, record, p.Target); err != nil {
		return err
	}
	s, err := repo.Import(ctx, p, reader)
	if err != nil {
		return onlineError(err)
	}
	c.finished = true
	err = checkSynced(ctx, c.Store, active, repo, c.name, &s)
	c.result = map[string]any{"repository": c.name, "status": s}
	return err
}
