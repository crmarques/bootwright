package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

type planCluster struct {
	*testCluster
	plans []object
}

func (c *planCluster) Command(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	if args[0] == "get" && args[1] == "installplan.operators.coreos.com" && in == nil {
		return json.Marshal(object{"items": c.plans})
	}
	return c.testCluster.Command(ctx, in, args...)
}

func chainPlan(name, csv, replaces string, generation int) object {
	return object{"apiVersion": olmVersion, "kind": "InstallPlan",
		"metadata": object{"namespace": "ns", "name": name, "uid": "uid-" + name, "ownerReferences": []any{object{"kind": "Subscription", "uid": "sub-uid"}}},
		"spec":     object{"approval": "Manual", "approved": true, "generation": float64(generation), "clusterServiceVersionNames": []any{csv}},
		"status": object{"bundleLookups": []any{object{"identifier": csv, "replaces": replaces,
			"catalogSourceRef": object{"name": "index", "namespace": "market"}}}}}
}

// Proves: VERSIONS-25, VERSIONS-S7.
func TestReplacementChain(t *testing.T) {
	target := approvalTarget{
		subscription: api.ResourceCheck{APIVersion: olmVersion, Kind: "Subscription", Name: "op", Namespace: "ns"},
		catalog:      api.ResourceCheck{APIVersion: olmVersion, Kind: "CatalogSource", Name: "index", Namespace: "market"},
		csv:          "op.v1",
	}
	sub := object{"apiVersion": olmVersion, "kind": "Subscription", "metadata": object{"namespace": "ns", "name": "op", "uid": "sub-uid"},
		"spec":   object{"installPlanApproval": "Manual", "startingCSV": "op.v1", "source": "index", "sourceNamespace": "market"},
		"status": object{"installedCSV": "op.v3"}}
	csv := object{"apiVersion": olmVersion, "kind": "ClusterServiceVersion", "metadata": object{"namespace": "ns", "name": "op.v3", "uid": "csv-uid"},
		"spec": object{"replaces": "op.v2"}, "status": object{"phase": "Succeeded"}}
	base := &testCluster{objects: map[string]object{keyOf(target.subscription): sub, keyOf(resource(csv)): csv}}
	fixture := &planCluster{testCluster: base}
	reset := func() {
		sub["status"].(object)["installedCSV"] = "op.v3"
		csv["spec"].(object)["replaces"] = "op.v2"
		csv["status"].(object)["phase"] = "Succeeded"
		fixture.plans = []object{chainPlan("ip1", "op.v1", "", 1), chainPlan("ip2", "op.v2", "op.v1", 2), chainPlan("ip3", "op.v3", "op.v2", 3)}
	}
	c := cluster{fixture, "demo"}
	run := func(delegated, write bool) (string, error) {
		target.delegated = delegated
		return c.subscriptionNote(t.Context(), target, write)
	}

	reset()
	note, err := run(false, false)
	if err != nil || !strings.Contains(note, "op.v2 (ip2) -> op.v3 (ip3)") || strings.Contains(note, "ip1") {
		t.Fatalf("%q %v", note, err)
	}
	if ok, notes, err := c.installedNotes(t.Context(), []approvalTarget{target}); !ok || err != nil || len(notes) != 1 {
		t.Fatal("observation", ok, notes, err)
	}
	if _, err := run(false, true); err != nil || base.writes != 0 {
		t.Fatal("a chain approved something", err, base.writes)
	}

	refused := map[string]func(){
		"no plans":            func() { fixture.plans = nil },
		"missing middle link": func() { fixture.plans = []object{fixture.plans[0], fixture.plans[2]} },
		"automatic plan":      func() { fixture.plans[1]["spec"].(object)["approval"] = "Automatic" },
		"unapproved plan":     func() { fixture.plans[2]["spec"].(object)["approved"] = false },
		"another subscription": func() {
			fixture.plans[1]["metadata"].(object)["ownerReferences"] = []any{object{"kind": "Subscription", "uid": "other"}}
		},
		"another catalog": func() {
			fixture.plans[1]["status"].(object)["bundleLookups"].([]any)[0].(object)["catalogSourceRef"].(object)["name"] = "other"
		},
		"installed not current": func() { csv["status"].(object)["phase"] = "Replacing" },
		"installed replaces":    func() { csv["spec"].(object)["replaces"] = "op.v0" },
		"generation not rising": func() { fixture.plans[1]["spec"].(object)["generation"] = float64(3) },
		"duplicate plans":       func() { fixture.plans = append(fixture.plans, chainPlan("ip3b", "op.v3", "op.v2", 4)) },
		"does not reach pinned": func() { fixture.plans[1] = chainPlan("ip2", "op.v2", "op.v0", 2) },
		"unrelated installed":   func() { sub["status"].(object)["installedCSV"] = "foreign.v9" },
	}
	for name, mutate := range refused {
		reset()
		mutate()
		if _, err := run(false, false); !errors.Is(err, approvalMismatch) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := run(true, true); !errors.Is(err, approvalMismatch) {
			t.Errorf("%s while processing approvals after transfer: %v", name, err)
		}
	}

	reset()
	fixture.plans = nil
	sub["status"].(object)["installedCSV"] = "op.v3"
	if note, err := run(true, false); err != nil || note != "" {
		t.Fatal("a transferred Subscription needs no chain", note, err)
	}
	fixture.plans = []object{chainPlan("ip3", "op.v3", "op.v2", 3)}
	fixture.plans[0]["spec"].(object)["approval"] = "Automatic"
	if _, err := run(true, false); err != nil {
		t.Fatal("a transferred Subscription may use automatic approval", err)
	}
	csv["status"].(object)["phase"] = "Installing"
	if _, err := run(true, false); !errors.Is(err, approvalMismatch) {
		t.Fatal("accepted a transferred CSV that is not Succeeded", err)
	}

	reset()
	long := func(top int) {
		fixture.plans = []object{chainPlan("ip1", "op.v1", "", 1)}
		for i := 2; i <= top; i++ {
			fixture.plans = append(fixture.plans, chainPlan(fmt.Sprintf("ip%d", i), fmt.Sprintf("op.v%d", i), fmt.Sprintf("op.v%d", i-1), i))
		}
		name := fmt.Sprintf("op.v%d", top)
		sub["status"].(object)["installedCSV"] = name
		top1 := object{"apiVersion": olmVersion, "kind": "ClusterServiceVersion", "metadata": object{"namespace": "ns", "name": name, "uid": "csv-top"},
			"spec": object{"replaces": fmt.Sprintf("op.v%d", top-1)}, "status": object{"phase": "Succeeded"}}
		base.objects[keyOf(resource(top1))] = top1
	}
	long(17)
	if _, err := run(false, false); err != nil {
		t.Fatal("refused a chain at the limit", err)
	}
	long(18)
	if _, err := run(false, false); !errors.Is(err, approvalMismatch) {
		t.Fatal("accepted a chain longer than the limit", err)
	}
}
