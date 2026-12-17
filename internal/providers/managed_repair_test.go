package providers

import (
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitlab/driver/gitlabtest"
	"github.com/crmarques/bootwright/addons/gitserver"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestManagedReaderRepair(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &gitlabtest.Lab{State: gitserver.State{NamespaceID: 2, Project: 15, Protected: true}, FailClose: true}
	key := workspace.ReaderRepair{Object: "GitRepository/layer", Identity: "recorded", Previous: "prior", Secret: "reader", Version: "repair-1"}
	job := managedRepair{key: key, project: repairProject{ProjectID: "15"}, namespaceID: 2, remote: startLab(t, f).project()}
	allow := func() bool { return true }
	if err := job.restore(ctx, c, func() bool { return false }); !errors.Is(err, reviewRequired) || f.Issued != 0 {
		t.Fatal("approval lost", err)
	}
	job.project.ProjectID = "16"
	if err := job.restore(ctx, c, allow); err == nil || f.Issued != 0 {
		t.Fatal("replacement project")
	}
	job.project.ProjectID = "15"
	if err := job.restore(ctx, c, allow); err == nil || f.State.Pending == 0 {
		t.Fatal("accepted an unclosed grant")
	}
	rec := engine.Record{Creator: "operation", ApprovedPin: "reviewed", Outcome: "unknown"}
	if parts, err := job.engineGrant(ctx, c, rec, false); err != nil || parts != nil || f.State.Pending == 0 {
		t.Fatal("observation mutated pending grant", err)
	}
	f.FailClose = false
	rec.Attempt++
	if parts, err := job.engineGrant(ctx, c, rec, true); err != nil || string(parts["password"]) != "fixture-deploy" || f.Issued != 1 || f.State.Pending != 0 {
		t.Fatal("engine reader not recovered", err)
	}
	unrelated := job
	unrelated.key.Version = "different"
	if _, err := unrelated.engineGrant(ctx, c, rec, true); err == nil || f.Issued != 1 {
		t.Fatal("unrecorded reader accepted")
	}
	if err := job.restore(ctx, c, allow); err != nil || f.State.Pending != 0 || f.Issued != 1 {
		t.Fatal("did not resume", err)
	}
	a, err := repairedLogin(c, job.remote.access, key, "15")
	if err != nil || string(a.reader.Password) != "fixture-deploy" || len(a.writer.Password) != 0 {
		t.Fatal("reader unavailable", err)
	}
	if _, err := repairedLogin(c, job.remote.access, key, "16"); err == nil {
		t.Fatal("reader crossed projects")
	}
	f.State.ReaderID++
	if err := job.restore(ctx, c, allow); err == nil || f.Issued != 1 {
		t.Fatal("foreign grant")
	}
}

// Proves: GIT-66
func TestGitLabReaderCheckAsksServer(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &gitlabtest.Lab{State: gitserver.State{NamespaceID: 2, Project: 15, Protected: true}}
	key := workspace.ReaderRepair{Object: "GitRepository/layer", Identity: "recorded", Previous: "prior", Secret: "reader", Version: "repair-1"}
	job := managedRepair{key: key, project: repairProject{ProjectID: "15"}, namespaceID: 2, remote: startLab(t, f).project()}
	if err := job.restore(ctx, c, func() bool { return true }); err != nil || f.ReaderChecks != 1 {
		t.Fatal("live reader not verified", err, f.ReaderChecks)
	}
	parts, err := c.Outputs(key.Secret, key.Version)
	if err != nil {
		t.Fatal(err)
	}
	wrong := maps.Clone(parts)
	wrong["password"] = []byte("stale")
	if err := job.remote.CheckReader(ctx, wrong); !errors.Is(err, gitserver.Refused) {
		t.Fatal("accepted a credential the server rejects", err)
	}
	rec := engine.Record{Creator: "operation", ApprovedPin: "reviewed"}
	f.RevokedReader = true
	for name, check := range map[string]func() error{
		"repair": func() error { return job.closed(ctx, c) },
		"engine": func() error { _, err := job.engineGrant(ctx, c, rec, false); return err },
	} {
		if code, _ := diagnostics.RefusalCode(check()); code != "git.reader-refused" {
			t.Fatal(name, "revoked reader not refused for reissue", code)
		}
	}
	f.RevokedReader, f.DropReader = false, true
	before := f.ReaderChecks
	if err := job.closed(ctx, c); !errors.Is(err, gitserver.Unavailable) || f.ReaderChecks != before+1 {
		t.Fatal("outage reported as a rejected grant", err)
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
