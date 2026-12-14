package providers

import (
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestPublicationReview(t *testing.T) {
	now := time.Now()
	base := ""
	pins := map[string]string{"token": "version"}
	commits := map[string]string{"test": "revision"}
	a := gitAccess{reader: workspace.HTTPSRemote{URL: "https://example.test/project.git", Branch: "main"}, pins: pins}
	proof := publicationReview{Context: "owner", ProjectID: "1", Repository: "test", URL: a.reader.URL, Branch: "main", Base: &base, Checked: now, Expires: now.Add(time.Hour), Protected: true, AdministratorReviewed: true, Compatible: true, ScopedGrants: true, Commits: commits, Credentials: pins}
	validate := func(p publicationReview) error { return p.validate(now, "owner", "test", a, commits, nil) }
	if err := validate(proof); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*publicationReview){
		func(p *publicationReview) { p.Credentials = map[string]string{"token": "new"} },
		func(p *publicationReview) { p.Base = nil },
		func(p *publicationReview) { p.Compatible = false },
		func(p *publicationReview) { p.ScopedGrants = false },
		func(p *publicationReview) { p.Commits = map[string]string{"test": "different"} },
		func(p *publicationReview) { p.AdministratorReviewed = false },
		func(p *publicationReview) { p.Protected = false },
		func(p *publicationReview) { p.Expires = now },
		func(p *publicationReview) { p.Branch = "replacement" },
	} {
		modified := proof
		mutate(&modified)
		if validate(modified) == nil {
			t.Fatal("accepted invalid authority")
		}
	}
}

func TestProjectBoundaries(t *testing.T) {
	ctx := t.Context()
	live := &testCluster{objects: map[string]object{}}
	active, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := engine.Record{Creator: "attempt", Request: "request"}
	a := routeAccess{active: active, cluster: cluster{live, "id"}, mark: "mark"}
	a.access.reader.URL = "https://example.test/one.git"
	d := gitRoute{namespace: "argo", publication: publication{name: "one"}, binding: &api.GitOpsBindingSpec{Access: api.ProjectAccess{Namespaces: []string{"demo"}, Kinds: []api.ResourceKind{{Group: "core", Kind: "ConfigMap"}}}}}
	projects := d.projects(a)
	if len(projects) != 2 {
		t.Fatal("missing project")
	}
	for i, want := range projects {
		receipt, err := a.ensure(ctx, want, true, r)
		if err != nil {
			t.Fatal(err)
		}
		r.Attempt++
		if got, err := a.ensure(ctx, want, false, r); err != nil || got != receipt {
			t.Fatal("lost placement", err)
		}
		if _, err := a.ensure(ctx, want, false, engine.Record{}); err == nil {
			t.Fatal("unrecorded resource accepted")
		}
		check := live.objects[receipt.Name]
		kinds := []string{"Application", "ConfigMap"}
		if textField(check, "spec.namespaceResourceWhitelist[0].kind") != kinds[i] || pathValue(check, "spec.clusterResourceWhitelist") != nil {
			t.Fatal("invalid grant")
		}
		if i == 1 && textField(check, "spec.namespaceResourceWhitelist[0].group") != "" {
			t.Fatal("wrong core group")
		}
		check["spec"].(object)["roles"] = []any{object{"name": "unauthorized"}}
		if _, err := a.ensure(ctx, want, false, r); err == nil {
			t.Fatal("broader grant accepted")
		}
	}
}

func TestExactRevisionAndTracking(t *testing.T) {
	app := marked("Application", "root-demo", "argo", "owner")
	child := marked("Application", "work", "argo", "owner")
	metadata(child)["annotations"].(object)["argocd.argoproj.io/tracking-id"] = trackingID("root-demo", resource(child))
	app["status"] = object{"sourceType": "Directory", "sync": object{"status": "Synced", "revision": "exact"}, "health": object{"status": "Healthy"}, "operationState": object{"phase": "Succeeded", "syncResult": object{"revision": "exact"}}, "resources": []any{object{"kind": "Application", "namespace": "argo", "group": "argoproj.io", "name": "work", "status": "Synced"}}}
	if !synced(app, "exact", "directory") || !tracks(app, child) {
		t.Fatal("valid root rejected")
	}
	metadata(app)["uid"] = "original"
	want := marked("Application", "root-demo", "argo", "owner")
	receipt := engine.Receipt{Kind: "Root", Name: "demo", UID: "original", Basis: "exact"}
	record := engine.Record{Outcome: "done", Identity: "cluster/original", Receipts: []engine.Receipt{receipt}}
	if !backupApplication(record, receipt, "cluster", app, want, "exact", "Directory") ||
		backupApplication(record, receipt, "cluster", app, want, "previous", "Directory") {
		t.Fatal("backup did not bind the observed revision")
	}
	metadata(app)["uid"] = "other"
	receipt.UID = uid(app)
	if backupApplication(record, receipt, "cluster", app, want, "exact", "Directory") {
		t.Fatal("backup accepted a replacement root")
	}
	if synced(app, "other", "directory") || synced(app, "exact", "helm") {
		t.Fatal("unverified root accepted")
	}
	metadata(child)["annotations"].(object)["argocd.argoproj.io/tracking-id"] = "other"
	if tracks(app, child) {
		t.Fatal("accepted foreign child")
	}
	app["status"].(object)["operationState"] = object{"phase": "Failed"}
	if synced(app, "exact", "directory") {
		t.Fatal("accepted stale sync")
	}
}

func TestPromotionRevision(t *testing.T) {
	base, target := strings.Repeat("a", 40), strings.Repeat("b", 40)
	a := routeAccess{}
	a.proof.Base = &base
	a.target = target
	if a.checkStage() == nil {
		t.Fatal("missing ref")
	}
	a.proof.StagingBranch = workspace.StagingBranch(target)
	if err := a.checkStage(); err != nil {
		t.Fatal(err)
	}
	a.proof.Branch = a.proof.StagingBranch
	if a.checkStage() == nil {
		t.Fatal("watched stage")
	}
	prior := []engine.Receipt{{Kind: "Application", Name: "demo", UID: "child"}, {Kind: "Revision", Name: "entry", UID: base, Basis: "render"}}
	now := append([]engine.Receipt(nil), prior...)
	now[1].UID = target
	if !sameTransfer(now, prior, true, a) || sameTransfer(now, prior, false, a) {
		t.Fatal("wrong transition")
	}
	now[0].UID = "replacement"
	if sameTransfer(now, prior, true, a) {
		t.Fatal("replacement child")
	}
	now[0] = prior[0]
	now[1].Basis = "changed"
	if sameTransfer(now, prior, true, a) {
		t.Fatal("different render")
	}
}

func TestRestoreReaderSecret(t *testing.T) {
	ctx := t.Context()
	active, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &testCluster{objects: map[string]object{}}
	a := routeAccess{cluster: cluster{f, "cluster"}, active: active, mark: "owner", instance: engine.Receipt{UID: "engine"}}
	secret := marked("Secret", "reader", "test", "owner")
	secret["apiVersion"] = "v1"
	key := keyOf(resource(secret))
	r := engine.Record{Creator: "first", Identity: "owner", Outcome: "unknown", Receipts: []engine.Receipt{{}, {}, {Kind: "Secret", Name: key, Basis: a.id, UID: "old"}, {}, {UID: "engine"}}}
	if _, err := a.ensure(ctx, secret, true, r); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ensure(ctx, secret, false, r); err != nil {
		t.Fatal("lost readback", err)
	}
	metadata(f.objects[key])["uid"] = "other"
	if _, err := a.ensure(ctx, secret, true, r); err == nil {
		t.Fatal("unrecorded reader accepted")
	}
	delete(f.objects, key)
	if _, err := a.ensure(ctx, secret, true, r); err == nil || f.writes != 1 {
		t.Fatal("blind recreate after lost placement")
	}
}
