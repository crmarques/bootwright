//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"reflect"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/power"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contextfs"
)

// keyringState is what a context's keyring publishes: its identity
// reservations, which it keeps forever against reuse, and its bindings.
type keyringState struct {
	record   []byte
	bindings []string
}

type bindingListing interface {
	Bindings(context.Context, custody.BindingsRequest) ([]string, error)
}

func keyringOf(t *testing.T, repository *contextfs.Store, services cli.Services, name string) keyringState {
	t.Helper()
	ctx := context.Background()
	snapshot, err := repository.SecretContext(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	var state keyringState
	if err := repository.ReadSecrets(ctx, snapshot.Context, func(area secretstore.Area) error {
		record, _, err := area.ReadMutable(ctx, secretstore.RecordPath, secretstore.RecordMaximum)
		state.record = record
		return err
	}); err != nil {
		t.Fatal(err)
	}
	listing, ok := secretCustody(services).(bindingListing)
	if !ok {
		t.Fatal("binding custody is not composed")
	}
	if state.bindings, err = listing.Bindings(ctx, custody.BindingsRequest{ContextName: name}); err != nil {
		t.Fatal(err)
	}
	return state
}

// A bounded consumer of one context reads its material while a bounded run of
// another holds the context store's shared lock, over the real context store
// and local keyring: reading binds nothing, so it needs no exclusive lock. Any
// number of reads leaves that keyring's store record, which holds its identity
// reservations, and its bindings as they were.
func TestBoundedConsumersOfTwoContextsReadTogetherAndLeaveTheKeyringAsTheyFoundIt(t *testing.T) {
	t.Parallel()
	services, repository, input, _ := contextFixture(t)
	addSecretInput(t, input, "secret.yaml", secretDocument("opaque", "opaque", ""))
	for _, name := range []string{"alpha", "beta"} {
		contextRun(t, services, 0, "context", "init", "--name", name, "--input-dir", input)
		contextRun(t, services, 0, "secret", "encryption", "init", "--context", name)
		contextRun(t, services, 0, "secret", "set", "--context", name, "--name", "opaque",
			"--value-file", addSecretInput(t, t.TempDir(), "value", "synthetic-"+name+"-canary"))
	}
	reconciler, ok := services.Lifecycle.(lifecycle.Service)
	if !ok {
		t.Fatal("the lifecycle is not composed")
	}
	before := keyringOf(t, repository, services, "beta")
	if len(before.record) == 0 {
		t.Fatal("the keyring holds no store record to compare")
	}
	ctx := context.Background()
	for attempt := 1; attempt <= 3; attempt++ {
		read := false
		err := repository.RunLifecycle(ctx, "alpha", func(lifecycle.RunView) error {
			return reconciler.WithMaterial(ctx, lifecycle.MaterialRequest{ContextName: "beta", Secrets: []string{"opaque"}},
				func(_ context.Context, material map[string]secrets.Material) error {
					value, _ := material["opaque"].Part(secrets.ValuePart)
					defer clear(value)
					read = string(value) == "synthetic-beta-canary"
					return nil
				})
		})
		if err != nil || !read {
			t.Fatalf("read %d of beta beside a bounded run of alpha = %v, read its own material %t", attempt, err, read)
		}
	}
	if after := keyringOf(t, repository, services, "beta"); !reflect.DeepEqual(after, before) {
		t.Fatalf("three bounded reads moved beta's keyring from %+v to %+v", before, after)
	}
}

type boundedPowerFixture struct {
	repository *contextfs.Store
	desired    api.Catalog
}

func (f boundedPowerFixture) RenderEffective(context.Context, compilation.EffectiveRequest) (*compilation.EffectiveResult, error) {
	return &compilation.EffectiveResult{Effective: f.desired}, nil
}

func (boundedPowerFixture) Realization(context.Context, string, string) (machine.OwnershipState, bool, error) {
	return machine.OwnershipState{}, false, nil
}

func (boundedPowerFixture) ProvedIdentity(context.Context, string, string) (machine.HardwareIdentity, bool, error) {
	return machine.HardwareIdentity{}, false, nil
}

func (boundedPowerFixture) ControllerHost(context.Context) (power.HostIdentity, error) {
	return power.HostIdentity{UUID: "01010101-0101-0101-0101-010101010101", MACs: []string{"02:00:00:01:00:01"}}, nil
}

func (f boundedPowerFixture) WithRuntime(ctx context.Context, request lifecycle.RuntimeRequest, call func(context.Context, lifecycle.Runtime) error) error {
	return f.repository.RunLifecycle(ctx, request.ContextName, func(view lifecycle.RunView) error {
		runtime := lifecycle.Runtime{Context: view.Identity()}
		if request.Retain == nil {
			return call(ctx, runtime)
		}
		name, err := view.OpenRun(ctx, request.Retain)
		if err != nil {
			return err
		}
		output := operationstore.OpenRunOutput(ctx, view.Runs(), name)
		defer func() { _ = output.Close(ctx) }()
		runtime.Output = output
		runtime.Run = strings.TrimSuffix(name, ".output")
		runtime.Logs = []string{path.Join("contexts", request.ContextName, "runs", name)}
		runtime.LogLocation = view.Runs().Location() + "/" + name
		return call(ctx, runtime)
	})
}

func (boundedPowerFixture) Run(_ context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	var frozen power.Request
	if err := json.Unmarshal(request.Canonical, &frozen); err != nil {
		return lifecycle.RunResult{}, err
	}
	if _, err := fmt.Fprintln(request.Output, frozen.Identity.Object); err != nil {
		return lifecycle.RunResult{}, err
	}
	data, err := json.Marshal(power.Evidence{
		Machine: frozen.Identity.Object, Request: request.Digest, Power: "on", Previous: "off", Postcondition: true, Changed: true,
	})
	return lifecycle.RunResult{Outcome: "changed", Evidence: data}, err
}

type beforePowerResult struct {
	bytes.Buffer
	before func()
}

func (w *beforePowerResult) Write(data []byte) (int, error) {
	if w.before != nil {
		before := w.before
		w.before = nil
		before()
	}
	return w.Buffer.Write(data)
}

func TestAPowerBatchPastTheRunBoundKeepsEveryNamedRun(t *testing.T) {
	t.Parallel()
	services, repository, input, _ := contextFixture(t)
	contextRun(t, services, 0, "context", "init", "--name", "alpha", "--input-dir", input)
	field := func(name string, value api.Value) api.FieldValue { return api.FieldValue{Name: name, Value: value} }
	text := func(name, value string) api.FieldValue { return field(name, api.StringValue(value)) }
	objects := []api.Object{
		api.NewObject(api.Environment, "synthetic", api.Value{}, api.MapValue(
			field("controller", api.MapValue(text("machineRef", "service-host"))))),
		api.NewObject(api.Machine, "service-host", api.Value{}, api.MapValue(
			field("access", api.MapValue(field("local", api.MapValue()))))),
	}
	names := make([]string, 23)
	for index := range names {
		name := fmt.Sprintf("node-%02d", index+1)
		names[index] = name
		objects = append(objects, api.NewObject(api.Machine, name, api.Value{}, api.MapValue(
			field("os", api.MapValue(field("provided", api.MapValue()))),
			field("hardware", api.MapValue(
				field("bmc", api.MapValue(text("address", "https://"+name+".example.test/redfish/v1/Systems/1"), text("credentialsRef", "synthetic-bmc"))),
				field("nics", api.ListValue(api.MapValue(text("name", "eno1"), text("macAddress", fmt.Sprintf("02:00:00:01:01:%02x", index+1))))),
			)),
		)))
	}
	fixture := boundedPowerFixture{repository: repository, desired: api.NewCatalog(objects)}
	services.MachinePower = power.New(fixture, fixture, fixture, fixture, fixture, nil, nil, nil, nil)
	services.Logs = wireLogs(lifecycleDependencies{Logs: repository})
	args := func(names []string) []string {
		return []string{"machine", "start", "--context", "alpha", "--name", strings.Join(names, ","), "--output", "json"}
	}
	writer := &beforePowerResult{before: func() {
		contextRun(t, services, 0, args(names[20:])...)
		for index, name := range names {
			run := fmt.Sprintf("run-%06d", index+1)
			logs, _ := contextRun(t, services, 0, "logs", "--context", "alpha", "--run", run)
			if !strings.Contains(logs, name+"\n") {
				t.Fatalf("%s output %q does not identify %s", run, logs, name)
			}
		}
	}}
	var diagnostics bytes.Buffer
	if code := runServices(t.Context(), args(names[:20]), writer, &diagnostics, services); code != 0 || writer.before != nil {
		t.Fatalf("batch exit %d, result %q, diagnostics %q", code, writer.String(), diagnostics.String())
	}
}
