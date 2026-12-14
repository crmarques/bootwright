package providers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
)

type journalFixture map[string]map[string][]byte

func (f journalFixture) Outputs(key, id string) (map[string][]byte, error) { return f[key+id], nil }
func (f journalFixture) SaveOutputs(key, id string, proof map[string][]byte) error {
	if f[key+id] != nil {
		return errors.New("duplicate action")
	}
	f[key+id] = proof
	return nil
}

type updater struct {
	t       *testing.T
	journal journalFixture
	view    object
	hops    []engine.ReleaseHop
	patches int
}

func (f *updater) Command(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	if args[0] == "patch" {
		if f.patches >= len(f.hops) {
			f.t.Fatal("unexpected write")
		}
		h := f.hops[f.patches]
		if len(f.journal["test/replay/"+h.To+"/request1"]) == 0 {
			f.t.Fatal("patch before durable request")
		}
		var ops []object
		if json.Unmarshal([]byte(strings.TrimPrefix(args[4], "--patch=")), &ops) != nil || len(ops) != 5 || ops[0]["value"] != "cv" || ops[1]["value"] != "12" || ops[2]["value"] != "cluster" || ops[3]["value"] != h.Channel || digest(ops[4]["value"]) != digest(object{"image": h.Image, "version": h.To}) {
			f.t.Fatal("unbounded patch", args)
		}
		f.patches++
		f.view["spec"] = object{"clusterID": "cluster", "channel": h.Channel, "desiredUpdate": ops[4]["value"]}
		f.view["status"].(object)["history"] = []any{object{"version": h.To, "image": h.Image, "state": "Completed", "verified": true}}
		if f.patches == 1 {
			return nil, errors.New("lost reply")
		}
		return nil, nil
	}
	if args[0] != "get" {
		f.t.Fatal("unexpected command")
	}
	var req object
	if err := json.Unmarshal(in, &req); err != nil {
		return nil, err
	}
	if req["kind"] == "ConfigMap" {
		metadata(req)["uid"] = "owner-id"
		req["data"] = object{"owner": "mark"}
		return json.Marshal(req)
	}
	return json.Marshal(f.view)
}

func TestReplayInterruption(t *testing.T) {
	image := func(letter string) string { return "example.test/release@sha256:" + strings.Repeat(letter, 64) }
	b := engine.Rebuild{Version: "4.22.22", Image: image("a"), Steps: []engine.ReleaseHop{
		{From: "4.22.22", To: "4.22.25", Image: image("b"), Channel: "stable-4.22"},
		{From: "4.22.25", To: "4.22.27", Image: image("c"), Channel: "stable-4.22"},
	}}
	conditions := []any{}
	for k, v := range map[string]string{"Available": "True", "Failing": "False", "Progressing": "False", "Upgradeable": "True", "RetrievedUpdates": "True"} {
		conditions = append(conditions, object{"type": k, "status": v})
	}
	status := object{"history": []any{object{"version": b.Version, "image": b.Image, "state": "Completed"}}, "conditions": conditions}
	f := &updater{t: t, journal: journalFixture{}, hops: b.Steps, view: object{"kind": "ClusterVersion", "apiVersion": "config.openshift.io/v1", "metadata": object{"name": "version", "uid": "cv", "resourceVersion": "12"}, "spec": object{"clusterID": "cluster"}, "status": status}}
	p := replay{journal: f.journal, key: "test", attempt: "1", client: cluster{clusterCommand: f}, cluster: "cluster", owner: "mark", ownerUID: "owner-id", versionUID: "cv", check: func() error { return nil }}
	ctx := t.Context()
	allow := func(h engine.ReleaseHop) {
		status["availableUpdates"] = []any{object{"version": h.To, "image": h.Image}}
	}
	allow(b.Steps[0])
	if err := p.run(ctx, b, false); !errors.Is(err, resumeReplay) || f.patches != 0 || len(f.journal) != 0 {
		t.Fatal("preview wrote", err)
	}
	status["conditionalUpdates"] = []any{object{"release": object{"version": b.Steps[0].To}}}
	if err := p.run(ctx, b, true); !errors.Is(err, rejectedRelease) || f.patches != 0 {
		t.Fatal("accepted risk", err)
	}
	delete(status, "conditionalUpdates")
	if err := p.run(ctx, b, true); err == nil || f.patches != 1 || len(f.journal) != 1 {
		t.Fatal("lost reply not recorded", err)
	}
	if err := p.run(ctx, b, true); !errors.Is(err, rejectedRelease) || f.patches != 1 || len(f.journal) != 2 {
		t.Fatal("withdrew next edge", err)
	}
	allow(b.Steps[1])
	f.view["spec"].(object)["clusterID"] = "replacement"
	if err := p.run(ctx, b, true); err == nil || f.patches != 1 {
		t.Fatal("changed identity")
	}
	f.view["spec"].(object)["clusterID"] = "cluster"
	if err := p.run(ctx, b, true); err != nil || f.patches != 2 || len(f.journal) != 4 {
		t.Fatal("could not resume", err)
	}
	if err := p.run(ctx, b, true); err != nil || f.patches != 2 {
		t.Fatal("repeated hop", err)
	}
}

func TestReleaseIntent(t *testing.T) {
	raw := []byte("apiVersion: bootwright.io/v1alpha1\nkind: ReleasePath\nmetadata:\n  name: east\n\nspec:\n  steps:\n    - from: 4.22.22\n      to: 4.22.27\n      channel: stable-4.22\n")
	target := engine.ReleaseTarget{Cluster: "east", Input: "4.22.22", Version: "4.22.27", Channel: "stable-4.22", Repository: "ops", Commit: "one"}
	tree := map[string][]byte{"openshift-release/clusters/east/replay.yaml": raw}
	route, err := replayRoute(tree, target)
	if err != nil {
		t.Fatal(err)
	}
	payload := "example.test/release@sha256:"
	build := engine.Rebuild{Version: target.Input, Image: payload + strings.Repeat("a", 64), Artifacts: map[string]string{"installer": "digest"}, Steps: []engine.ReleaseHop{{From: target.Input, To: target.Version, Image: payload + strings.Repeat("b", 64), Channel: target.Channel}}}
	if err = validateBuild(target, target.Input, build.Artifacts, route, build); err != nil {
		t.Fatal(err)
	}
	build.Steps[0].Channel = "fast"
	if validateBuild(target, target.Input, build.Artifacts, route, build) == nil {
		t.Fatal("accepted changed channel")
	}
	now := time.Now()
	r := releaseReview{Context: "test", Blueprint: "two", Cluster: "east", Repository: "ops", Commit: "one", Method: "replay", Checked: now, Expires: now.Add(time.Hour), Available: true, SignaturesVerified: true, Supported: true, Connected: true}
	op := &engine.Operation{ReleaseRebuild: map[string]string{"east": "replay"}, Commit: "two"}
	if !r.matches(now, "test", op, target) || r.matches(r.Expires, "test", op, target) || r.matches(now, "other", op, target) {
		t.Fatal("review scope")
	}
	target.Version = "4.22.26"
	if _, err = replayRoute(tree, target); err == nil {
		t.Fatal("accepted path after Git revert")
	}
	desired := object{"version": "4.22.27"}
	cv := object{"apiVersion": "config.openshift.io/v1", "kind": "ClusterVersion", "metadata": object{"name": "version"}, "spec": object{"channel": "stable-4.22", "desiredUpdate": desired}}
	if _, err = renderedTarget([]object{cv}); err != nil {
		t.Fatal(err)
	}
	if _, err = renderedTarget([]object{cv, cv}); err == nil {
		t.Fatal("accepted duplicate")
	}
	desired["force"] = false
	if _, err = renderedTarget([]object{cv}); err == nil {
		t.Fatal("accepted extra field")
	}
}

func TestClusterVersionHandoff(t *testing.T) {
	image := "example.test/release@sha256:" + strings.Repeat("a", 64)
	live := object{"metadata": object{"uid": "cv"}, "spec": object{"clusterID": "a"}, "status": object{"conditions": []any{object{"type": "Available", "status": "True"}}, "history": []any{object{"version": "4.22.22", "state": "Completed", "image": image}}}}
	rec := engine.Record{Outcome: "done", Identity: "a", Receipts: []engine.Receipt{{Kind: "ClusterVersion", Name: "version", UID: "cv", Basis: "a"}, {Kind: "OpenShiftRelease", Name: "4.22.22", UID: image, Basis: "a"}}}
	want := object{"apiVersion": "config.openshift.io/v1", "kind": "ClusterVersion", "metadata": object{"name": "version", "annotations": object{"argocd.argoproj.io/sync-options": "Delete=false"}}, "spec": object{"channel": "stable-4.22", "desiredUpdate": object{"version": "4.22.22"}}}
	if !releaseHandoff(rec, "a", live, want, true) {
		t.Fatal("failed to hand off a verified installation")
	}
	metadata(live)["annotations"] = object{"argocd.argoproj.io/tracking-id": "foreign"}
	if releaseHandoff(rec, "a", live, want, true) {
		t.Fatal("accepted another application")
	}
	delete(metadata(live), "annotations")
	metadata(live)["uid"] = "replacement"
	if releaseHandoff(rec, "a", live, want, true) {
		t.Fatal("accepted a replacement")
	}
}
