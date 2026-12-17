package engine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/plan"
)

type accessDriver struct {
	fixture
	facts []Access
}

func (d *accessDriver) Observe(ctx context.Context, s plan.Step, rec Record) (Observation, error) {
	o, err := d.fixture.Observe(ctx, s, rec)
	o.Access = d.facts
	return o, err
}

// Proves: STATE-81
func TestRecordKeepsAccessFacts(t *testing.T) {
	ctx := t.Context()
	first := []Access{{Name: "api", Value: "https://api.example.test:6443"}, {Name: "login", Value: "kubeadmin", Secret: "OpenShiftCluster/east"}}
	driver := &accessDriver{fixture: fixture{state: "absent"}, facts: first}
	e := Execution{State: &State{}, Operation: &Operation{ID: "op", Commit: "base", Plan: &plan.Plan{Steps: []plan.Step{{ID: "a", Request: "1"}}}},
		Drivers: map[string]Driver{"a": driver}, Save: func(*State) error { return nil }}
	if err := e.Execute(ctx, e.Preview(ctx, true)); err != nil {
		t.Fatal(err)
	}
	if got := e.State.Records["a"].Access; !slices.Equal(got, first) {
		t.Fatal("the created record lost its facts", got)
	}
	driver.facts = []Access{{Name: "api", Value: "https://api.other.example.test:6443"}}
	if err := e.Execute(ctx, e.Preview(ctx, true)); err != nil {
		t.Fatal(err)
	}
	if got := e.State.Records["a"].Access; !slices.Equal(got, driver.facts) {
		t.Fatal("a later verification must replace the facts", got)
	}
	data, err := json.Marshal(e.State.Records["a"])
	if err != nil || !strings.Contains(string(data), `"access":[{"name":"api","value":"https://api.other.example.test:6443"}]`) {
		t.Fatal(string(data), err)
	}
}
