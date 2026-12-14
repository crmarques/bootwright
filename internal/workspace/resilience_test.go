package workspace

import (
	"context"

	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestPendingMaintenanceHolds(t *testing.T) {
	ctx := t.Context()
	s := Store{Root: t.TempDir(), Account: "operator"}
	c, err := s.Init(ctx, "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	head, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state := &engine.State{Records: map[string]engine.Record{}, Last: &engine.Operation{ID: "op-" + strings.Repeat("1", 32), Command: "apply", Complete: true, Commit: head, Plan: &plan.Plan{}}}
	if err = c.Save(state); err != nil {
		t.Fatal(err)
	}
	var archive []byte
	pass := []byte("example passphrase")
	_, err = s.WriteBackup(ctx, c, pass, Evidence{}, nil, func(data []byte) error { archive = data; return nil })
	if err != nil {
		t.Fatal(err)
	}
	state.Replacement = &engine.Replacement{ID: "pending"}
	if err = c.Save(state); err != nil {
		t.Fatal(err)
	}
	if release, e := c.EditCopy(); e == nil {
		release()
		t.Error("edited a pinned input")
	}
	if c.RotateKey() == nil {
		t.Error("rotated a pinned key")
	}
	if _, err = s.InspectReplacement(ctx, archive, pass); err == nil {
		t.Error("restore could drop pending replacement")
	}
	p, e := s.WriteBackup(ctx, c, pass, Evidence{}, nil, func(data []byte) error { archive = data; return nil })
	if e != nil || len(p.Gaps) == 0 {
		t.Fatal("pending work must remain visible", p, e)
	}
	now := time.Now().UTC()
	evidence := Evidence{
		Copy:      &CopyReceipt{ID: p.ID, Copied: now, Verified: now, Location: "vault"},
		retrieved: archive,
		Rehearsal: &Rehearsal{ID: p.ID, Tested: now, Duration: 60, Result: "passed", Recovered: "test"},
	}
	if _, err = c.history(ctx, pass, evidence); err == nil {
		t.Fatal("successful rehearsal erased a capture gap")
	}
	evidence.Rehearsal.Result = "failed"
	prior, err := c.history(ctx, pass, evidence)
	if err != nil || len(prior[p.ID].Gaps) == 0 {
		t.Fatal("lost prior gaps", err)
	}
}

func TestBackupObservation(t *testing.T) {
	ctx := t.Context()
	store := Store{Root: t.TempDir(), Account: "operator"}
	active, err := store.Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{Objects: []api.Object{{Kind: api.GitRepository}}}}
	state := &engine.State{Checkpoint: &engine.Operation{Plan: &plan.Plan{}}}
	calls := 0
	var failures []string
	read := func(context.Context, Store, Context, *blueprint.Admission, *engine.Operation, *engine.State) []string {
		calls++
		return failures
	}
	p := Point{}
	p.observeGitOps(ctx, store, active, b, state, read)
	if calls != 1 || p.GitOpsChecked.IsZero() || len(p.Gaps) != 0 {
		t.Fatal(p)
	}
	failures = []string{"child drift"}
	p = Point{}
	p.observeGitOps(ctx, store, active, b, state, read)
	if calls != 2 || !p.GitOpsChecked.IsZero() || len(p.Gaps) != 1 {
		t.Fatal(p)
	}
	p.observeGitOps(ctx, store, active, b, state, read)
	if calls != 2 {
		t.Fatal("used credentials from an incomplete point")
	}
}

func TestLocalRecoveryGaps(t *testing.T) {
	for _, s := range []*engine.State{
		{Last: &engine.Operation{Complete: false}},
		{Rotation: &engine.GrantRotation{}},
		{Checkpoint: &engine.Operation{Complete: true}, Last: &engine.Operation{Complete: true}, CheckpointEvidence: "prior"},
	} {
		p := Point{}
		p.coverage(nil, s)
		if len(p.Gaps) == 0 {
			t.Errorf("missing recovery gap for %v", s)
		}
	}
}

func TestAmbiguousServiceEvidence(t *testing.T) {
	ctx := t.Context()
	c, err := (Store{Root: t.TempDir(), Account: "operator"}).Init(ctx, "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	e := ExternalBackup{Service: "CephCluster/data", Reference: "snapshot", Location: "vault", Captured: time.Now().UTC()}
	other := e
	other.Reference = "other"
	if _, err = c.history(ctx, nil, Evidence{Backups: []ExternalBackup{e, other}}); err == nil {
		t.Fatal("ambiguous service references accepted")
	}
}

func TestLostCurrentState(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "operator"}).Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	state := &engine.State{Records: map[string]engine.Record{"step": {Outcome: "unknown"}}, Last: &engine.Operation{ID: "op-" + strings.Repeat("2", 32), Plan: &plan.Plan{}}}
	if err = c.Save(state); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(filepath.Join(c.dir, "records"))
	if err != nil {
		t.Fatal(err)
	}
	state.Records["step"] = engine.Record{Outcome: "done"}
	if err = c.Save(state); err != nil {
		t.Fatal(err)
	}
	if err = writeFile(filepath.Join(c.dir, "records"), first); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Records(); err == nil {
		t.Error("accepted a rolled back snapshot")
	}
	if err = os.Remove(filepath.Join(c.dir, "records")); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Records(); err == nil {
		t.Error("missing state interpreted as a fresh context")
	}
	state.Revision = [32]byte{}
	if err = c.Save(state); err == nil {
		t.Error("overwrote surviving operation history")
	}
}

func TestPartialUpdateKeepsExpiry(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "operator"}).Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := &api.SecretSpec{Type: "usernamePassword"}
	id, err := c.Set("login", spec, "", "2020-01-01", []byte("username: example\npassword: example\n"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	k, err := c.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	first := k.Current("login")
	if _, err = c.Set("login", spec, "username", "", []byte("other"), first.ID, false); err != nil {
		t.Fatal(id, err)
	}
	k, err = c.Keyring()
	if err != nil || !k.Current("login").Expires.Equal(first.Expires) || first.Expires.IsZero() {
		t.Fatal("lost expiry while reusing a password", err)
	}
}
