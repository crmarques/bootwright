package providers

import (
	"errors"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestManagedReaderRepair(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &labFixture{state: grantState{NamespaceID: 2, Project: 15, Protected: true}, failClose: true}
	key := workspace.ReaderRepair{Object: "GitRepository/layer", Identity: "recorded", Previous: "prior", Secret: "reader", Version: "repair-1"}
	job := managedRepair{key: key, project: repairProject{ProjectID: "15"}, namespaceID: 2, remote: f.start(t).project()}
	allow := func() bool { return true }
	if err := job.restore(ctx, c, func() bool { return false }); !errors.Is(err, reviewRequired) || f.issued != 0 {
		t.Fatal("approval lost", err)
	}
	job.project.ProjectID = "16"
	if err := job.restore(ctx, c, allow); err == nil || f.issued != 0 {
		t.Fatal("replacement project")
	}
	job.project.ProjectID = "15"
	if err := job.restore(ctx, c, allow); err == nil || f.state.Pending == 0 {
		t.Fatal("accepted an unclosed grant")
	}
	rec := engine.Record{Creator: "operation", ApprovedPin: "reviewed", Outcome: "unknown"}
	if parts, err := job.engineGrant(ctx, c, rec, false); err != nil || parts != nil || f.state.Pending == 0 {
		t.Fatal("observation mutated pending grant", err)
	}
	f.failClose = false
	rec.Attempt++
	if parts, err := job.engineGrant(ctx, c, rec, true); err != nil || string(parts["password"]) != "fixture-deploy" || f.issued != 1 || f.state.Pending != 0 {
		t.Fatal("engine reader not recovered", err)
	}
	unrelated := job
	unrelated.key.Version = "different"
	if _, err := unrelated.engineGrant(ctx, c, rec, true); err == nil || f.issued != 1 {
		t.Fatal("unrecorded reader accepted")
	}
	if err := job.restore(ctx, c, allow); err != nil || f.state.Pending != 0 || f.issued != 1 {
		t.Fatal("did not resume", err)
	}
	a, err := repairedLogin(c, job.remote.access, key, "15")
	if err != nil || string(a.reader.Password) != "fixture-deploy" || len(a.writer.Password) != 0 {
		t.Fatal("reader unavailable", err)
	}
	if _, err := repairedLogin(c, job.remote.access, key, "16"); err == nil {
		t.Fatal("reader crossed projects")
	}
	f.state.ReaderID++
	if err := job.restore(ctx, c, allow); err == nil || f.issued != 1 {
		t.Fatal("foreign grant")
	}
}

func TestManagedRepairReview(t *testing.T) {
	now := time.Now().UTC()
	p := repairProof{Managed: true, Context: "context", Server: "server", Checked: now, Expires: now.Add(15 * time.Minute), ReadOnly: true, Version: "operation", Projects: map[string]repairProject{"layer": {}}}
	if !p.valid(now, p.Context, p.Server) {
		t.Fatal("valid review refused")
	}
	p.Expires = p.Expires.Add(time.Second)
	if p.valid(now, p.Context, p.Server) {
		t.Fatal("long review accepted")
	}
	p.Expires = now.Add(time.Minute)
	p.Secret = "external"
	if p.valid(now, p.Context, p.Server) {
		t.Fatal("external reader authorized issuance")
	}
}
