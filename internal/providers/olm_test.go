package providers

import (
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/renderer"
)

// VERSIONS-S6. The values and resources come from the same effective folder.
func TestCatalogSelection(t *testing.T) {
	const version = "operators.coreos.com/v1alpha1"
	image := "registry.example.test/operators/index@sha256:" + strings.Repeat("a", 64)
	values := map[string]string{"csv": "op.v1", "pin": image, "name": "index"}
	a := api.Approval{Subscription: "op", Namespace: "ns", Expect: api.SubscriptionInputs{StartingCSV: "csv", CatalogImage: "pin"}}
	sub := object{"apiVersion": version, "kind": "Subscription", "metadata": object{"namespace": "ns", "name": "op", "uid": "s"}, "spec": object{"installPlanApproval": "Manual", "startingCSV": "op.v1", "source": "index", "sourceNamespace": "market"}}
	cat := object{"apiVersion": version, "kind": "CatalogSource", "metadata": object{"namespace": "market", "name": "index", "uid": "c"}, "spec": object{"image": image, "sourceType": "grpc"}}
	check := func(valid bool, objects ...object) {
		t.Helper()
		set := resources{step: api.Step{Approve: []api.Approval{a}}, objects: objects, values: values}
		err := set.validateRender(plan.Step{})
		if valid && err != nil || !valid && !errors.Is(err, approvalMismatch) {
			t.Errorf("valid=%t got %v", valid, err)
		}
	}
	check(true, sub, cat)
	target, err := resolveApproval(a, values, []object{cat, sub})
	if err != nil {
		t.Fatal(err)
	}
	client := &testCluster{objects: map[string]object{keyOf(target.catalog): cat, keyOf(target.subscription): sub}}
	c := cluster{client, "demo"}
	sub["status"] = object{"installedCSV": target.csv}
	if err := c.subscription(t.Context(), target, false); err != nil {
		t.Fatal(err)
	}
	refuse := func() {
		t.Helper()
		if err := c.subscription(t.Context(), target, true); !errors.Is(err, approvalMismatch) || client.writes != 0 {
			t.Fatal("live mismatch", err)
		}
	}

	check(false, sub)
	check(false, cat)
	check(false, sub, cat, cat)
	spec := sub["spec"].(object)
	spec["sourceNamespace"] = "elsewhere"
	refuse()
	check(false, cat, sub)
	spec["sourceNamespace"] = "market"
	catSpec := cat["spec"].(object)
	catSpec["image"] = "registry.example.test/operators/index@sha256:" + strings.Repeat("b", 64)
	refuse()
	check(false, cat, sub)
	values["pin"] = "registry.example.test/operators/index:latest"
	catSpec["image"] = values["pin"]
	unpinned := resources{objects: []object{cat}}
	if err := unpinned.validateRender(plan.Step{}); !errors.Is(err, approvalMismatch) {
		t.Fatal("accepted a mutable catalog image without an approval", err)
	}
	check(false, cat, sub)
	a.Expect.CatalogImage, a.Expect.CatalogSource = "", "name"
	check(true, sub)
	check(false, sub, cat)
	spec["sourceNamespace"] = ""
	check(false, sub)
}

func TestCloudApprovals(t *testing.T) {
	rt, p := cloudRuntime(t)
	var count int
	var pinned, parent bool
	for _, s := range p.Steps {
		if s.Candidate == nil || s.Binding == nil {
			continue
		}
		d, err := rt.packageStep(s)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.step.Approve) == 0 {
			continue
		}
		t.Run(s.ID, func(t *testing.T) {
			candidate, err := d.prepare()
			if err != nil {
				t.Fatal(err)
			}
			admin := true
			profile := renderer.Profile{Access: api.ProjectAccess{Admin: &admin}, Helm: "/usr/bin/helm", Kustomize: "/usr/bin/kustomize", Release: d.release(), Version: "1.35.0", APIs: []string{"v1"}}
			objects, err := renderer.Render(t.Context(), candidate, profile)
			if err != nil {
				t.Fatal(err)
			}
			values, err := stepValues(candidate)
			if err != nil {
				t.Fatal(err)
			}
			set := resources{step: d.step, objects: objects, values: values}
			if err := set.validateRender(s); err != nil {
				t.Fatal(err)
			}
			count += len(set.approvals)
			for _, a := range set.approvals {
				if a.image != "" {
					pinned = true
				}
				if a.subscription.Name == "multicluster-engine" {
					parent = true
					values["engineStartingCSV"] = "other.v1"
					if err := set.validateRender(s); !errors.Is(err, approvalMismatch) {
						t.Fatal("ignored conflicting parent annotation", err)
					}
				}
			}
		})
	}
	if !pinned || !parent {
		t.Fatal("missing packaged catalog or operator-generated Subscription coverage")
	}
	t.Logf("validated %d approvals", count)
}
