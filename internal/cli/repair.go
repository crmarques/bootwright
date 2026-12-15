package cli

import (
	"context"

	"strings"

	"github.com/crmarques/bootwright/internal/providers"
)

func (c *command) repairAccess(ctx context.Context) error {
	if c.name == "" || strings.ContainsAny(c.name, ",/") {
		return invalid("select one recorded server with --server")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	// Managed repair saves encrypted outputs under its own keyring lock.
	unlock, err := active.PublishLock()
	if err != nil {
		return err
	}
	defer unlock()
	if err = active.RequireActive(); err != nil {
		return err
	}
	return providers.RepairAccess(ctx, c.Store, active, c.name, func(effects []map[string]any) error {
		return c.sensitive(active.ID, c.name, nil, nil, effects, map[string]any{"server": c.name, "next": "git sync", "engineReaders": "pending"})
	}, c.dry)
}
