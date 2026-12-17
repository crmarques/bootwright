package providers

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/crmarques/bootwright/addons/acm"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

const (
	approvalMismatch = diagnostics.ErrApprovalMismatch
	olmVersion       = "operators.coreos.com/v1alpha1"
)

// Resolve once from the effective folder. A live Subscription must never
// choose its own approval criteria, even when it was created by an operator.
type approvalTarget struct {
	delegated             bool
	upgrade               *engineUpgrade
	subscription, catalog api.ResourceCheck
	image, csv, channel   string
}

func resolveApproval(a api.Approval, values map[string]string, objects []object) (approvalTarget, error) {
	e := a.Expect
	t := approvalTarget{
		subscription: api.ResourceCheck{APIVersion: olmVersion, Kind: "Subscription", Name: a.Subscription, Namespace: a.Namespace},
		csv:          values[e.StartingCSV],
	}
	spec := subscriptionSpec(t.subscription, objects)
	t.catalog = api.ResourceCheck{APIVersion: t.subscription.APIVersion, Kind: "CatalogSource", Name: textField(spec, "source"), Namespace: textField(spec, "sourceNamespace")}
	t.channel = textField(spec, "channel")
	if t.csv == "" || t.catalog.Name == "" || t.catalog.Namespace == "" || !t.matchesSubscription(spec) {
		return t, approvalMismatch
	}
	if e.Channel != "" && (t.channel == "" || t.channel != values[e.Channel]) {
		return t, approvalMismatch
	}
	if e.CatalogImage != "" {
		t.image = values[e.CatalogImage]
		if !api.ValidCatalogImage(t.image) {
			return t, approvalMismatch
		}
	} else if t.catalog.Name != values[e.CatalogSource] {
		return t, approvalMismatch
	}
	supplied := false
	for _, o := range objects {
		if resource(o) != t.catalog {
			continue
		}
		if supplied || !t.matchesCatalog(o) {
			return t, approvalMismatch
		}
		supplied = true
	}
	if supplied != (t.image != "") {
		return t, approvalMismatch
	}
	return t, nil
}

// A direct Subscription and an operator request for the same target are ambiguous.
func subscriptionSpec(target api.ResourceCheck, objects []object) object {
	var spec object
	found := false
	for _, o := range objects {
		r := resource(o)
		annotations, _ := metadata(o)["annotations"].(object)
		candidate, match := acm.EngineSubscription(r, target, annotations)
		if r == target {
			candidate, _ = o["spec"].(object)
			match = true
		}
		if !match {
			continue
		}
		if found {
			return nil
		}
		spec, found = candidate, true
	}
	return spec
}

func (t approvalTarget) matchesSubscription(spec object) bool {
	return textField(spec, "installPlanApproval") == "Manual" && textField(spec, "startingCSV") == t.csv &&
		textField(spec, "source") == t.catalog.Name && textField(spec, "sourceNamespace") == t.catalog.Namespace &&
		(t.channel == "" || textField(spec, "channel") == t.channel)
}

func (t approvalTarget) matchesCatalog(o object) bool {
	return t.image != "" && textField(o, "spec.sourceType") == "grpc" && textField(o, "spec.address") == "" && textField(o, "spec.image") == t.image
}

// OLM records the source that resolved each resource in status.plan.
// The optional spec.source alone cannot prove which catalog supplied the CSV.
func (t approvalTarget) matchesPlan(p object) bool {
	if name := textField(p, "spec.source"); name != "" && name != t.catalog.Name {
		return false
	}
	if ns := textField(p, "spec.sourceNamespace"); ns != "" && ns != t.catalog.Namespace {
		return false
	}
	steps, _ := pathValue(p, "status.plan").([]any)
	found := false
	for _, step := range steps {
		r, _ := pathValue(step, "resource").(object)
		if textField(r, "kind") != "ClusterServiceVersion" {
			continue
		}
		if found || textField(r, "name") != t.csv || textField(r, "sourceName") != t.catalog.Name || textField(r, "sourceNamespace") != t.catalog.Namespace {
			return false
		}
		found = true
	}
	return found
}

// A successful observation requires the selected CSV, or one its
// Subscription's replacement chain reached, to be installed. After a transfer
// Git owns the Subscription, so a Succeeded installed CSV suffices.
// Only the execution loop may approve a pending initial InstallPlan.
func (c cluster) installed(ctx context.Context, targets []approvalTarget) (bool, error) {
	ok, _, err := c.installedNotes(ctx, targets)
	return ok, err
}

func (c cluster) installedNotes(ctx context.Context, targets []approvalTarget) (bool, []string, error) {
	var notes []string
	for _, a := range targets {
		note, err := c.subscriptionNote(ctx, a, false)
		if err != nil {
			if errors.Is(err, engine.AwaitingInput) {
				return false, nil, nil
			}
			return false, nil, err
		}
		if note != "" {
			notes = append(notes, note)
		}
	}
	return true, notes, nil
}

func (c cluster) subscription(ctx context.Context, t approvalTarget, write bool) error {
	_, err := c.subscriptionNote(ctx, t, write)
	return err
}

func (c cluster) subscriptionNote(ctx context.Context, t approvalTarget, write bool) (string, error) {
	ref := t.subscription
	sub, err := c.get(ctx, ref)
	engine.ReportCheck(ctx, engine.Subscription, err == nil && sub != nil)
	if err != nil {
		return "", err
	}
	if sub == nil {
		return "", engine.AwaitingInput
	}
	spec, _ := sub["spec"].(object)
	if !t.matchesSubscription(spec) {
		return "", approvalMismatch
	}
	if t.image != "" {
		cat, err := c.get(ctx, t.catalog)
		if err != nil {
			return "", err
		}
		if !t.matchesCatalog(cat) {
			return "", approvalMismatch
		}
	}
	installed := textField(sub, "status.installedCSV")
	if installed != "" {
		if installed == t.csv {
			return "", nil
		}
		if t.delegated && !write {
			csvRef := ref
			csvRef.Kind = "ClusterServiceVersion"
			csvRef.Name = installed
			csv, err := c.get(ctx, csvRef)
			if err != nil || textField(csv, "status.phase") != "Succeeded" {
				return "", approvalMismatch
			}
			return "", nil
		}
		if t.upgrade == nil || t.upgrade.FromCSV != installed {
			chain, err := c.replacementChain(ctx, t, sub, installed)
			if err != nil {
				return "", err
			}
			return chainNote(t, chain), nil
		}
	}
	ref.Kind = "InstallPlan"
	ref.Name = textField(sub, "status.installPlanRef.name")
	if ref.Name == "" {
		return "", engine.AwaitingInput
	}
	p, err := c.get(ctx, ref)
	if err != nil {
		return "", err
	}
	names, _ := pathValue(p, "spec.clusterServiceVersionNames").([]any)
	version := textField(p, "metadata.resourceVersion")
	if uid(p) == "" || uid(p) != textField(sub, "status.installPlanRef.uid") || version == "" {
		return "", approvalMismatch
	}
	if textField(p, "spec.approval") != "Manual" || t.delegated {
		return "", approvalMismatch
	}
	if installed != "" {
		if !t.upgrade.matches(sub, p, t.csv) {
			return "", approvalMismatch
		}
	} else if pathValue(p, "spec.generation") != float64(1) {
		return "", approvalMismatch
	}
	if len(names) != 1 || names[0] != t.csv || !t.matchesPlan(p) {
		return "", approvalMismatch
	}
	if pathValue(p, "spec.approved") == true {
		return "", engine.AwaitingInput
	}
	if textField(p, "status.phase") != "RequiresApproval" || pathValue(p, "spec.approved") != false {
		return "", approvalMismatch
	}
	if !write {
		return "", engine.AwaitingInput
	}
	patch, _ := json.Marshal([]object{
		{"op": "test", "path": "/metadata/uid", "value": uid(p)},
		{"op": "test", "path": "/metadata/resourceVersion", "value": version},
		{"op": "test", "path": "/spec/approved", "value": false},
		{"op": "replace", "path": "/spec/approved", "value": true},
	})
	_, err = c.Command(ctx, nil, "patch", "installplan.operators.coreos.com", ref.Name, "--namespace="+ref.Namespace, "--type=json", "--patch="+string(patch))
	if err != nil {
		return "", err
	}
	return "", engine.AwaitingInput
}
