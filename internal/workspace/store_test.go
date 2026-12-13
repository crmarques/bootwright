package workspace

import (
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

func TestCommitAndCompare(t *testing.T) {
	ctx := t.Context()
	s := Store{Root: t.TempDir(), Account: "operator"}
	docs := []desiredstate.SourceFile{desiredstate.NewSourceFile("inputs/a.yaml", []byte("invalid: [")), desiredstate.NewSourceFile("README.md", []byte("# Hello"))}
	c, err := s.Init(ctx, "example", docs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Init(ctx, "example", nil); err == nil {
		t.Fatal("overwrote context")
	}
	head, before, err := c.Read(ctx)
	if err != nil || len(before) != 2 {
		t.Fatalf("%s %v %v", head, before, err)
	}
	same, err := c.Update(ctx, head, docs, "unchanged")
	if err != nil || same != head {
		t.Fatal("spurious commit", err)
	}
	next, err := c.Update(ctx, head, nil, "empty tree")
	if err != nil || next == head {
		t.Fatal("failed update", err)
	}
	if _, err = c.Update(ctx, head, docs, "stale"); err == nil {
		t.Fatal("lost concurrent change")
	}
	if _, err = s.Open("../bad"); err == nil {
		t.Fatal("unsafe name")
	}
	if err = s.Use("example"); err != nil {
		t.Fatal(err)
	}
	current, err := s.Open("")
	if err != nil || current.ID != c.ID {
		t.Fatal(err)
	}
}
