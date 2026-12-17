package providers

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestDayTwoSwap(t *testing.T) {
	a := api.CephClusterSpec{Topology: api.CephTopology{
		Hosts:   []api.CephHost{{MachineRef: "data"}, {MachineRef: "arbiter"}},
		Stretch: &api.CephStretch{DataSiteRefs: []string{"a", "b"}, TiebreakerMachineRef: "arbiter"}}}
	b := a
	b.Topology.Hosts = slices.Clone(a.Topology.Hosts)
	b.Topology.Hosts[1].MachineRef = "successor"
	x := engine.Replacement{From: "arbiter", To: "successor", Cluster: "CephCluster/storage", Generation: "fsid", Version: "Y", Image: "image-Y", ID: "review"}
	if cephDelta(&a, &b, &x) == nil {
		t.Fatal("role still points to removed host")
	}
	b.Topology.Stretch = &api.CephStretch{DataSiteRefs: []string{"a", "b"}, TiebreakerMachineRef: "successor"}
	if cephDelta(&a, &b, &x) != nil || x.Role != "tiebreaker" {
		t.Fatal("rejected role handoff")
	}
	b.Topology.Stretch.DataSiteRefs[1] = "c"
	if cephDelta(&a, &b, &x) == nil {
		t.Fatal("unrelated failure domain changed")
	}
	x.Previous = []engine.Receipt{{Kind: "CephCluster", Basis: "fsid", UID: "generation"}, {Kind: "CephDaemon", UID: "arbiter.example", Basis: "fsid"}, {Kind: "CephImage", UID: "image-X", Basis: "fsid"}}
	v := ReplacementReview{Intent: x, Phase: "prepare", Evidence: "proof"}
	now := time.Now()
	state := &engine.State{Records: map[string]engine.Record{}}
	if v.Record(state, now) != nil || state.Replacement == nil || len(state.Records) > 0 {
		t.Fatal("premature cutover")
	}
	v.Intent = *state.Replacement
	v.Phase = "verify"
	p := replacementEvidence{Intent: x.ID, Phase: v.Phase, Generation: "fsid", Version: "Y", Image: x.Image, Checked: now, Expires: now.Add(time.Minute), Checks: map[string]string{}}
	for _, k := range v.checks() {
		p.Checks[k] = digest(k)
	}
	if !v.accepts(p, now) || v.accepts(p, p.Expires) {
		t.Fatal("freshness")
	}
	p.Version = "Z"
	if v.accepts(p, now) {
		t.Fatal("pending release")
	}
	p.Version = "Y"
	delete(p.Checks, "newMonitorInQuorum")
	if v.accepts(p, now) {
		t.Fatal("missing quorum")
	}
	after := slices.Clone(x.Previous)
	after[1].UID = "successor.example"
	if v.confirmed(after, "", nil) {
		t.Fatal("original release")
	}
	after[2].UID = x.Image
	if !v.confirmed(after, "", nil) {
		t.Fatal("verified successor")
	}
	if v.confirmed(append(after, x.Previous[1]), "", nil) {
		t.Error("retired daemon still present")
	}
	if v.confirmed(append(after, after[2]), "", nil) {
		t.Error("multiple release receipts")
	}
	after[0].UID = "another generation"
	if v.confirmed(after, "", nil) {
		t.Fatal("changed generation")
	}
	if v.Record(state, now) == nil || state.Replacement == nil {
		t.Fatal("missing observation")
	}
	v.records = map[string]engine.Record{x.Cluster: {Identity: x.Generation}}
	if v.Record(state, now) != nil || state.Replacement != nil || len(state.Replacements) != 1 || v.Record(state, now) == nil {
		t.Fatal("cutover must complete once")
	}
}

func TestDayTwoDisk(t *testing.T) {
	machine := func(serial string) *api.MachineSpec {
		return &api.MachineSpec{Hardware: &api.MachineHardware{DataDisks: []api.DataDisk{{SerialNumber: serial, SizeBytes: 10}, {SerialNumber: "stable"}}}}
	}
	a, b := machine("old"), machine("new")
	if !diskDelta(a, b, "old", "new") {
		t.Fatal("isolated data device")
	}
	a.Hardware.DataDisks[0].WWN = "previous"
	if diskDelta(a, b, "old", "new") {
		t.Error("weakened hardware identity")
	}
	a.Hardware.DataDisks[0].WWN = ""
	b.Hardware.DataDisks[1].SerialNumber = "also-new"
	if diskDelta(a, b, "old", "new") {
		t.Fatal("second change")
	}
	b = machine("new")
	b.Hardware.DataDisks[0].SizeBytes = 1
	if diskDelta(a, b, "old", "new") {
		t.Fatal("smaller device")
	}
	r := engine.Record{Request: "initial", Creator: "op", Attempt: 1}
	after := replacementRecord(r, plan.Step{Request: "approved"}, "new")
	if attempt(r) != attempt(after) || after.Request != "approved" {
		t.Fatal("lost installation proof")
	}
}

func TestDayTwoWorker(t *testing.T) {
	a := api.OpenShiftClusterSpec{Nodes: []api.OpenShiftNode{{Name: "one", Role: "worker", MachineRef: "m1"}}}
	b := api.OpenShiftClusterSpec{Nodes: []api.OpenShiftNode{{Name: "two", Role: "worker", MachineRef: "m2"}}}
	x := engine.Replacement{From: "m1", To: "m2", Generation: "cluster", Image: "Y", Version: "v2"}
	if ocpDelta(&a, &b, &x) != nil || x.Role != "worker" {
		t.Fatal("replacement")
	}
	x.Previous = []engine.Receipt{{Kind: "Node", Name: "one", UID: "old", Basis: "cluster"}, {Kind: "OpenShiftRelease", Name: "v1", UID: "X", Basis: "cluster"}}
	after := []engine.Receipt{{Kind: "Node", Name: "two", UID: "new", Basis: "cluster"}, {Kind: "OpenShiftRelease", Name: "v2", UID: "Y", Basis: "cluster"}}
	v := ReplacementReview{Intent: x}
	if !v.confirmed(after, "one", map[string]string{"nodeUID": "new"}) || v.confirmed(after, "one", map[string]string{"nodeUID": "old"}) {
		t.Fatal("native UID verification")
	}
	for _, id := range []string{"old", "unreviewed", "new"} {
		other := engine.Receipt{Kind: "Node", UID: id, Name: "extra", Basis: "cluster"}
		if v.confirmed(append(after, other), "one", map[string]string{"nodeUID": "new"}) {
			t.Errorf("unexpected member %s", id)
		}
	}
	b.Nodes[0].Role = "controlPlane"
	x.Role = ""
	if ocpDelta(&a, &b, &x) == nil {
		t.Fatal("escalated role")
	}
}

func TestDayTwoOwnership(t *testing.T) {
	old := []engine.Receipt{{Kind: "Kubernetes", Name: "v1/Service/default/api", UID: "original"}}
	next := slices.Clone(old)
	next[0].UID = "replaced"
	if reviewedInventory("step", old, next, publicationReview{}) {
		t.Fatal("silent replacement")
	}
	proof := publicationReview{Inventory: map[string]string{"step": digest([]any{old, next})}}
	if !reviewedInventory("step", old, next, proof) || reviewedInventory("other", old, next, proof) {
		t.Fatal("review scope")
	}
	next = append(slices.Clone(old), engine.Receipt{Kind: "Kubernetes", Name: "v1/Namespace//project"})
	if reviewedInventory("step", old, next, proof) {
		t.Fatal("unreviewed namespace")
	}
	now := time.Now()
	ip := object{"metadata": object{"uid": "plan"}, "spec": object{"generation": float64(2), "clusterServiceVersionNames": []any{"next"}}, "status": object{"plan": []any{"change"}}}
	sub := object{"metadata": object{"uid": "sub"}}
	u := engineUpgrade{FromCSV: "old", ToCSV: "next", PlanUID: "plan", SubscriptionUID: "sub", Expires: now.Add(time.Minute), PlanDigest: digest([]any{[]any{"next"}, 2, []any{"change"}})}
	if u.matches(sub, ip, "next") {
		t.Fatal("unadmitted upgrade record")
	}
	protected.Sandbox(t)
	file := protected.EngineUpgrades.Path("ctx-a", "east")
	record, err := json.Marshal(map[string]any{"context": "ctx-a", "checked": now, "expires": now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	writeEvidence(t, file, record)
	if u.admission, err = protected.EngineUpgrades.Admit(file, "ctx-a", now, new(engineUpgrade), nil); err != nil {
		t.Fatal(err)
	}
	if !u.matches(sub, ip, "next") {
		t.Fatal("reviewed manual upgrade")
	}
	writeEvidence(t, file, append(record, ' '))
	if u.matches(sub, ip, "next") {
		t.Fatal("upgrade record changed after admission")
	}
	writeEvidence(t, file, record)
	ip["status"] = object{"plan": []any{"replacement"}}
	if u.matches(sub, ip, "next") {
		t.Fatal("changed plan")
	}
}

func TestDayTwoConsumers(t *testing.T) {
	edges := map[string][]string{"grant": {"repo"}, "repo": {"child"}}
	steps := map[string]plan.Step{}
	records := map[string]engine.Record{"unrelated": {Outcome: "unknown"}}
	for _, id := range []string{"grant", "repo", "child"} {
		steps[id] = plan.Step{ID: id}
		records[id] = engine.Record{Outcome: "done"}
	}
	if !coveredConsumers(edges, steps, records, "grant") {
		t.Fatal("unrelated record blocked")
	}
	delete(steps, "child")
	if coveredConsumers(edges, steps, records, "grant") {
		t.Fatal("omitted reader")
	}
	now := time.Now()
	p := fleetProof{Context: "context", Fleet: "fleet", Active: "hub", Members: map[string]string{"member": "generation"}, ImportOwner: "operator", Fencing: "confirmed", Recovery: "verified", Checked: now, Expires: now.Add(time.Minute)}
	if !p.valid("fleet", "hub", p.Members) || p.valid("fleet", "other", p.Members) || p.valid("fleet", "hub", nil) {
		t.Fatal("active hub proof")
	}
}

func TestDayTwoCephPrefix(t *testing.T) {
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files.Files {
		if !strings.HasSuffix(f.Path(), "ceph-upgrade-01.yaml") {
			continue
		}
		second := strings.NewReplacer("name: ceph-upgrade-01", "name: ceph-upgrade-02", "v9.9.1-27200", "v9.9.2-27650", "v9.9.2-27650", "v9.9.3-30000", "405.el9cp", "433.el9cp", "433.el9cp", "500.el9cp").Replace(string(f.Bytes()))
		second += "\n  dependsOn:\n    sameTargetRefs:\n      - ceph-upgrade-01\n"
		files.Files = append(files.Files, desiredstate.NewSourceFile("addon-bindings/ceph-upgrade-02.yaml", []byte(second)))
		break
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	rt := newRuntime(workspace.Context{}, b, &engine.Operation{Plan: graph})
	id := "CephCluster/ceph-stretch"
	state := &engine.State{Records: map[string]engine.Record{id: {Identity: "generation", Outcome: "done"}}}
	var hops []plan.Step
	for _, s := range graph.Steps {
		if s.Action == "ansible" && s.Target == id && s.Binding != nil && b.Runs[s.Binding.ID()].Binding.Addon.Name == "ceph-upgrade" {
			hops = append(hops, s)
		}
	}
	if len(hops) != 2 {
		t.Fatal(hops)
	}
	for i, s := range hops {
		proof := engine.Receipt{Kind: "CephUpgrade", Name: []string{"20.2.1-433.el9cp", "20.2.1-500.el9cp"}[i], UID: "registry.example/ceph@sha256:" + digest(i), Basis: "generation"}
		state.Records[s.ID] = engine.Record{Request: s.Request, Recipe: &s, Receipts: []engine.Receipt{proof}, Outcome: "done"}
		got, e := rt.completed(t.Context(), id, state)
		if e != nil || len(got) != i+1 || got[i].receipt != proof {
			t.Fatal(i, e, got)
		}
	}
	first := state.Records[hops[0].ID]
	delete(state.Records, hops[0].ID)
	if _, e := rt.completed(t.Context(), id, state); e == nil {
		t.Fatal("missing first hop")
	}
	state.Records[hops[0].ID] = first
	state.Records[id] = engine.Record{Identity: "new", Outcome: "done"}
	if _, e := rt.completed(t.Context(), id, state); e == nil {
		t.Fatal("foreign FSID")
	}
}

func TestDayTwoReadiness(t *testing.T) {
	report := CopyReport{Installed: map[string]string{"east": "Y"}, Releases: map[string]ReleaseReadiness{
		"east": {Transition: "fail", Direct: RouteEvidence{State: "pass"}, Replay: RouteEvidence{State: "unknown"}},
		"west": {Transition: "unknown", Direct: RouteEvidence{State: "unknown"}, Replay: RouteEvidence{State: "fail"}},
	}}
	report.summarize()
	if report.Readiness.Candidate != "pass" || report.Readiness.Live != "fail" || report.Readiness.Recovery != "unknown" {
		t.Fatal(report.Readiness)
	}
	v := object{"status": object{"history": []any{object{"state": "Completed", "version": "Y", "image": "payload"}}}}
	target := engine.ReleaseTarget{Version: "Y", Image: "payload"}
	if transition(v, target) != "pass" {
		t.Fatal("completed target")
	}
	target.Image = "another"
	if transition(v, target) != "fail" {
		t.Fatal("payload substitution")
	}
	target.Version = "X"
	if transition(v, target) != "fail" {
		t.Fatal("downgrade")
	}
}

func TestDayTwoAbsorbJoins(t *testing.T) {
	joined := "cluster/join/two"
	x := engine.Replacement{ID: "reviewed", Cluster: "cluster"}
	state := &engine.State{Replacement: &x, Records: map[string]engine.Record{
		joined: {Action: "join", Object: "cluster", Identity: "uid", Outcome: "done"},
		"app":  {Needs: []string{"cluster", joined}},
	}}
	v := ReplacementReview{Phase: "verify", Intent: x, Evidence: "proof", records: map[string]engine.Record{"cluster": {Identity: "cluster-id"}}}
	if v.absorbJoins(state, []string{joined}) != nil || len(state.Records["app"].Needs) != 2 {
		t.Fatal("changed state before confirmation")
	}
	if v.Record(state, time.Now()) != nil || len(state.Retired[joined]) != 1 || !slices.Equal(state.Records["app"].Needs, []string{"cluster"}) {
		t.Fatal("lost enrollment history or ordering")
	}
	state.Records["other"] = engine.Record{Needs: []string{joined}}
	if v.absorbJoins(state, []string{joined}) == nil {
		t.Fatal("removed an independent dependency")
	}
}

func TestDayTwoStagingPreservesTransfer(t *testing.T) {
	var child childStep
	child.route.id = "route"
	child.entry.Path = "cluster/entry.yaml"
	r := engine.Record{Outcome: "done", Identity: "cluster/uid"}
	state := &engine.State{Records: map[string]engine.Record{"route/activate": {Outcome: "unknown", Receipts: []engine.Receipt{{Kind: "Child", Name: child.entry.Path, UID: r.Identity}}}}}
	if !child.transferred(state, r) {
		t.Fatal("lost ownership during interrupted promotion")
	}
	child.entry.Path = "new/entry.yaml"
	if child.transferred(state, r) {
		t.Fatal("new child bypassed handoff")
	}
}

func TestDayTwoIndirectSubscription(t *testing.T) {
	ref := api.ResourceCheck{Kind: "Subscription", APIVersion: olmVersion, Name: "indirect", Namespace: "ns"}
	set := resources{approvals: []approvalTarget{{subscription: ref, csv: "desired"}}}
	observed := set.observedObjects()
	if len(observed) != 1 || resource(observed[0]) != ref || textField(observed[0], "spec.startingCSV") != "desired" || len(set.objects) != 0 {
		t.Fatal("indirect subscription was lost or added to the write set")
	}
	set.objects = observed
	if len(set.observedObjects()) != 1 {
		t.Fatal("direct target counted twice")
	}
}

func TestDayTwoCephRetiredHops(t *testing.T) {
	x := api.CephRelease{DaemonImage: "ceph:X", HostPackageVersion: "X"}
	old := engine.Record{Identity: "fsid", Receipts: []engine.Receipt{{Kind: "CephRelease", Basis: "fsid", Name: "ceph:Y", UID: "Y"}, {Kind: "CephImage", Basis: "fsid", UID: "image-Y"}}}
	actual, image := observedCephRelease(x, old, nil)
	if actual.DaemonImage != "ceph:Y" || actual.HostPackageVersion != "Y" || image != "image-Y" {
		t.Fatal(actual, image)
	}
	old.Identity = "replacement"
	if actual, image = observedCephRelease(x, old, nil); actual != x || image != "" {
		t.Fatal("inherited a retired cluster")
	}
}

func TestCancelRequiresPreservedMembership(t *testing.T) {
	receipt := engine.Receipt{Kind: "Node", Name: "old", UID: "uid", Basis: "cluster"}
	x := engine.Replacement{ID: "hold", Generation: "cluster", Previous: []engine.Receipt{receipt}, PrepareProof: "original"}
	v := ReplacementReview{Intent: x, Phase: "cancel", Evidence: "independent"}
	state := &engine.State{Replacement: &x, Records: map[string]engine.Record{"machine": {Identity: "original"}}}
	now := time.Now()
	if v.Record(state, now) == nil || state.Replacement == nil {
		t.Fatal("released without native observation")
	}
	changed := receipt
	changed.UID = "successor"
	if v.originalMembership([]engine.Receipt{changed}) || v.originalMembership(nil) || v.originalMembership([]engine.Receipt{changed, receipt}) {
		t.Fatal("accepted membership change")
	}
	v.preserved = v.originalMembership([]engine.Receipt{receipt})
	if v.Record(state, now) != nil || state.Replacement != nil || len(state.CancelledReplacements) != 1 || len(state.Replacements) != 0 || state.Records["machine"].Identity != "original" || v.Record(state, now) == nil {
		t.Fatal("lost cancellation evidence or allowed replay")
	}
}

func TestAbandonedMaintenance(t *testing.T) {
	now := time.Now()
	x := engine.Replacement{ID: digest("hold"), Prepared: now, Generation: "generation", Version: "release", Image: "image", Previous: []engine.Receipt{{Kind: "Node", Basis: "generation", UID: "original"}}}
	v := ReplacementReview{Intent: x, Phase: "recover"}
	proof := replacementEvidence{Intent: x.ID, Phase: "recover", Generation: x.Generation, Version: x.Version, Image: x.Image, Checked: now, Expires: now.Add(time.Minute), Checks: map[string]string{}}
	for _, k := range v.checks() {
		proof.Checks[k] = digest(k)
	}
	if !v.accepts(proof, now) || v.accepts(proof, proof.Expires) {
		t.Fatal("review window")
	}
	delete(proof.Checks, "successorIsolated")
	if v.accepts(proof, now) {
		t.Fatal("unfenced replacement")
	}
	v.Evidence = "independent"
	state := &engine.State{Replacement: &x}
	if v.originalMembership(nil) || v.Record(state, now) == nil || state.Replacement == nil {
		t.Fatal("missing native inventory")
	}
	v.preserved = v.originalMembership(x.Previous)
	v.Intent.Before = "unreviewed"
	if v.Record(state, now) == nil {
		t.Fatal("changed hold")
	}
	v.Intent = x
	if v.Record(state, now) != nil || state.Replacement != nil || len(state.CancelledReplacements) != 1 || len(state.Replacements) != 0 {
		t.Fatal("recovery")
	}
	if v.Record(state, now) == nil {
		t.Fatal("replayed recovery")
	}
}

func TestMaintenanceReviewUsesOriginalGraph(t *testing.T) {
	ctx := t.Context()
	files, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "lab", files.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, err := active.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rt := &runtime{active: active, store: store}
	old, err := rt.historical(ctx, before, nil)
	if err != nil {
		t.Fatal(err)
	}
	const cluster = "CephCluster/ceph-stretch"
	step := old.steps[cluster]
	// The proposed machine and both cluster declarations are now unavailable
	// in the working draft. Recovery must use the recorded revision.
	draft, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/standalone/input-files")
	if err != nil {
		t.Fatal(err)
	}
	head, err := active.Update(ctx, before, draft.Files, "preserve newer draft")
	if err != nil {
		t.Fatal(err)
	}
	x := engine.Replacement{ID: digest("failed successor"), Cluster: cluster, Before: before, After: head, PrepareProof: "proof", Prepared: time.Now(), Generation: "original", SourceIdentity: "source", From: "ceph-dc3-arbiter", To: "missing"}
	state := &engine.State{Replacement: &x, Records: map[string]engine.Record{cluster: {Commit: before, Request: step.Request, Immutable: step.Immutable, Identity: x.Generation, Outcome: "done"}}}
	v, op, err := RecoverReplacement(ctx, store, active, state, nil)
	if err != nil || v.Phase != "recover" || v.Evidence != "" || op.Commit != before || !slices.Contains(v.Required, "successorIsolated") {
		t.Fatal("lost original review", err)
	}
	if err = v.Record(state, time.Now()); err == nil || state.Replacement == nil {
		t.Fatal("released without proof")
	}
	if got, err := active.Head(ctx); err != nil || got != head {
		t.Fatal("overwrote draft", err)
	}
	x.Before = head
	if _, _, err = RecoverReplacement(ctx, store, active, state, nil); err == nil {
		t.Fatal("accepted unrelated membership source")
	}
}
