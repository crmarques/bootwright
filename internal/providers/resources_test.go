package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

type testCluster struct {
	objects  map[string]object
	writes   int
	selector []object
}

func (c *testCluster) Command(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	if args[0] == "patch" {
		c.writes++
		return nil, nil
	}
	if slices.Contains(args, "-l") {
		return json.Marshal(object{"items": c.selector})
	}
	var o object
	if err := json.Unmarshal(in, &o); err != nil {
		return nil, err
	}
	key := keyOf(resource(o))
	if args[0] == "get" {
		if old := c.objects[key]; old != nil {
			return json.Marshal(old)
		}
		return nil, nil
	}
	if args[0] == "create" && c.objects[key] != nil {
		return nil, errors.New("duplicate")
	}
	c.writes++
	metadata(o)["uid"] = "fixed-" + key
	metadata(o)["resourceVersion"] = "1"
	c.objects[key] = o
	return json.Marshal(o)
}
func TestResourceReceipt(t *testing.T) {
	c := &testCluster{objects: map[string]object{}}
	want := object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": object{"name": "sample", "namespace": "demo"}, "data": object{"key": "requested"}}
	saved := map[string]string{}
	d := resources{objects: []object{want}, c: cluster{c, "cluster"}, identity: "step", saved: func(k string) (string, error) { return saved[k], nil }, remember: func(k, id string) error { saved[k] = id; return nil }}
	r := engine.Record{}
	if o, err := d.inspect(t.Context(), r); err != nil || o.State != "absent" {
		t.Fatal(err, o)
	}
	if err := d.apply(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	o, err := d.inspect(t.Context(), r)
	if err != nil || !o.Verified || len(o.Receipts) != 1 {
		t.Fatal("lost creation reply", o, err)
	}
	r.Receipts = o.Receipts
	r.Outcome = "done"
	live := c.objects[keyOf(resource(want))]
	live["data"] = object{"key": "drift"}
	if o, err = d.inspect(t.Context(), r); err != nil || !o.LiveDrift {
		t.Fatal("missed drift", o, err)
	}
	if err = d.apply(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	metadata(c.objects[keyOf(resource(want))])["uid"] = "replacement"
	if o, err = d.inspect(t.Context(), r); err != nil || o.State != "foreign" {
		t.Fatal("missed replacement", o, err)
	}
	if err = d.apply(t.Context(), r); err == nil || c.writes != 2 {
		t.Fatal("modified foreign object")
	}
}
func TestClusterChecks(t *testing.T) {
	live := &testCluster{}
	c := cluster{live, "a"}
	check := api.Check{Field: &api.FieldCheck{ResourceCheck: api.ResourceCheck{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "test", Selector: &api.ResourceSelector{MatchLabels: map[string]string{"role": "test"}}}, Path: "status.history[0].version", ValueFrom: "version"}}
	for _, v := range []string{"1", "2"} {
		live.selector = append(live.selector, object{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": object{"namespace": "test", "name": "test-" + v, "labels": object{"role": "test"}, "uid": "id-" + v}, "status": object{"history": []any{object{"version": v}}}})
	}
	for _, anyMatch := range []bool{true, false} {
		ok, err := c.check(t.Context(), check, map[string]string{"version": "1"}, anyMatch)
		if err != nil || ok != anyMatch {
			t.Fatal(anyMatch, ok, err)
		}
	}
}
func TestInitialApproval(t *testing.T) {
	client := &testCluster{objects: map[string]object{}}
	c := cluster{client, "a"}
	a := api.Approval{Subscription: "op", Namespace: "ns", Expect: api.SubscriptionInputs{StartingCSV: "csv", CatalogSource: "src"}}
	v := map[string]string{"csv": "one", "src": "vendor"}
	sub := object{"apiVersion": "operators.coreos.com/v1alpha1", "kind": "Subscription", "metadata": object{"namespace": "ns", "name": "op", "uid": "op-1"}, "spec": object{"installPlanApproval": "Manual", "startingCSV": "one", "source": "vendor", "sourceNamespace": "catalogs"}, "status": object{"installPlanRef": object{"name": "ip", "uid": "id"}}}
	target, err := resolveApproval(a, v, []object{sub})
	if err != nil {
		t.Fatal(err)
	}
	csv := object{"kind": "ClusterServiceVersion", "name": "one", "sourceName": "vendor", "sourceNamespace": "catalogs"}
	ip := object{"apiVersion": "operators.coreos.com/v1alpha1", "kind": "InstallPlan", "metadata": object{"namespace": "ns", "name": "ip", "uid": "id", "resourceVersion": "15"}, "spec": object{"approval": "Manual", "approved": false, "generation": 1, "clusterServiceVersionNames": []string{"one", "other"}}, "status": object{"phase": "RequiresApproval", "plan": []object{{"resource": csv}}}}
	for _, o := range []object{sub, ip} {
		client.objects[keyOf(resource(o))] = o
	}
	if err := c.subscription(t.Context(), target, true); err == nil {
		t.Fatal("unexpected dependency")
	}
	ip["spec"].(object)["clusterServiceVersionNames"] = []string{"one"}
	targets := []approvalTarget{target}
	status := ip["status"].(object)
	proof := status["plan"]
	delete(status, "plan")
	if err := c.subscription(t.Context(), target, true); !errors.Is(err, approvalMismatch) || client.writes != 0 {
		t.Fatal("missing CSV source", err)
	}
	status["plan"] = proof
	for _, key := range []string{"sourceName", "sourceNamespace", "name"} {
		original := csv[key]
		csv[key] = "other"
		if err := c.subscription(t.Context(), target, true); !errors.Is(err, approvalMismatch) || client.writes != 0 {
			t.Fatal("unexpected CSV source", key, err)
		}
		csv[key] = original
	}
	if ok, err := c.installed(t.Context(), targets); ok || err != nil || client.writes != 0 {
		t.Fatal("inspection approved", err)
	}
	if err := c.subscription(t.Context(), target, true); !errors.Is(err, engine.AwaitingInput) {
		t.Fatal(err)
	}
	ip["spec"].(object)["approved"] = true
	if ok, err := c.installed(t.Context(), targets); ok || err != nil || client.writes != 1 {
		t.Fatal("premature success", err)
	}
	sub["status"].(object)["installedCSV"] = "one"
	if ok, err := c.installed(t.Context(), targets); !ok || err != nil || client.writes != 1 {
		t.Fatal("installation", err)
	}
	delete(sub["status"].(object), "installedCSV")
	ip["spec"].(object)["approved"] = false
	if note, err := c.operatorDifference(t.Context(), "east", sub); err != nil || !strings.Contains(note, "Approval pending for InstallPlan ip") || client.writes != 1 {
		t.Fatal("approval diagnostic", note, err)
	}
	metadata(ip)["uid"] = "changed"
	if _, err := c.operatorDifference(t.Context(), "east", sub); err == nil {
		t.Fatal("reported unverified InstallPlan")
	}
	metadata(ip)["uid"] = "id"
	ip["spec"].(object)["generation"] = 2
	if err := c.subscription(t.Context(), target, true); err == nil || client.writes != 1 {
		t.Fatal("later plan")
	}
}
func TestExistingGuestNamespace(t *testing.T) {
	h := &virtHost{owner: "ctx", name: "host", provider: &api.MachineProviderSpec{KubeVirt: &api.KubeVirtProvider{Namespace: "guests", NamespaceSource: "existing", NamespaceLabels: map[string]string{"tier": "demo"}}}}
	store := &testCluster{objects: map[string]object{}}
	c := cluster{store, "a"}
	if _, err := h.grants(t.Context(), c, true); err == nil || len(store.objects) != 0 {
		t.Fatal("missing namespace was created")
	}
	namespace := h.grantObjects()[0]
	if metadata(namespace)["annotations"] != nil {
		t.Fatal("controller claimed existing namespace")
	}
	metadata(namespace)["uid"] = "git-managed"
	labels := object{"tier": "wrong", "extra": "value"}
	metadata(namespace)["labels"] = labels
	store.objects[keyOf(resource(namespace))] = namespace
	if _, err := h.grants(t.Context(), c, true); err == nil || len(store.objects) != 1 {
		t.Fatal("grants issued on label mismatch")
	}
	labels["tier"] = "demo"
	receipts, err := h.grants(t.Context(), c, true)
	if err != nil || len(receipts) != 4 || receipts[0].UID != "git-managed" {
		t.Fatal(receipts, err)
	}
}

func TestManagedVirtScope(t *testing.T) {
	h := &virtHost{owner: "ctx", name: "host", provider: &api.MachineProviderSpec{KubeVirt: &api.KubeVirtProvider{Namespace: "guests", NamespaceLabels: map[string]string{"tier": "demo"}}}}
	c := cluster{&testCluster{objects: map[string]object{}}, "a"}
	receipts, err := h.grants(t.Context(), c, true)
	if err != nil || len(receipts) != 4 {
		t.Fatal(receipts, err)
	}
	for _, x := range h.grantObjects() {
		if strings.HasPrefix(textField(x, "kind"), "Cluster") || textField(x, "kind") != "Namespace" && textField(x, "metadata.namespace") != "guests" {
			t.Fatal("broad grant")
		}
	}
	config, err := delegatedConfiguration([]byte(`{"users":[{"name":"admin","user":{"client-key-data":"never-lend"}}]}`), []byte("temporary"))
	if err != nil || bytes.Contains(config, []byte("never-lend")) || !bytes.Contains(config, []byte("temporary")) {
		t.Fatal("admin material escaped")
	}
}

func TestResumeResourceSet(t *testing.T) {
	ctx := t.Context()
	c := &testCluster{objects: map[string]object{}}
	saved := map[string]string{}
	set := resources{identity: "pair", c: cluster{c, "cluster"}, saved: func(k string) (string, error) { return saved[k], nil }, remember: func(k, id string) error { saved[k] = id; return nil }}
	for _, name := range []string{"one", "two"} {
		set.objects = append(set.objects, object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": object{"namespace": "ns", "name": name}, "data": object{"name": name}})
	}
	r := engine.Record{Creator: "initial", Request: "request", Outcome: "unknown", Attempt: 1}
	first := set
	first.objects = set.objects[:1]
	if err := first.apply(ctx, r); err != nil {
		t.Fatal(err)
	}
	if o, err := set.inspect(ctx, r); err != nil || o.State != "partial" || !o.RetrySafe || !o.Stopped {
		t.Fatal("cannot resume", o, err)
	}
	r.Attempt++
	key := keyOf(resource(set.objects[0]))
	item := c.objects[key]
	item["data"] = object{"name": "foreign"}
	if o, err := set.inspect(ctx, r); err != nil || o.RetrySafe {
		t.Fatal("drift accepted", o, err)
	}
	if err := set.apply(ctx, r); err == nil || c.writes != 1 {
		t.Fatal("overwrote existing drift")
	}
	delete(c.objects, key)
	if _, err := set.inspect(ctx, r); err == nil {
		t.Fatal("ignored loss of witnessed resource")
	}
	item["data"] = object{"name": "one"}
	c.objects[key] = item
	if err := set.apply(ctx, r); err != nil || c.writes != 2 {
		t.Fatal("repeated first create", err)
	}
	o, err := set.inspect(ctx, r)
	if err != nil || !o.Verified || len(o.Receipts) != 2 {
		t.Fatal(o, err)
	}
	r.Receipts = o.Receipts
	saved[key] = "another"
	if _, err := set.inspect(ctx, r); err == nil {
		t.Fatal("conflicting receipts accepted")
	}
}

func TestSecretPlacementRecovery(t *testing.T) {
	ctx := t.Context()
	c := &testCluster{objects: map[string]object{}}
	desired := marked("Secret", "reader", "test", "owner")
	desired["apiVersion"] = "v1"
	desired["data"] = map[string][]byte{"value": []byte("synthetic")}
	key := keyOf(resource(desired))
	saved := ""
	set := resources{identity: "binding", c: cluster{c, "cluster"}, objects: []object{desired}, placements: map[string]string{key: "one"}, saved: func(string) (string, error) { return saved, nil }, remember: func(k, id string) error { saved = id; return nil }}
	r := engine.Record{Creator: "first", Outcome: "unknown"}
	if err := set.apply(ctx, r); err != nil {
		t.Fatal(err)
	}
	first, err := set.inspect(ctx, r)
	if err != nil || !first.Verified {
		t.Fatal(first, err)
	}
	r.Receipts, r.Identity, r.Outcome = first.Receipts, first.Identity, "done"
	saved = ""
	c.objects[key]["data"] = object{"value": "unrelated"}
	if o, err := set.inspect(ctx, r); err != nil || o.State != "foreign" {
		t.Fatal("unreviewed drift", o, err)
	}
	if err = set.apply(ctx, r); err == nil {
		t.Fatal("overwrote same-version Secret")
	}
	set.placements[key] = "two"
	if o, err := set.inspect(ctx, r); err != nil || !o.LiveDrift {
		t.Fatal("missing version change", o, err)
	}
	metadata(c.objects[key])["uid"] = "replacement"
	if err = set.apply(ctx, r); err == nil {
		t.Fatal("overwrote replacement")
	}
	delete(c.objects, key)
	if o, err := set.inspect(ctx, r); err != nil || !o.LiveDrift {
		t.Fatal("lost placement", o, err)
	}
	r.Outcome = "unknown"
	if err = set.apply(ctx, r); err != nil {
		t.Fatal(err)
	}
	metadata(c.objects[key])["uid"] = "new"
	saved = "new"
	if o, err := set.inspect(ctx, r); err != nil || !o.Verified || o.Receipts[0].UID != "new" || o.Receipts[1].UID != "two" {
		t.Fatal("new receipt", o, err)
	}
}
