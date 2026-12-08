package operationstore

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestRegisteredRevisionsNameEveryRetainedRegistrationAndRefuseDamage(t *testing.T) {
	ctx := context.Background()
	store, area, plan, first, second := registeredPair(t)
	second.Revision = "rev-" + strings.Repeat("01", 32)
	interruptRegistration(t, store, area, second, plan)
	third := "op-" + strings.Repeat("ef", 16)
	area.directories[third] = true
	revisions, err := store.RegisteredRevisions(ctx)
	slices.Sort(revisions)
	if err != nil || !slices.Equal(revisions, []string{second.Revision, first.Revision}) {
		t.Fatalf("registered revisions %v (%v), want both registrations and nothing for the bare claim", revisions, err)
	}
	area.files[first.ID+"/operation.json"] = []byte("{")
	if revisions, err := store.RegisteredRevisions(ctx); err == nil {
		t.Fatalf("a damaged registration named %v", revisions)
	}
}
