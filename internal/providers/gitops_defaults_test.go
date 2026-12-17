package providers

import (
	"maps"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: ENGINE-44
func TestEngineChecksFollowTheCapability(t *testing.T) {
	rt, p := cloudRuntime(t)
	rt.b.Packages = maps.Clone(rt.b.Packages)
	engines, others := 0, 0
	for _, s := range p.Steps {
		if s.Binding == nil || s.FlowStep != "operator" {
			continue
		}
		ps, err := rt.packageStep(s)
		if err != nil {
			t.Fatal(err)
		}
		pkg := rt.b.Packages[ps.run.Binding.Addon]
		d := directStep{ps}
		if !pkg.Trusted("gitOpsEngine") {
			if d.gitOpsStep("operator") || d.providesEngine() {
				t.Fatalf("%s selected the engine checks without the capability", s.ID)
			}
			others++
			continue
		}
		engines++
		fork := api.AddonRef{Name: "engine-fork", Version: pkg.Ref.Version}
		renamed := pkg
		renamed.Ref = fork
		rt.b.Packages[fork] = renamed
		ps.run.Binding.Addon = fork
		if !d.gitOpsStep("operator") || d.gitOpsStep("instance") {
			t.Fatal("renamed shipped engine lost its checks")
		}
		renamed.Digest = "changed"
		rt.b.Packages[fork] = renamed
		modified := *ps.run.Package
		modified.Version += "-modified"
		ps.run.Package = &modified
		if renamed.Trusted("gitOpsEngine") || !d.gitOpsStep("operator") {
			t.Fatal("modified engine package skipped the checks")
		}
		modified.Delivers = nil
		if d.gitOpsStep("operator") || d.providesEngine() {
			t.Fatal("package without the capability selected the checks")
		}
	}
	if engines == 0 || others == 0 {
		t.Fatalf("need engine and other operator steps: %d %d", engines, others)
	}
}

func TestDefaultCustody(t *testing.T) {
	ctx := t.Context()
	active, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	d := directStep{&packageStep{runtime: &runtime{active: active}, run: api.Run{Package: &api.AddonSpec{}}}}
	s := plan.Step{ID: "operator"}
	r := engine.Record{Creator: "first", Request: "one", Outcome: "unknown"}
	f := &testCluster{objects: map[string]object{}}
	c := cluster{f, "cluster"}
	if err := d.beforeOperator(ctx, s, r, c, true); err != nil {
		t.Fatal(err)
	}
	for _, ref := range defaultObjects {
		key := keyOf(ref)
		meta := object{"name": ref.Name, "namespace": ref.Namespace, "uid": "fixed-" + key, "resourceVersion": "1", "managedFields": []any{object{"manager": "openshift-gitops-operator", "operation": "Update"}}}
		f.objects[key] = object{"apiVersion": ref.APIVersion, "kind": ref.Kind, "metadata": meta}
	}
	if err := d.beforeOperator(ctx, s, r, c, false); err != nil {
		t.Fatal(err)
	}
	if err := d.beforeOperator(ctx, s, engine.Record{Creator: "different"}, c, true); err == nil {
		t.Fatal("existing namespace accepted")
	}
	const name = "openshift-gitops-operator"
	sub := object{"apiVersion": "operators.coreos.com/v1alpha1", "kind": "Subscription", "metadata": object{"namespace": name, "name": name, "uid": "sub"}, "spec": object{"name": name}, "status": object{"installedCSV": "one"}}
	csv := object{"apiVersion": "operators.coreos.com/v1alpha1", "kind": "ClusterServiceVersion", "metadata": object{"namespace": name, "name": "one", "uid": "csv"}, "status": object{"phase": "Succeeded"}}
	for _, o := range []object{sub, csv} {
		f.objects[keyOf(resource(o))] = o
	}
	values := map[string]string{"startingCSV": "one"}
	receipts := []engine.Receipt{{Kind: "Kubernetes", Name: keyOf(resource(sub)), UID: "sub", Basis: c.id}}
	if _, err := c.operatorDefaults(ctx, values, nil); err == nil {
		t.Fatal("missing subscription receipt")
	}
	ids, err := c.operatorDefaults(ctx, values, receipts)
	if err != nil || len(ids) != 4 {
		t.Fatal("missing defaults", err)
	}
	cm := f.objects[keyOf(defaultObjects[3])]
	metadata(cm)["ownerReferences"] = []any{object{"kind": "ArgoCD", "name": gitOpsNS, "uid": "different", "controller": true}}
	if _, err := c.operatorDefaults(ctx, values, receipts); err == nil {
		t.Fatal("other controller accepted")
	}
	metadata(cm)["ownerReferences"].([]any)[0].(object)["uid"] = ids[keyOf(defaultObjects[1])]
	if _, err := c.operatorDefaults(ctx, values, receipts); err != nil {
		t.Fatal(err)
	}
	want := marked("AppProject", "default", gitOpsNS, "local")
	delete(metadata(want), "annotations")
	want["spec"] = object{"description": "closed", "sourceRepos": []any{}, "destinations": []any{}}
	live := f.objects[keyOf(resource(want))]
	live["spec"] = object{"sourceRepos": []any{"*"}}
	set := resources{c: c, defaults: ids, identity: "instance", objects: []object{want}, saved: func(string) (string, error) { return "", nil }, remember: func(string, string) error { return nil }}
	o, err := set.inspect(ctx, engine.Record{})
	if err != nil || o.State != "absent" || o.Pin == c.id {
		t.Fatal("initial configuration", o, err)
	}
	if err = set.apply(ctx, r); err != nil || f.writes != 1 {
		t.Fatal(err)
	}
	live = f.objects[keyOf(resource(want))]
	live["spec"] = object{"description": "closed"}
	if o, err := set.inspect(ctx, r); err != nil || !o.Verified {
		t.Fatal("omitted lists", o, err)
	}
	live["spec"].(object)["roles"] = []any{"admin"}
	if resourceContent(live, want) {
		t.Fatal("open project accepted")
	}
	metadata(live)["uid"] = "different"
	if err = set.apply(ctx, r); err == nil || f.writes != 1 {
		t.Fatal("replacement configured")
	}
}
