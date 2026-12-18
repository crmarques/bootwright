package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type loginObserver struct{ request string }

func (o *loginObserver) Package(_ context.Context, j runner.PackageJob) (map[string][]byte, error) {
	answer := o.request
	if j.Secrets["login"] != nil && answer == "credentials:login" {
		answer = "absent"
	}
	return map[string][]byte{"observation": []byte(answer)}, nil
}

func loginStep(t *testing.T, kind string) *playStep {
	t.Helper()
	active, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(t.Context(), "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	step := plan.Step{ID: "Secret/access", Object: "Secret/access", Action: "verify", OptionalSecret: true}
	op := &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{step}}}
	if err = active.PinCredentials(op, false); err != nil {
		t.Fatal(err)
	}
	spec := &api.SecretSpec{Type: kind}
	rt := &runtime{active: active, op: op, index: map[string]api.Object{step.ID: {Spec: spec}}, steps: map[string]plan.Step{step.ID: step}}
	def := api.SecretInput{InputDefinition: api.InputDefinition{Name: "login"}, Type: kind, OnMissing: "prompt"}
	run := api.Run{Package: &api.AddonSpec{Inputs: &api.AddonInputs{Secrets: []api.SecretInput{def}}},
		Binding: api.AddonBindingSpec{Inputs: &api.BindingInputs{Secrets: map[string]string{"login": "access"}}}}
	d := &playStep{packageStep: &packageStep{runtime: rt, run: run,
		binding: api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: "patch", TargetKind: api.Machine, TargetName: "node"}},
		step:    api.Step{Ansible: &api.AnsibleStep{Hosts: []api.HostGroup{{Target: new(true)}}, Secrets: []string{"login"}}}},
		runner: &loginObserver{request: "credentials:login"}}
	d.jobs = func(context.Context, plan.Step, engine.Record, bool, map[string][]byte) (runner.PackageJob, error) {
		return runner.PackageJob{Secrets: map[string]map[string][]byte{}}, nil
	}
	return d
}

// Proves: SECRETS-6, SECRETS-28, PACKAGES-19
func TestAuthorizationOnDemand(t *testing.T) {
	d := loginStep(t, "usernamePassword")
	ctx := t.Context()
	drivers := map[string]engine.Driver{"step": d}
	probe := func() (engine.Observation, error) { return d.look(ctx, plan.Step{}, engine.Record{}, nil, false) }
	if _, err := probe(); !errors.Is(err, diagnostics.ErrInteractionRequired) {
		t.Fatal(err)
	}
	observer := d.runner.(*loginObserver)
	var buffers [][]byte
	logins := BindAuthorization(drivers, func(_ context.Context, label, part string) ([]byte, error) {
		value := []byte("synthetic-" + part)
		buffers = append(buffers, value)
		return value, nil
	})
	observer.request = "present"
	if o, err := probe(); err != nil || !o.Verified || len(buffers) != 0 {
		t.Fatal(o, err)
	}
	observer.request = "credentials:other"
	if _, err := probe(); err == nil || len(buffers) != 0 {
		t.Fatal("ungranted input")
	}
	observer.request = "credentials:login"
	o, err := probe()
	if err != nil || o.State != "absent" || len(buffers) != 2 || len(d.login["login"]) != 2 {
		t.Fatal(o, err)
	}
	raw, _ := json.Marshal(d.op)
	if bytes.Contains(raw, []byte("synthetic-")) {
		t.Fatal("operation contains a login")
	}
	logins.Close()
	for _, b := range buffers {
		if !bytes.Equal(b, make([]byte, len(b))) {
			t.Fatal("retained password")
		}
	}
	if k, err := d.active.Keyring(); err != nil || len(k) != 0 {
		t.Fatal("unexpected keyring write", err)
	}
	if err := d.active.PinCredentials(d.op, true); err != nil {
		t.Fatal(err)
	}
	if _, err := probe(); !errors.Is(err, diagnostics.ErrInteractionRequired) {
		t.Fatal("reused login on resume", err)
	}
}

// Proves: SECRETS-6, SECRETS-28
func TestAuthorizationVersion(t *testing.T) {
	for _, expiry := range []string{"", "2000-01-01"} {
		d := loginStep(t, "token")
		id, err := d.active.Set("access", &api.SecretSpec{Type: "token"}, "", expiry, []byte("fixture"), "", false)
		if err != nil {
			t.Fatal(err)
		}
		defer BindAuthorization(map[string]engine.Driver{"step": d}, func(context.Context, string, string) ([]byte, error) { t.Fatal("unexpected prompt"); return nil, nil }).Close()
		if _, _, err := d.authorize(t.Context(), "login"); !errors.Is(err, diagnostics.ErrMissingValue) {
			t.Fatal("accepted unreviewed value", err)
		}
		d.op.SecretVersions["access"] = id
		parts, _, err := d.authorize(t.Context(), "login")
		if expiry == "" && (err != nil || string(parts["token"]) != "fixture") || expiry != "" && !errors.Is(err, diagnostics.ErrExpiredValue) {
			t.Fatal("stored login", err)
		}
		d.op.SecretVersions["access"] = "lost"
		if _, _, err := d.authorize(t.Context(), "login"); err == nil {
			t.Fatal("accepted missing pin")
		}
	}
}

// Proves: SECRETS-6, SECRETS-55
func TestAuthorizationShared(t *testing.T) {
	d := loginStep(t, "token")
	count := 0
	logins := BindAuthorization(map[string]engine.Driver{"step": d}, func(context.Context, string, string) ([]byte, error) {
		count++
		return []byte("fixture"), nil
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, _, err := d.authorize(t.Context(), "login"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	logins.Close()
	if count != 1 {
		t.Fatal(count)
	}
	var first []byte
	session := authorization{logins: map[string]map[string][]byte{}, prompt: func(_ context.Context, _, part string) ([]byte, error) {
		if part == "password" {
			return nil, diagnostics.ErrLoggedInput
		}
		first = []byte("test")
		return first, nil
	}}
	if _, err := session.read(t.Context(), "user", "login", []string{"username", "password"}); !errors.Is(err, diagnostics.ErrLoggedInput) || !bytes.Equal(first, make([]byte, 4)) {
		t.Fatal(err)
	}
}
