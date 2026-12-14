package workspace

import (
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

func TestMarks(t *testing.T) {
	ctx := t.Context()
	c, err := (Store{Root: t.TempDir(), Account: "operator"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	head, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	layer, _, err := c.Layer(ctx, "platform", "main")
	if err != nil {
		t.Fatal(err)
	}
	id, err := layer.InitLayer(ctx, "main", nil, "initial")
	if err != nil {
		t.Fatal(err)
	}
	pins := map[string]string{"blueprint": head, "platform": id}
	if err = c.MarkApplied(ctx, pins); err != nil {
		t.Fatal(err)
	}
	s := BranchStatus{Head: id, Compatible: id, Checked: pins}
	if err = layer.MarkCompatible(ctx, "platform", s); err != nil {
		t.Fatal(err)
	}
	if a, b, err := layer.Marks(ctx); err != nil || a != id || b != id || !c.CompatibilityCurrent(ctx, "platform", s) {
		t.Fatal(a, b, err)
	}
	if err = layer.SaveSyncStatus(s); err != nil {
		t.Fatal(err)
	}
	check := func(ahead int, compatible string) {
		t.Helper()
		result, err := c.LocalRevisions(ctx)
		row := result["blueprint"]
		if err != nil || row.Applied != head || row.CommitsAfter == nil || *row.CommitsAfter != ahead ||
			row.Diverged || result["platform"].Compatible != compatible {
			t.Fatal(result, err)
		}
	}
	check(0, id)
	if _, err = c.Update(ctx, head, []desiredstate.SourceFile{desiredstate.NewSourceFile("note", []byte("edit"))}, "updated"); err != nil {
		t.Fatal(err)
	}
	check(1, "")
	if c.CompatibilityCurrent(ctx, "platform", s) {
		t.Fatal("trusted stale blueprint")
	}
	if err = layer.MarkCompatible(ctx, "platform", BranchStatus{Head: id}); err != nil {
		t.Fatal(err)
	}
	if a, b, err := layer.Marks(ctx); err != nil || a != id || b != "" {
		t.Fatal(a, b, err)
	}
	if err = c.MarkCompatible(ctx, "blueprint", s); err == nil {
		t.Fatal("blueprint got a compatibility mark")
	}
	if a, b, err := c.Marks(ctx); err != nil || a != head || b != "" {
		t.Fatal(a, b, err)
	}
	if _, err = c.snapshotGit(ctx); err != nil {
		t.Fatal(err)
	}
}
