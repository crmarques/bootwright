package providers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type bareHost struct{ untouched bool }

func (b bareHost) Local(_ context.Context, bk runner.Book, variables any) ([]byte, error) {
	v := variables.(object)
	req := v["bootwright_substrate_host_request"].(object)
	e := libvirtEvidence{Request: digest(req), Absent: true, Untouched: b.untouched}
	return json.Marshal(object{"evidence": e})
}

func bareHostProvider(t *testing.T, f runner.LocalRunner) *hypervisor {
	t.Helper()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	op := &engine.Operation{ID: "op-" + strings.Repeat("c", 32), Plan: &plan.Plan{}}
	rt := &runtime{active: c, op: op, index: map[string]api.Object{"Machine/controller": {Spec: &api.MachineSpec{Access: &api.MachineAccess{Local: &struct{}{}}}}}}
	provider, err := rt.libvirt(f, "local", &api.LibvirtProvider{MachineRef: "controller"})
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

// Proves: PLAN-20, SAFETY-3
func TestLibvirtHostWithoutPackagesIsAbsentOnlyWhenNothingOfTheProviderExists(t *testing.T) {
	step := plan.Step{ID: "MachineProvider/local", Object: "MachineProvider/local", Action: "provision"}
	for _, test := range []struct {
		name, state, decision, reason string
		untouched                     bool
		record                        engine.Record
	}{
		{name: "nothing exists", untouched: true, state: "absent", decision: "create"},
		{name: "a trace remains", state: "unknown", decision: "blocked", reason: "safety.unknown-state"},
		{name: "a record names the host", untouched: true, state: "unknown", decision: "blocked", reason: "safety.unknown-state", record: engine.Record{Outcome: "unknown"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := bareHostProvider(t, bareHost{untouched: test.untouched})
			o, err := provider.Observe(t.Context(), step, test.record)
			if err != nil || o.State != test.state || !engine.Answers(o.State) || o.Stopped != (test.state == "absent") {
				t.Fatalf("%+v %v", o, err)
			}
			run := engine.Execution{
				Operation: &engine.Operation{ID: "op-" + strings.Repeat("c", 32), Plan: &plan.Plan{Steps: []plan.Step{step}}},
				State:     &engine.State{Records: map[string]engine.Record{}},
				Drivers:   map[string]engine.Driver{step.ID: provider},
			}
			if test.record.Outcome != "" {
				run.State.Records[step.ID] = test.record
			}
			d := run.Preview(t.Context(), true)
			if len(d) != 1 || d[0].Decision != test.decision || d[0].Reason != test.reason {
				t.Fatalf("%+v", d)
			}
		})
	}
}
