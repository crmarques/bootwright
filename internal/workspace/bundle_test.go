package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestPublishedBundlePreservesDraft(t *testing.T) {
	ctx := t.Context()
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(ctx, "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	head, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := c.oid(ctx, nil, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	tree, err := c.oid(ctx, nil, "rev-parse", "HEAD^{tree}")
	if err != nil {
		t.Fatal(err)
	}
	draft, err := c.oid(ctx, nil, "commit-tree", tree, "-p", head, "-m", "unpublished")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.git(ctx, nil, "update-ref", "HEAD", draft, head); err != nil {
		t.Fatal(err)
	}
	id := "GitRepository/blueprint"
	r := engine.Record{Object: id, Action: "publish", Outcome: "done", Identity: "project", Receipts: []engine.Receipt{{Kind: "GitBranch", Name: "https://git.example.test/team/blueprint#" + ref, UID: "27", Basis: head}}}
	state := &engine.State{Last: &engine.Operation{ID: "op-" + strings.Repeat("a", 32), Plan: &plan.Plan{}}, Records: map[string]engine.Record{id: r}}
	if err = c.Save(state); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "copy.bundle")
	hash, err := c.ExportPublished(ctx, "blueprint", false, func(b []byte) error { return os.WriteFile(path, b, 0600) })
	if err != nil || hash != head {
		t.Fatal(hash, err)
	}
	if got, err := c.Head(ctx); err != nil || got != draft {
		t.Fatal("draft lost", err)
	}
	restored := c
	restored.repository = t.TempDir()
	if _, err = restored.git(ctx, nil, "init", "--bare", "--template="); err != nil {
		t.Fatal(err)
	}
	if _, err = restored.git(ctx, nil, "fetch", path, "refs/heads/"+ref+":refs/heads/"+ref); err != nil {
		t.Fatal(err)
	}
	if _, err = restored.git(ctx, nil, "cat-file", "-e", draft); err == nil {
		t.Fatal("unpublished object exported")
	}
	if _, err = c.ExportPublished(ctx, "blueprint", true, func([]byte) error { return nil }); err == nil {
		t.Fatal("missing sync receipt")
	}
	if err = c.SaveSyncStatus(BranchStatus{Confirmed: draft, LastSync: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if confirmed, e := c.ExportPublished(ctx, "blueprint", true, func([]byte) error { return nil }); e != nil || confirmed != draft {
		t.Fatal("confirmed tip", e)
	}
	if _, err = publicationCommit(r, draft); err == nil {
		t.Fatal("accepted newer recovery selection")
	}
}
func TestChangeDuringRotation(t *testing.T) {
	s := &engine.State{Records: map[string]engine.Record{"step": {StopRequired: true, Pins: map[string]string{"shared": "1"}}}}
	if !pinnedChange(s, "shared") || pinnedChange(s, "free") {
		t.Fatal("wrong scope")
	}
	s.Rotation = &engine.GrantRotation{Server: "server"}
	if !pinnedChange(s, "free") {
		t.Fatal("credential changed while retiring grants")
	}
}
