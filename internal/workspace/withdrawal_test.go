package workspace

import (
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

func TestWithdrawal(t *testing.T) {
	ctx := t.Context()
	files := []desiredstate.SourceFile{
		desiredstate.NewSourceFile("template.yaml", []byte("enabled: true\n")),
		desiredstate.NewSourceFile("apps/b.yaml", []byte("name: second\n")),
		desiredstate.NewSourceFile("apps/a.yaml", []byte("name: first\n")),
	}
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(ctx, "sample", files)
	if err != nil {
		t.Fatal(err)
	}
	base, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	target, err := c.Update(ctx, base, files[:1], "withdraw applications")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"apps/b.yaml", "apps/a.yaml"}
	if err = c.CheckWithdrawal(ctx, base, target, paths); err != nil {
		t.Fatal(err)
	}
	if c.CheckWithdrawal(ctx, base, target, paths[:1]) == nil {
		t.Fatal("unapproved deletion")
	}
	later, err := c.Update(ctx, target, files[:2], "another edit")
	if err != nil {
		t.Fatal(err)
	}
	if c.CheckWithdrawal(ctx, base, later, paths[1:]) == nil || c.CheckWithdrawal(ctx, target, later, paths[:1]) == nil {
		t.Fatal("accepted another parent or addition")
	}
}
