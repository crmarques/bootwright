package cli

import (
	"context"
	"github.com/crmarques/bootwright/internal/workspace"
	"strings"
)

func (c *command) deleteCatalog(ctx context.Context) error {
	if c.name == "" || c.path == "catalog addon delete" && c.version == "" {
		return invalid("specify a catalog name and, for add-ons, a version")
	}
	return c.Store.DeleteCatalog(ctx, c.name, c.version, func(removal workspace.CatalogRemoval) error { return c.authorize(removal) }, c.dry)
}
func (c *command) deleteSecret(ctx context.Context) error {
	if c.name == "" || strings.ContainsAny(c.name, ",/") {
		return invalid("specify a single Secret name")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	return active.DeleteSecret(ctx, c.name, func(version string, count int) error {
		return c.authorize(map[string]any{"context": active.Name, "name": c.name, "currentVersion": version, "removeVersions": count})
	}, c.dry)
}
