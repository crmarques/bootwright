package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Resolve the target against the committed blueprint before reading a
// replacement tree or advising the operator to use --local.
func (c *command) changeLayer(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = active.Name
	folder := c.dir
	c.dir = ""
	b, base, err := c.load(ctx)
	if err != nil {
		return err
	}
	for _, o := range b.Objects {
		spec, ok := o.Spec.(*api.GitRepositorySpec)
		if !ok || o.Metadata.Name != c.repo {
			continue
		}
		if !c.local {
			return diagnostics.NewFailureWithRemediation("state.local-required",
				"Updating GitOps repository "+c.repo+" from a folder requires --local.", "",
				"Use the Git server for a published repository. For a local copy, preview with --local --dry-run.")
		}
		src, err := c.Reader.Snapshot(ctx, folder)
		if err != nil {
			return err
		}
		files := src.Files
		layer, exists, err := active.Layer(ctx, c.repo, spec.Branch)
		if err != nil {
			return err
		}
		var head string
		var before []desiredstate.SourceFile
		if exists {
			head, before, err = layer.Read(ctx)
			if err != nil {
				return err
			}
		}
		changes := compare(before, files)
		preview := map[string]any{"context": active.Name, "repository": c.repo, "branch": spec.Branch, "local": true, "changes": changes}
		c.result = preview
		if exists && len(changes) == 0 {
			preview["status"] = "unchanged"
			preview["commit"] = head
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
		now, err := active.Head(ctx)
		if err != nil {
			return err
		}
		if now != base {
			return errors.New("blueprint changed during review")
		}
		if exists {
			head, err = layer.Update(ctx, head, files, c.message)
		} else {
			head, err = layer.InitLayer(ctx, spec.Branch, files, c.message)
		}
		c.result = map[string]string{"repository": c.repo, "commit": head}
		if err != nil {
			return err
		}
		return layer.SaveFolderBase(folder, head)
	}
	msg := fmt.Sprintf("Context %s has no repository named %q. Use --context to select a context and --name to select a repository.", active.Name, c.repo)
	next := "bootwright git list --context " + active.Name
	if c.repo == active.Name {
		msg = "The value of --name matches the context. Omit --name to update its blueprint."
		next = "bootwright git update --context " + active.Name + " --from-dir <dir> --dry-run"
	}
	return diagnostics.NewFailureWithRemediation("state.unknown-repository", msg, "", next)
}

func (c *command) repositories(ctx context.Context) error {
	log := c.path == "git log"
	if log && (c.name == "" || c.limit < 1) {
		return invalid("--name and a positive limit are required")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if log && c.name == api.Blueprint {
		return c.repositoryLog(ctx, active, active)
	}
	c.context = active.Name
	b, head, err := c.load(ctx)
	if err != nil {
		return err
	}
	list := []map[string]string{{"name": api.Blueprint, "head": head, "branch": "main"}}
	for _, o := range b.Objects {
		spec, ok := o.Spec.(*api.GitRepositorySpec)
		if !ok {
			continue
		}
		name := o.Metadata.Name
		entry := map[string]string{"server": spec.ServerRef}
		if c.output == "text" && c.detailed {
			entry["description"] = spec.Description
		}
		if name == api.Blueprint {
			maps.Copy(list[0], entry)
			continue
		}
		entry["name"], entry["branch"] = name, spec.Branch
		if log && c.name == name {
			layer, exists, err := active.Layer(ctx, name, spec.Branch)
			if err != nil {
				return err
			}
			if exists {
				return c.repositoryLog(ctx, active, layer)
			}
		}
		list = append(list, entry)
	}
	if log {
		return errors.New("local repository unavailable")
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	err = parallel.Each(ctx, len(list), func(ctx context.Context, i int) error {
		item := list[i]
		var err error
		name := item["name"]
		rec := state.Records["GitRepository/"+name]
		item["state"] = "not-published"
		copy := active
		if name != api.Blueprint {
			var exists bool
			copy, exists, err = active.Layer(ctx, name, item["branch"])
			if err != nil {
				return err
			}
			if !exists {
				if rec.Action == "publish" {
					item["state"] = "diverged"
				}
				return nil
			}
			item["head"], err = copy.Head(ctx)
			if err != nil {
				return err
			}
		}
		s, err := copy.SyncStatus()
		if err != nil {
			return err
		}
		marks, err := repositoryMarks(ctx, active, copy, name, s)
		if err != nil {
			return err
		}
		for key, id := range marks {
			item[key] = id
		}
		if rec.Action != "publish" {
			return nil
		}
		item["state"] = "unknown"
		if rec.Outcome != "done" || len(rec.Receipts) != 1 || rec.Receipts[0].Kind != "GitBranch" {
			return nil
		}
		if !s.LastSync.IsZero() {
			item["lastSync"] = s.LastSync.UTC().Format(time.RFC3339)
		}
		if !s.Failed.IsZero() {
			item["lastFailure"] = s.Failed.UTC().Format(time.RFC3339)
		}

		if s.Head == item["head"] && s.State != "" {
			item["state"] = s.State
		} else if rec.Receipts[0].Basis == item["head"] {
			item["state"] = "in-sync"
		} else if copy.FastForward(ctx, rec.Receipts[0].Basis, item["head"]) == nil {
			item["state"] = "ahead"
		} else {
			item["state"] = "diverged"
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.result = map[string]any{"repositories": list}
	return nil
}

func (c *command) cloneRepository(ctx context.Context) error {
	if c.name == "" || c.dir == "" {
		return invalid("--name and --output-dir required")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	data, head, err := active.CloneBundle(ctx, c.name)
	if err != nil {
		return err
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	var remote string
	if rec := state.Records["GitRepository/"+c.name]; rec.Action == "publish" {
		if rec.Outcome != "done" || len(rec.Receipts) != 1 || rec.Receipts[0].Kind != "GitBranch" {
			return workspace.Diverged
		}
		var ok bool
		remote, _, ok = workspace.SplitPublicationReceiptName(rec.Receipts[0].Name)
		if !ok || remote == "" {
			return workspace.Diverged
		}
	}
	if err = c.Writer.Clone(ctx, c.dir, data, remote); err != nil {
		return outputError(err)
	}
	c.result = map[string]string{"repository": c.name, "directory": c.dir}
	return active.SaveCopyFolderBase(c.name, c.dir, head)
}

func repositoryMarks(ctx context.Context, active, repo workspace.Context, name string, status workspace.BranchStatus) (map[string]string, error) {
	applied, compatible, err := repo.Marks(ctx)
	if err != nil {
		return nil, err
	}
	marks := map[string]string{}
	if applied != "" {
		marks["applied"] = applied
	}
	if compatible != "" && compatible == status.Compatible && active.CompatibilityCurrent(ctx, name, status) {
		marks["compatible"] = compatible
	}
	return marks, nil
}

func (c *command) repositoryLog(ctx context.Context, active, repo workspace.Context) error {
	entries, err := repo.Log(ctx, c.logPath, c.limit)
	if err != nil {
		return err
	}
	status, err := repo.SyncStatus()
	if err != nil {
		return err
	}
	marks, err := repositoryMarks(ctx, active, repo, c.name, status)
	if err != nil {
		return err
	}
	c.result = map[string]any{"repository": c.name, "commits": entries, "marks": marks}
	return nil
}
