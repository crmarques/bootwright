package providers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

const (
	cephKeys      = "synthetic-keys|"
	exportBefore  = cephKeys + "no object storage"
	exportGateway = cephKeys + "object storage"
)

// cephDetails stands in for the Ceph users of one add-on run. The observer
// proves them present only against a recorded export that holds their keys.
type cephDetails struct {
	answer   string
	fail     bool
	recorded []string
}

func (c *cephDetails) Package(_ context.Context, j runner.PackageJob) (map[string][]byte, error) {
	if j.Observe {
		state := c.answer
		if state == "" {
			state = "unknown"
			if strings.HasPrefix(string(j.Recorded["details"]), cephKeys) {
				state = "present"
			}
		}
		return map[string][]byte{"observation": []byte(state)}, nil
	}
	c.recorded = append(c.recorded, string(j.Recorded["details"]))
	if !strings.HasPrefix(string(j.Recorded["details"]), cephKeys) {
		return nil, errors.New("the export would see foreign users")
	}
	if c.fail {
		return nil, errors.New("the export script failed")
	}
	return map[string][]byte{"details": []byte(exportGateway), "cephUsers": []byte(`["client.healthchecker-hub-east"]`)}, nil
}

type refreshFixture struct {
	active   workspace.Context
	step     plan.Step
	record   engine.Record
	driver   *playStep
	ceph     *cephDetails
	previous string
}

// A done ceph-details record of the current build, written before the
// binding named an object gateway, against the binding that names one.
func refreshCephDetails(t *testing.T) refreshFixture {
	t.Helper()
	ctx := t.Context()
	current := trackedExample(t, "cloud-platform")
	var before []desiredstate.SourceFile
	for _, f := range current {
		if strings.HasSuffix(f.Path(), "addon-bindings/data-foundation.yaml") {
			text := strings.Replace(string(f.Bytes()), "      objectGateway: rgw-default\n", "", 1)
			text = strings.Replace(text, "\n    secrets:\n      gatewayTrust: internal-ca-bundle\n", "\n", 1)
			if text == string(f.Bytes()) {
				t.Fatal("the example binding names no object gateway")
			}
			f = desiredstate.NewSourceFile(f.Path(), []byte(text))
		}
		before = append(before, f)
	}
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "lab", before)
	if err != nil {
		t.Fatal(err)
	}
	first, err := active.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	head, err := active.Update(ctx, first, current, "name the object gateway")
	if err != nil {
		t.Fatal(err)
	}
	base := &runtime{active: active, store: store}
	old, err := base.historical(ctx, first, nil)
	if err != nil {
		t.Fatal(err)
	}
	now, err := base.historical(ctx, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for key, s := range now.steps {
		if s.FlowStep == "ceph-details" && s.Target == "OpenShiftCluster/hub-east" {
			id = key
		}
	}
	recipe, step := old.steps[id], now.steps[id]
	if id == "" || recipe.Request == step.Request || recipe.Immutable != step.Immutable {
		t.Fatal("the fixture does not move only the ceph-details request", id)
	}
	pkg, err := now.packageStep(step)
	if err != nil || len(pkg.step.Ansible.Outputs) != 2 || pkg.step.Ansible.Retry != "safe" {
		t.Fatal("not the shipped ceph-details step", err)
	}
	ceph := &cephDetails{}
	d := &playStep{packageStep: pkg, runner: ceph}
	d.jobs = func(_ context.Context, _ plan.Step, _ engine.Record, observe bool, recorded map[string][]byte) (runner.PackageJob, error) {
		return runner.PackageJob{Observe: observe, Recorded: recorded, Outputs: []string{"details", "cephUsers"}}, nil
	}
	rec := engine.Record{Action: "ansible", Object: recipe.Object, Recipe: &recipe, Request: recipe.Request, Immutable: recipe.Immutable, Commit: first, Creator: "install", Operation: "install", Attempt: 1, Identity: d.runID() + "/ceph-details", Outcome: "done"}
	if err = active.SaveOutputs(id, attempt(rec), map[string][]byte{"details": []byte(exportBefore), "cephUsers": []byte(`["client.healthchecker-hub-east"]`)}); err != nil {
		t.Fatal(err)
	}
	step.Needs = nil
	return refreshFixture{active: active, step: step, record: rec, driver: d, ceph: ceph, previous: attempt(rec)}
}

func (f refreshFixture) execution(rec engine.Record) engine.Execution {
	return engine.Execution{
		State:     &engine.State{Records: map[string]engine.Record{f.step.ID: rec}},
		Operation: &engine.Operation{ID: "refresh", Command: "apply", Scope: "all", Plan: &plan.Plan{Steps: []plan.Step{f.step}}},
		Drivers:   map[string]engine.Driver{f.step.ID: f.driver},
		Save:      func(*engine.State) error { return nil },
	}
}

func (f refreshFixture) output(t *testing.T, version string) string {
	t.Helper()
	parts, err := f.active.Outputs(f.step.ID, version)
	if err != nil {
		t.Fatal(err)
	}
	return string(parts["details"])
}

// Proves: PACKAGES-21, PACKAGES-55, PACKAGES-S16
func TestChangedOutputStepUpdatesAndKeepsTheVerifiedOutputs(t *testing.T) {
	ctx := t.Context()
	f := refreshCephDetails(t)
	run := f.execution(f.record)
	preview := run.Preview(ctx, true)
	if preview[0].Decision != "update" || !strings.Contains(preview[0].Note, "ceph-details") || !strings.Contains(preview[0].Note, "refresh its outputs") {
		t.Fatal("a moved ceph-details request is not an update", preview)
	}
	if strings.Contains(preview[0].Note, cephKeys) {
		t.Fatal("the note shows the export")
	}
	if err := run.Execute(ctx, preview); err != nil {
		t.Fatal(err)
	}
	rec := run.State.Records[f.step.ID]
	if rec.Outcome != "done" || rec.Request != f.step.Request || rec.Attempt != 2 || rec.PriorAttempt != 0 || rec.PriorRequest != "" || rec.Identity != f.record.Identity {
		t.Fatal("the update did not finish", rec)
	}
	if len(f.ceph.recorded) != 1 || f.ceph.recorded[0] != exportBefore {
		t.Fatal("the run did not read the last verified export", f.ceph.recorded)
	}
	if f.output(t, attempt(rec)) != exportGateway || f.output(t, f.previous) != exportBefore {
		t.Fatal("lost an output version")
	}
	again := f.execution(rec).Preview(ctx, true)
	if again[0].Decision != "unchanged" {
		t.Fatal("the refreshed step does not plan unchanged", again)
	}
}

// Proves: PACKAGES-21, PACKAGES-22, PACKAGES-55, PACKAGES-S16
func TestFailedOutputRefreshKeepsTheOldOutputs(t *testing.T) {
	ctx := t.Context()
	f := refreshCephDetails(t)
	f.ceph.fail = true
	run := f.execution(f.record)
	if err := run.Execute(ctx, run.Preview(ctx, true)); err == nil {
		t.Fatal("a failed export completed")
	}
	rec := run.State.Records[f.step.ID]
	if rec.Outcome == "done" || rec.Request != f.step.Request || rec.PriorAttempt != f.record.Attempt || rec.PriorRequest != f.record.Request {
		t.Fatal("the failed run lost the verified attempt", rec)
	}
	if f.output(t, attempt(rec)) != "" || f.output(t, f.previous) != exportBefore {
		t.Fatal("the failed run changed the outputs")
	}
	o, err := f.driver.Observe(ctx, f.step, rec)
	if err != nil || o.State != "partial" || !o.Stopped || !o.RetrySafe || o.Verified {
		t.Fatal("the unfinished refresh is not a retry-safe partial step", o, err)
	}
	f.ceph.fail = false
	retry := f.execution(rec)
	preview := retry.Preview(ctx, true)
	if preview[0].Decision != "create" {
		t.Fatal("the refresh does not run again", preview)
	}
	if err = retry.Execute(ctx, preview); err != nil {
		t.Fatal(err)
	}
	done := retry.State.Records[f.step.ID]
	if done.Outcome != "done" || done.PriorAttempt != 0 || f.output(t, attempt(done)) != exportGateway || f.output(t, f.previous) != exportBefore {
		t.Fatal("the retry did not record new outputs", done)
	}
	if len(f.ceph.recorded) != 2 || f.ceph.recorded[1] != exportBefore {
		t.Fatal("the retry did not read the last verified export", f.ceph.recorded)
	}
}

// Proves: PACKAGES-55
func TestOutputRefreshRefusals(t *testing.T) {
	ctx := t.Context()
	for _, c := range []struct {
		name   string
		change func(*refreshFixture)
	}{
		{"manual", func(f *refreshFixture) {
			a := *f.driver.step.Ansible
			a.Retry = "manual"
			f.driver.step.Ansible = &a
		}},
		{"unknown", func(f *refreshFixture) { f.ceph.answer = "unknown" }},
		{"foreign", func(f *refreshFixture) { f.ceph.answer = "foreign" }},
		{"absent", func(f *refreshFixture) { f.ceph.answer = "absent" }},
		{"other output", func(f *refreshFixture) {
			a := *f.driver.step.Ansible
			a.Outputs = a.Outputs[:1]
			f.driver.step.Ansible = &a
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := refreshCephDetails(t)
			c.change(&f)
			preview := f.execution(f.record).Preview(ctx, true)
			if preview[0].Decision != "blocked" || preview[0].Reason != "safety.unknown-state" {
				t.Fatal("refused transition planned", preview)
			}
			if len(f.ceph.recorded) != 0 {
				t.Fatal("a refused transition ran the export")
			}
		})
	}
}

// Proves: PACKAGES-19, PACKAGES-55
func TestUnchangedOutputStepPlansUnchanged(t *testing.T) {
	ctx := t.Context()
	f := refreshCephDetails(t)
	rec := f.record
	recipe := f.step
	rec.Recipe, rec.Request, rec.Attempt = &recipe, f.step.Request, 3
	if err := f.active.SaveOutputs(f.step.ID, attempt(rec), map[string][]byte{"details": []byte(exportGateway), "cephUsers": []byte(`[]`)}); err != nil {
		t.Fatal(err)
	}
	preview := f.execution(rec).Preview(ctx, true)
	if preview[0].Decision != "unchanged" || rec.Immutable != f.step.Immutable {
		t.Fatal("a current ceph-details record does not plan unchanged", preview)
	}
}
