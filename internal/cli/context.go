package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) use(_ context.Context) error {
	if c.name == "" {
		return invalid("--name required")
	}
	c.result = map[string]string{"current": c.name}
	return c.Store.Use(c.name)
}

func (c *command) authorize(preview any) error {
	c.result = preview
	if c.dry {
		return nil
	}
	if !c.yes && !c.terminal() {
		return errors.New("cli.not-confirmed: review --dry-run, then use --yes to confirm ordinary changes")
	}
	if err := c.previewText(preview); err != nil {
		return err
	}
	if c.yes {
		return nil
	}
	if sharedFile(c.Out, c.Err) && c.shown != "" {
		fmt.Fprintln(c.Err)
	}
	fmt.Fprintf(c.Err, "  Proceed with %s%s? [yes/no] ", c.path, c.promptScope())
	var reply string
	if _, err := fmt.Fscanln(c.In, &reply); err != nil || reply != "yes" && reply != "y" {
		return errors.New("cli.not-confirmed")
	}
	return nil
}

func (c *command) change(ctx context.Context) error {
	init := c.path == "context init"
	if init && c.name == "" {
		return invalid("--name required")
	}
	if !init && c.dir == "" {
		return invalid("--from-dir required")
	}
	if !init && c.repo != api.Blueprint {
		return c.changeLayer(ctx)
	}
	var files []desiredstate.SourceFile
	if c.dir != "" {
		src, err := c.Reader.Snapshot(ctx, c.dir)
		if err != nil {
			return err
		}
		files = src.Files
	}
	if init {
		if err := c.Store.CheckNew(c.name); err != nil {
			return err
		}
		preview := map[string]any{"create": c.name, "files": len(files)}
		if c.makeDefault {
			preview["default"] = true
		}
		if err := c.authorize(preview); err != nil || c.dry {
			return err
		}
		created, err := c.Store.InitFolder(ctx, c.name, c.dir, files)
		if err != nil {
			return err
		}
		c.result = created
		if c.makeDefault {
			if err := c.Store.Select(created); err != nil {
				return diagnostics.NewFailureWithRemediation("state.selection-failed", "Created context "+created.Name+" ("+created.ID+") but could not confirm its selection.", "", "Check controller storage and the context ID, then run bootwright context use --name "+created.Name)
			}
		}
		return nil
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if !c.local {
		if point, err := active.Recovery(); err != nil {
			return err
		} else if point != nil {
			return errors.New("state.recovery-required")
		}
	}
	if !c.local {
		state, err := active.Records()
		if err != nil {
			return err
		}
		if record := state.Records["GitRepository/"+api.Blueprint]; len(record.Receipts) > 0 || record.Action == "publish" && record.Outcome != "" {
			return c.updatePublished(ctx, active, record, files)
		}
	}
	head, before, err := active.Read(ctx)
	if err != nil {
		return err
	}
	changes := compare(before, files)
	preview := map[string]any{"context": active.Name, "repository": api.Blueprint, "commit": head, "changes": changes}
	c.result = preview
	if len(changes) == 0 {
		preview["status"] = "unchanged"
		return nil
	}
	if err = c.authorize(c.result); err != nil || c.dry {
		return err
	}
	release, err := active.EditCopy()
	if err != nil {
		return err
	}
	defer release()
	next, err := active.Update(ctx, head, files, c.message)
	c.result = map[string]any{"commit": next}
	if err != nil {
		return err
	}
	return active.SaveFolderBase(c.dir, next)
}

func compare(before, after []desiredstate.SourceFile) []string {
	index := func(files []desiredstate.SourceFile) map[string]desiredstate.SourceFile {
		result := map[string]desiredstate.SourceFile{}
		for _, f := range files {
			result[f.Path()] = f
		}
		return result
	}
	a, b := index(before), index(after)
	paths := maps.Clone(a)
	maps.Copy(paths, b)
	changes := []string{}
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		old, exists := a[p]
		next, present := b[p]
		if exists && present && bytes.Equal(old.Bytes(), next.Bytes()) && (old.Mode()&0111 == 0) == (next.Mode()&0111 == 0) {
			continue
		}
		mark := "~"
		if !exists {
			mark = "+"
		} else if !present {
			mark = "-"
		}
		changes = append(changes, fmt.Sprintf("%s %q", mark, p))
		if !strings.HasSuffix(p, ".yaml") && !strings.HasSuffix(p, ".yml") {
			continue
		}
		// Drafts need not decode. Always retain the file-level change.
		left, _ := api.Decode(old.Bytes())
		right, _ := api.Decode(next.Bytes())
		keys := map[string]string{}
		policies := map[string]string{}
		for _, o := range left {
			keys[o.Identity()] = "-"
		}
		for _, o := range right {
			id := o.Identity()
			if policy := physicalRootPolicy(o); policy != "" {
				policies[id] = " (rootDisk.onInstall: " + policy + ")"
			}
			if keys[id] == "-" {
				keys[id] = "~"
			} else {
				keys[id] = "+"
			}
		}
		for _, id := range slices.Sorted(maps.Keys(keys)) {
			changes = append(changes, keys[id]+" "+id+policies[id])
		}
	}
	return changes
}

func (c *command) deleteContext(ctx context.Context) error {
	if c.name == "" {
		return invalid("--name required")
	}
	active, err := c.Store.Open(c.name)
	if err != nil {
		return err
	}
	if c.abandon {
		return c.abandonContext(ctx, active)
	}
	unlock, err := active.Maintenance()
	if err != nil {
		return err
	}
	defer unlock()
	removal, err := c.Store.InspectDeletion(ctx, active)
	if err != nil {
		return err
	}
	effects := []map[string]any{{"class": "data-loss", "object": active.Name, "identity": active.ID, "copiesAtRisk": removal.Repositories, "state": removal.State}}
	if len(removal.Reservations) > 0 {
		effects[0]["releaseReservations"] = removal.Reservations
	}
	if err = c.sensitive(active.ID, c.name, nil, nil, effects, map[string]any{"context": active}); err != nil || c.dry {
		return err
	}
	if c.Controller != nil {
		if err = c.Controller.SyncTimers(ctx, c.name, nil); err != nil {
			return err
		}
	}
	if err = c.Store.Delete(ctx, active, removal); err != nil {
		return err
	}
	c.result = map[string]any{"deleted": active}
	return nil
}

func (c *command) abandonContext(ctx context.Context, active workspace.Context) error {
	if !c.dry && !c.terminal() {
		return errors.New("cli.not-confirmed: context delete --abandon requires an attended terminal")
	}
	release, err := active.HoldAll()
	if err != nil {
		return err
	}
	defer release()
	review, err := c.Store.InspectAbandon(ctx, active)
	if err != nil {
		return err
	}
	effects := []map[string]any{{"class": "data-loss", "object": active.Name, "identity": active.ID, "abandon": review}}
	if err = c.sensitive(active.ID, c.name, nil, nil, effects, map[string]any{"context": active}); err != nil || c.dry {
		return err
	}
	if c.Controller != nil {
		if err = c.Controller.SyncTimers(ctx, c.name, nil); err != nil {
			return err
		}
	}
	if err = c.Store.Abandon(ctx, active, review); err != nil {
		return err
	}
	c.result = map[string]any{"abandoned": active, "cannotRead": review.CannotRead}
	return nil
}

func (c *command) reconstruct(ctx context.Context) error {
	if c.dir != "" || c.fromGit == "" || c.ownerID == "" || c.yes {
		return invalid("use --from-git and --owner-id together without --from-dir or --yes")
	}
	if !c.dry && (c.output != "text" || !c.terminal()) {
		return errors.New("cli.not-confirmed: Git reconstruction requires an attended terminal")
	}
	created, err := c.Store.Reconstruct(ctx, c.name, c.ownerID, c.fromGit, c.dry, c.readCredentials, func(r workspace.ReconstructionReview) error {
		effects := []map[string]any{{"class": "trust", "object": c.name, "identity": c.ownerID, "blueprint": c.fromGit, "review": r}}
		return c.sensitive(c.ownerID, c.name, nil, r.Heads, effects, map[string]any{"create": c.name})
	})
	if err == nil && !c.dry {
		c.result = created
	}
	return onlineError(err)
}
