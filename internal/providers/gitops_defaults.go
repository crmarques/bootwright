package providers

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

const gitOpsNS = "openshift-gitops"

var defaultObjects = []api.ResourceCheck{
	{APIVersion: "v1", Kind: "Namespace", Name: gitOpsNS},
	{APIVersion: "argoproj.io/v1beta1", Kind: "ArgoCD", Name: gitOpsNS, Namespace: gitOpsNS},
	{APIVersion: argoVersion, Kind: "AppProject", Name: "default", Namespace: gitOpsNS},
	{APIVersion: "v1", Kind: "ConfigMap", Name: "argocd-tls-certs-cm", Namespace: gitOpsNS},
}

// The capability, never the package name, selects the engine install
// checks, so a renamed or modified copy cannot skip them (ENGINE-44).
func (d *packageStep) providesEngine() bool {
	return d.run.Package != nil && d.run.Package.Provides("gitOpsEngine")
}

func (d directStep) gitOpsStep(name string) bool {
	return d.providesEngine() && d.step.Name == name
}

// Record absence before installing the operator. Its automatically
// created resources are never discovered by adopting a prior installation.
func (d directStep) beforeOperator(ctx context.Context, s plan.Step, r engine.Record, c cluster, write bool) error {
	key := s.ID + "/empty-namespace"
	version := digest([]string{c.id, d.runID(), r.Creator})
	saved, err := d.active.Outputs(key, version)
	if err != nil {
		return err
	}
	if string(saved["cluster"]) == c.id && r.Creator != "" {
		return nil
	}
	existing, err := c.get(ctx, defaultObjects[0])
	if err != nil {
		return err
	}
	if existing != nil || len(r.Receipts) != 0 || len(saved) != 0 {
		return diagnostics.ErrForeign
	}
	if !write {
		return nil
	}
	if r.Creator == "" {
		return grantRefused
	}
	return d.active.SaveOutputs(key, version, map[string][]byte{"cluster": []byte(c.id)})
}

func defaultManager(o object) bool {
	entries, _ := metadata(o)["managedFields"].([]any)
	for _, entry := range entries {
		field, _ := entry.(object)
		if field["operation"] != "Update" || field["subresource"] != nil {
			continue
		}
		switch field["manager"] {
		case "openshift-gitops-operator", "gitops-operator", "argocd-operator":
			return true
		case "argocd-server", "argocd-application-controller":
			if resource(o).Kind == "AppProject" {
				return true
			}
		}
	}
	return false
}

func (c cluster) operatorDefaults(ctx context.Context, values map[string]string, receipts []engine.Receipt) (map[string]string, error) {
	const operator = "openshift-gitops-operator"
	subRef := api.ResourceCheck{Kind: "Subscription", APIVersion: "operators.coreos.com/v1alpha1", Name: operator, Namespace: operator}
	sub, err := c.get(ctx, subRef)
	if err != nil {
		return nil, err
	}
	csv := values["startingCSV"]
	if csv == "" || textField(sub, "status.installedCSV") != csv || textField(sub, "spec.name") != operator || !slices.Contains(receipts, engine.Receipt{Kind: "Kubernetes", Name: keyOf(subRef), UID: uid(sub), Basis: c.id}) {
		return nil, grantRefused
	}
	installed, err := c.get(ctx, api.ResourceCheck{Kind: "ClusterServiceVersion", APIVersion: subRef.APIVersion, Name: csv, Namespace: operator})
	if err != nil {
		return nil, err
	}
	if textField(installed, "status.phase") != "Succeeded" {
		return nil, engine.AwaitingInput
	}
	ids := map[string]string{}
	for _, ref := range defaultObjects {
		live, err := c.getWithOptions(ctx, ref, "--show-managed-fields")
		if err != nil {
			return nil, err
		}
		if live == nil {
			return nil, engine.AwaitingInput
		}
		owner, id := controllerOf(live, "ArgoCD")
		owned := ref.Namespace == gitOpsNS && ref.Kind != "ArgoCD" && owner == gitOpsNS && id == ids[keyOf(defaultObjects[1])]
		owners, _ := metadata(live)["ownerReferences"].([]any)
		annotations, _ := metadata(live)["annotations"].(object)
		if annotations[ownerMark] != nil || annotations["argocd.argoproj.io/tracking-id"] != nil || (!owned && (len(owners) != 0 || !defaultManager(live))) {
			return nil, diagnostics.ErrForeign
		}
		ids[keyOf(ref)] = uid(live)
	}
	return ids, nil
}

func (d directStep) defaults(set resources) (map[string]string, error) {
	id := d.binding.ID() + "/operator"
	state, err := d.active.Records()
	if err != nil {
		return nil, err
	}
	rec := state.Records[id]
	if rec.Outcome != "done" || rec.Request != d.steps[id].Request || rec.Identity != set.c.id+"/"+d.runID()+"/operator" {
		return nil, engine.AwaitingInput
	}
	ids := map[string]string{}
	for _, ref := range defaultObjects {
		for _, receipt := range rec.Receipts {
			if receipt.Kind == "OperatorDefault" && receipt.Name == keyOf(ref) && receipt.Basis == set.c.id && receipt.UID != "" {
				ids[receipt.Name] = receipt.UID
			}
		}
	}
	if len(ids) != len(defaultObjects) {
		return nil, grantRefused
	}
	return ids, nil
}

func (set resources) witnessDefaults(ctx context.Context, o engine.Observation, prior engine.Record) (engine.Observation, error) {
	if !o.Verified {
		return o, nil
	}
	if prior.Identity != "" {
		for _, receipt := range prior.Receipts {
			if receipt.Kind == "OperatorDefault" {
				o.Receipts = append(o.Receipts, receipt)
			}
		}
		return o, nil
	}
	ids, err := set.c.operatorDefaults(ctx, set.values, o.Receipts)
	if errors.Is(err, engine.AwaitingInput) {
		o.State, o.Verified, o.Stopped, o.RetrySafe = "partial", false, true, true
		return o, nil
	}
	if err != nil {
		return o, err
	}
	for _, ref := range defaultObjects {
		key := keyOf(ref)
		o.Receipts = append(o.Receipts, engine.Receipt{Kind: "OperatorDefault", Name: key, UID: ids[key], Basis: set.c.id})
	}
	return o, nil
}

func (set resources) awaitDefaults(ctx context.Context, r engine.Record) error {
	for {
		o, err := set.inspect(ctx, r)
		if err != nil {
			return err
		}
		if !o.Verified {
			return grantRefused
		}
		o, err = set.witnessDefaults(ctx, o, r)
		if err != nil || o.Verified {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// The API can omit empty deny lists when it serializes an AppProject.
// An omitted list is equivalent only for the engine's closed default.
func resourceContent(current, desired object) bool {
	if resource(desired) != defaultObjects[2] {
		return sameContent(current, desired)
	}
	if !closedProject(current) {
		return false
	}
	fields, _ := current["spec"].(object)
	fields = maps.Clone(fields)
	if fields == nil {
		return false
	}
	for _, name := range []string{"sourceRepos", "destinations", "sourceNamespaces", "clusterResourceWhitelist"} {
		if fields[name] == nil {
			fields[name] = []any{}
		}
	}
	normalized := maps.Clone(current)
	normalized["spec"] = fields
	return sameContent(normalized, desired)
}

func closedProject(project object) bool {
	if pathValue(project, "spec") == nil {
		return false
	}
	for _, name := range []string{"sourceRepos", "destinations", "sourceNamespaces", "clusterResourceWhitelist", "roles", "namespaceResourceWhitelist"} {
		v := pathValue(project, "spec."+name)
		if v == nil {
			continue
		}
		if list, ok := v.([]any); !ok || len(list) > 0 {
			return false
		}
	}
	return true
}
