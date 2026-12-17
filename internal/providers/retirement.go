package providers

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

var retirementBlocked = errors.New("destroy.in-use: verify exclusive inventory, consumers and receiving access")

type reviewedResource struct {
	UID     string `json:"uid"`
	Version string `json:"resourceVersion"`
}
type retirementReview struct {
	Withdrawal       string                      `json:"withdrawal"`
	WritersHeld      bool                        `json:"writersHeld"`
	CascadeApproved  bool                        `json:"cascadeApproved"`
	RevokeAccess     bool                        `json:"revokeAccess"`
	Context          string                      `json:"context"`
	Step             string                      `json:"step"`
	Request          string                      `json:"request"`
	ClusterID        string                      `json:"clusterID"`
	Disposition      string                      `json:"disposition"`
	Checked          time.Time                   `json:"checked"`
	Expires          time.Time                   `json:"expires"`
	Receiver         string                      `json:"receiver"`
	AccessVerified   bool                        `json:"accessVerified"`
	Exclusive        bool                        `json:"exclusive"`
	ConsumersStopped bool                        `json:"consumersStopped"`
	Resources        map[string]reviewedResource `json:"resources"`
}
type directRetirement struct {
	owner string
	// The run's own undo reverts and deletes these resources (PACKAGES-56).
	reverted bool
	review   func() (retirementReview, error)
	access   func(context.Context) (cluster, error)
}

func revertedStep(b *blueprint.Admission, r engine.Record) bool {
	run, ok := b.Runs[r.Recipe.Binding.ID()]
	if !ok || b.Packages[run.Binding.Addon].Digest != r.Recipe.PackageDigest {
		return false
	}
	for _, f := range run.Package.Flow {
		if f.Ansible != nil && f.Ansible.Reverts != "" && f.Ansible.Reverts == r.Recipe.FlowStep {
			return true
		}
	}
	return false
}

// BindingRetirement pins independent evidence for the entire review and execution.
// Reopen the protected file and check the cluster generation on every observation.
func BindingRetirement(store workspace.Store, active workspace.Context, b *blueprint.Admission, rec engine.Record, s plan.Step, local runner.LocalRunner) (engine.Remover, string, error) {
	name, ok := strings.CutPrefix(s.Target, "OpenShiftCluster/")
	if !ok || s.Binding == nil || name != s.Binding.TargetName || rec.Recipe == nil || rec.Action != rec.Recipe.Action || rec.Recipe.Binding == nil || rec.Recipe.Binding.ID() != s.Binding.ID() {
		return nil, "", errors.New("destroy.in-use: verified withdrawal or vendor inverse required")
	}
	var proof retirementReview
	admitted, err := protected.AddonRetirements.Admit(protected.AddonRetirements.Path(active.ID, digest(s.ID)), active.ID, time.Now(), &proof, nil)
	if err != nil {
		return nil, "", retirementBlocked
	}
	graph, err := plan.Build(b, nil, false)
	if err != nil {
		return nil, "", err
	}
	rt := newRuntime(active, b, &engine.Operation{SecretVersions: rec.Pins, Commits: rec.Sources, Plan: graph})
	rt.store = store
	guard := directRetirement{owner: active.ID, reverted: revertedStep(b, rec), access: func(ctx context.Context) (cluster, error) { return rt.access(ctx, name) }, review: func() (retirementReview, error) {
		if admitted.Recheck() != nil {
			return retirementReview{}, retirementBlocked
		}
		return proof, nil
	}}
	switch rec.Action {
	case "direct", "k8s", "placeSecrets":
		return guard, proof.Receiver, nil
	case "ansible":
		d, err := rt.packageStep(*rec.Recipe)
		run, ok := local.(packageRunner)
		if err != nil || !ok || d.step.Ansible == nil || d.step.Ansible.Undo == "" {
			return nil, "", retirementBlocked
		}
		play := &playStep{packageStep: d, runner: run}
		if api.RoleOf(d.run.Binding.Addon.Name) == api.RoleExternalCephExport {
			return exportRetirement{guard, play}, proof.Receiver, nil
		}
		if d.step.Ansible.Reverts == "" {
			return nil, "", retirementBlocked
		}
		return packageUndo{guard, play}, proof.Receiver, nil
	case "reconcile":
		w, err := rt.withdrawal(guard, rec, proof)
		return w, proof.Receiver, err
	}
	return nil, "", retirementBlocked
}

var resourceSegment = regexp.MustCompile("^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$")

func recordedResource(key string) (api.ResourceCheck, error) {
	parts := strings.Split(key, "/")
	if len(parts) != 4 && len(parts) != 5 {
		return api.ResourceCheck{}, retirementBlocked
	}
	n := len(parts)
	ref := api.ResourceCheck{APIVersion: strings.Join(parts[:n-3], "/"), Kind: parts[n-3], Namespace: parts[n-2], Name: parts[n-1]}
	if ref.Kind == "" || !resourceSegment.MatchString(ref.Name) || ref.Namespace != "" && !resourceSegment.MatchString(ref.Namespace) {
		return ref, retirementBlocked
	}
	return ref, nil
}
func directPath(ref api.ResourceCheck, o object) (string, error) {
	if ref.Namespace == "" || ref.APIVersion != "v1" || ref.Kind != "ConfigMap" && ref.Kind != "Secret" || ref.Kind == "Secret" && o["type"] != "Opaque" {
		return "", retirementBlocked
	}
	return "/api/v1/namespaces/" + ref.Namespace + "/" + strings.ToLower(ref.Kind) + "s/" + ref.Name, nil
}
func unmanaged(o object) bool {
	m := metadata(o)
	if m["ownerReferences"] != nil || m["finalizers"] != nil {
		return false
	}
	for _, field := range []string{"annotations", "labels"} {
		tags, _ := m[field].(object)
		for key := range tags {
			if strings.HasPrefix(key, "argocd.argoproj.io/") || key == "app.kubernetes.io/managed-by" || key == "app.kubernetes.io/instance" {
				return false
			}
		}
	}
	return true
}

func (d directRetirement) inspect(ctx context.Context, s plan.Step, r engine.Record, write bool) (engine.Observation, error) {
	var o engine.Observation
	c, err := d.access(ctx)
	if err != nil {
		return o, err
	}
	p, err := d.review()
	now := time.Now()
	if err != nil || !p.validFor(now, d.owner, c.id, s, r) || len(p.Resources) == 0 {
		return o, retirementBlocked
	}
	if write && (s.Action != "remove" || r.Outcome != "retiring") {
		return o, retirementBlocked
	}
	seen := map[string]bool{}
	type deletion struct {
		path string
		pre  reviewedResource
	}
	var pending []deletion
	for _, rc := range r.Receipts {
		if rc.Kind == "PlacementVersion" && rc.Basis == c.id && p.Resources[rc.Name].UID != "" {
			continue
		}
		pre := p.Resources[rc.Name]
		if rc.Kind != "Kubernetes" || seen[rc.Name] || rc.Basis != c.id || pre.UID == "" || pre.UID != rc.UID || pre.Version == "" {
			return o, retirementBlocked
		}
		seen[rc.Name] = true
		ref, err := recordedResource(rc.Name)
		if err != nil {
			return o, err
		}
		live, err := c.get(ctx, ref)
		if err != nil {
			return o, err
		}
		if live == nil && s.Action == "remove" && r.Outcome == "retiring" {
			continue
		}
		if uid(live) != pre.UID || textField(live, "metadata.resourceVersion") != pre.Version || !unmanaged(live) {
			return o, retirementBlocked
		}
		if s.Action == "remove" && !d.reverted {
			path, err := directPath(ref, live)
			if err != nil {
				return o, err
			}
			pending = append(pending, deletion{path, pre})
		}
	}
	if len(seen) != len(p.Resources) {
		return o, retirementBlocked
	}
	if len(pending) == 0 && s.Action == "remove" {
		return engine.Observation{State: "absent", Stopped: true}, nil
	}
	if write {
		for _, item := range pending {
			if _, err := d.review(); err != nil {
				return o, retirementBlocked
			}
			data, err := json.Marshal(object{"apiVersion": "v1", "kind": "DeleteOptions", "propagationPolicy": "Orphan", "preconditions": item.pre})
			if err != nil {
				return o, err
			}
			if _, err = c.Command(ctx, data, "delete", "--raw", item.path, "-f", "-"); err != nil {
				return o, err
			}
		}
	}
	return engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: digest(p)}, nil
}
func (d directRetirement) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	return d.inspect(ctx, s, r, false)
}
func (d directRetirement) Act(context.Context, plan.Step, engine.Record) error {
	return retirementBlocked
}
func (d directRetirement) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	_, err := d.inspect(ctx, s, r, true)
	return err
}
