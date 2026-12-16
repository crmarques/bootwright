package engine

import (
	"fmt"
	"testing"

	"github.com/crmarques/bootwright/internal/plan"
)

type queuedDriver struct {
	fixture
	checks int
}

func (d *queuedDriver) ExclusiveResource() string {
	d.checks++
	return "cluster/east"
}

func sharedCluster(n int) Execution {
	e := operation()
	e.Operation.Plan = &plan.Plan{}
	e.Drivers = map[string]Driver{}
	for i := range n {
		id := fmt.Sprintf("child-%d", i)
		e.Operation.Plan.Steps = append(e.Operation.Plan.Steps, plan.Step{ID: id, Request: id})
		e.Drivers[id] = &queuedDriver{fixture: fixture{state: "absent"}}
	}
	return e
}

// PLAN-17, PLAN-23. A lost reply must release the shared resource for
// independent children without rescanning the entire queue after each one.
func TestSharedClusterQueue(t *testing.T) {
	e := sharedCluster(64)
	e.Drivers["child-0"].(*queuedDriver).loseReply = true
	ctx := t.Context()
	if e.Execute(ctx, e.Preview(ctx, true)) == nil {
		t.Fatal("unconfirmed effect")
	}
	checks := 0
	for id, driver := range e.Drivers {
		d := driver.(*queuedDriver)
		checks += d.checks
		if d.calls != 1 || id != "child-0" && e.State.Records[id].Outcome != "done" {
			t.Fatal(id, d.calls)
		}
	}
	if checks != 2*len(e.Drivers) {
		t.Fatalf("%d resource checks for %d steps", checks, len(e.Drivers))
	}
}

func BenchmarkSharedCluster(b *testing.B) {
	for b.Loop() {
		e := sharedCluster(1000)
		if err := e.Execute(b.Context(), e.Preview(b.Context(), true)); err != nil {
			b.Fatal(err)
		}
	}
}
