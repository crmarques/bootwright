package providers

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/runner"
)

type bookCapture struct {
	book runner.Book
	vars any
}

func (c *bookCapture) Local(_ context.Context, book runner.Book, vars any) ([]byte, error) {
	c.book, c.vars = book, vars
	return json.Marshal(map[string]any{"Evidence": map[string]any{"request": "id"}})
}

func (c *bookCapture) Prepared(ctx context.Context, book runner.Book, vars any, _ func([]byte) error) ([]byte, error) {
	return c.Local(ctx, book, vars)
}

func physicalNodes(count int) []object {
	nodes := make([]object, count)
	for i := range nodes {
		nodes[i] = object{"substrate": "baremetal"}
	}
	return nodes
}

func TestInstallBudgetsScaleWithNodesAndWidth(t *testing.T) {
	// Proves: OPENSHIFT-62
	three, err := installBudgets(physicalNodes(3), 4)
	if err != nil {
		t.Fatal(err)
	}
	six, _ := installBudgets(physicalNodes(6), 4)
	twelve, _ := installBudgets(physicalNodes(12), 4)
	if !(three.BootSeconds < six.BootSeconds && six.BootSeconds < twelve.BootSeconds) || three.BootSeconds <= 1800 {
		t.Fatalf("boot budgets for 3, 6 and 12 physical nodes: %d %d %d", three.BootSeconds, six.BootSeconds, twelve.BootSeconds)
	}
	if _, err := installBudgets([]object{{"substrate": "unknown"}}, 4); err == nil {
		t.Fatal("an unknown arm was given a budget")
	}
}

func TestSendDerivesTheBookLimitFromTheLentWidth(t *testing.T) {
	// Proves: OPENSHIFT-62
	nodes := physicalNodes(6)
	budgets, _ := installBudgets(nodes, 4)
	job := installJob{
		identity: "id", installParts: map[string][]byte{}, installValues: map[string]string{},
		install: object{"budgets": budgetObject(budgets), "nodes": nodes},
	}
	run := &bookCapture{}
	ctx := parallel.WithLimit(context.Background(), 1)
	if _, err := job.send(ctx, run, "install", "apply", nil); err != nil {
		t.Fatal(err)
	}
	narrow, _ := installBudgets(nodes, 1)
	if run.book.Timeout != narrow.Limit(6) || run.book.Timeout <= 4*time.Hour {
		t.Fatalf("book limit %s, want the limit of width 1 %s", run.book.Timeout, narrow.Limit(6))
	}
	vars := run.vars.(object)["bootwright_cluster_install_request"].(object)["budgets"].(object)
	if vars["fanOut"] != 1 || vars["bootSeconds"] != narrow.BootSeconds {
		t.Fatalf("request budgets %v, want width 1 boot %d", vars, narrow.BootSeconds)
	}
	if job.install["budgets"].(object)["fanOut"] != 4 {
		t.Fatal("the reviewed installation pin changed")
	}
}
