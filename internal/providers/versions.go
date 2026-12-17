package providers

import (
	"context"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/renderer"
	"github.com/crmarques/bootwright/internal/workspace"
)

var releaseNumber = regexp.MustCompile(`^4\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
var releaseImage = regexp.MustCompile(`^[a-z0-9][a-z0-9.:-]*/[a-z0-9._/-]+@sha256:[0-9a-f]{64}$`)
var invalidTarget = errors.New("compatibility.source-unknown: expected one rendered ClusterVersion/version with a channel and exact release")

func renderedTarget(objects []object) (engine.ReleaseTarget, error) {
	var target engine.ReleaseTarget
	for _, obj := range objects {
		if obj["kind"] != "ClusterVersion" {
			continue
		}
		spec, ok := obj["spec"].(object)
		desired, _ := spec["desiredUpdate"].(object)
		if len(obj) != 4 || textField(obj, "metadata.namespace") != "" || target.Version != "" || obj["apiVersion"] != "config.openshift.io/v1" || textField(obj, "metadata.name") != "version" || !ok || len(spec) != 2 || len(desired) == 0 {
			return target, invalidTarget
		}
		for k, v := range metadata(obj) {
			switch k {
			case "name":
			case "annotations":
				annotations, _ := v.(object)
				if len(annotations) != 1 || annotations["argocd.argoproj.io/sync-options"] != "Delete=false" {
					return target, invalidTarget
				}
			default:
				return target, invalidTarget
			}
		}
		for key := range desired {
			if key != "version" && key != "image" {
				return target, invalidTarget
			}
		}
		target.Version = textField(desired, "version")
		target.Channel = textField(spec, "channel")
		target.Image = textField(desired, "image")
		release := api.OpenShiftRelease{Version: target.Version, Channel: target.Channel}
		if !releaseNumber.MatchString(target.Version) || !release.ValidChannel() || len(desired) > 1 && !releaseImage.MatchString(target.Image) {
			return target, invalidTarget
		}
	}
	if target.Version == "" {
		return target, invalidTarget
	}
	return target, nil
}

// ReleaseTargets reads each selected cluster's release binding even on
// infrastructure-only scopes. Reading its layer never schedules publication.
func ReleaseTargets(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State) ([]engine.ReleaseTarget, error) {
	rt := newRuntime(active, b, op)
	rt.store = store
	var targets []engine.ReleaseTarget
	seen := map[string]bool{}
	layers := map[string]delivery.Layer{}
	for _, binding := range b.Bindings {
		run := b.Runs[binding.ID()]
		repo := binding.RepositoryRef
		if run.Binding.Addon.Name != "openshift-release" || repo == "" || rt.steps[run.Target.Identity()].ID == "" {
			continue
		}
		name := run.Target.Metadata.Name
		if seen[name] {
			return nil, invalidTarget
		}
		seen[name] = true
		layer, ok := layers[repo]
		if !ok {
			tree, err := rt.tree(ctx, repo)
			if err != nil {
				return nil, err
			}
			layer = delivery.IndexLayer(tree)
			layers[repo] = layer
		}
		index := slices.IndexFunc(run.Package.Flow, func(step api.Step) bool { return step.Name == "release" && step.K8s != nil })
		if index < 0 {
			return nil, invalidTarget
		}
		step := run.Package.Flow[index]
		d := packageStep{rt, step, binding, run}
		candidate, err := delivery.Prepare(b, binding, step)
		if err != nil {
			return nil, err
		}
		recorded := false
		for id, r := range state.Records {
			if strings.HasPrefix(id, binding.ID()+"/release") && r.Outcome != "" {
				recorded = true
			}
		}
		candidate, err = candidate.Resolve(layer, recorded)
		if err != nil {
			return nil, err
		}
		profile, err := d.profile(ctx, cluster{}, candidate.Renderer)
		if err != nil {
			return nil, err
		}
		docs, err := renderer.Render(ctx, candidate, profile)
		if err != nil {
			return nil, err
		}
		target, err := renderedTarget(docs)
		if err != nil {
			return nil, err
		}
		target.Input = run.Target.Spec.(*api.OpenShiftClusterSpec).Release.Version
		target.Cluster, target.Repository, target.Commit = name, repo, op.Commits[repo]
		targets = append(targets, target)
	}
	return targets, nil
}

func replayRoute(tree map[string][]byte, t engine.ReleaseTarget) (api.ReleasePathSpec, error) {
	var none api.ReleasePathSpec
	file := path.Join("openshift-release", "clusters", t.Cluster, "replay.yaml")
	docs, err := api.Decode(tree[file])
	if err != nil || len(docs) != 1 || docs[0].Kind != api.ReleasePath || docs[0].Metadata.Name != t.Cluster {
		return none, diagnostics.ErrReleaseNotAccepted.Detailf("%s", file)
	}
	route := *docs[0].Spec.(*api.ReleasePathSpec)
	if err := route.CheckEndpoints(t.Input, t.Version, t.Channel); err != nil {
		return none, diagnostics.ErrReleaseNotAccepted.Detailf("%s: %w", file, err)
	}
	for _, step := range route.Steps {
		if step.Image != "" && !releaseImage.MatchString(step.Image) || step.To == t.Version && t.Image != "" && step.Image != t.Image {
			return none, diagnostics.ErrReleaseNotAccepted.Detailf("%s to %s", step.From, step.To)
		}
	}
	return route, nil
}

func (p *runtime) releaseTarget(name string) engine.ReleaseTarget {
	if p.op != nil {
		for _, r := range p.op.ReleaseTargets {
			if r.Cluster == name {
				return r
			}
		}
	}
	return engine.ReleaseTarget{}
}
func (p *runtime) installationVersion(name, baseline string) string {
	if p.op != nil && p.op.ReleaseRebuild[name] == "direct" {
		t := p.releaseTarget(name)
		if t.Version != "" && t.Input == baseline {
			return t.Version
		}
	}
	return baseline
}
func (d clusterInstall) version() string {
	return d.installationVersion(d.name, d.spec.Release.Version)
}

// A running cluster's release is independent of its installation baseline.
// Record a Git-driven change only after verifying native completion and
// every stable cluster and node identity. Never write to the updater here.
func (d clusterInstall) releaseObservation(version object, r engine.Record, replayed bool) (string, bool, error) {
	actual := textField(version, "status.history[0].version")
	image := textField(version, "status.history[0].image")
	t := d.releaseTarget(d.name)
	if r.Identity == "" {
		build := d.op.Rebuilds[d.name]
		expected, payload := d.version(), build.Image
		if replayed {
			if len(build.Steps) == 0 || textField(version, "spec.channel") != t.Channel || textField(version, "spec.desiredUpdate.version") != t.Version || pathValue(version, "status.history[0].verified") != true || !condition(version, "Progressing", "False", "") {
				return "", false, installUnverified
			}
			expected, payload = t.Version, build.Steps[len(build.Steps)-1].Image
			if textField(version, "spec.desiredUpdate.image") != payload || pathValue(version, "spec.desiredUpdate.force") == true {
				return "", false, installUnverified
			}
		}
		if actual != expected || payload != "" && payload != image || actual == t.Version && t.Image != "" && t.Image != image {
			return "", false, installUnverified
		}
		return actual, false, nil
	}
	for _, receipt := range r.Receipts {
		if receipt.Kind != "OpenShiftRelease" || receipt.Basis != r.Identity {
			continue
		}
		if receipt.Name == actual {
			if receipt.UID != image || t.Version == actual && t.Image != "" && t.Image != image {
				return "", false, installUnverified
			}
			return actual, false, nil
		}
		if actual != "" && t.Version == actual && t.Commit != "" && (t.Image == "" || t.Image == image) && textField(version, "spec.channel") == t.Channel && textField(version, "spec.desiredUpdate.version") == actual && pathValue(version, "status.history[0].verified") == true && !condition(version, "Degraded", "True", "") {
			return actual, true, nil
		}
	}
	return "", false, installUnverified
}

// The installer creates this singleton. Permit the release Application to
// take its two fields only after the cluster has reached the requested build.
func releaseHandoff(rec engine.Record, id string, got, want object, before bool) bool {
	t, err := renderedTarget([]object{want})
	if err != nil || rec.Outcome != "done" || id == "" || rec.Identity != id || textField(got, "spec.clusterID") != id || uid(got) == "" || textField(got, "status.history[0].state") != "Completed" || textField(got, "status.history[0].version") != t.Version || !condition(got, "Available", "True", "") || pathValue(got, "spec.desiredUpdate.force") == true {
		return false
	}
	image := textField(got, "status.history[0].image")
	if image == "" || t.Image != "" && image != t.Image {
		return false
	}
	if before {
		annotations, _ := metadata(got)["annotations"].(object)
		labels, _ := metadata(got)["labels"].(object)
		if annotations["argocd.argoproj.io/tracking-id"] != nil || labels["app.kubernetes.io/instance"] != nil {
			return false
		}
		if v := textField(got, "spec.desiredUpdate.version"); v != "" && v != t.Version {
			return false
		}
		if active := textField(got, "spec.desiredUpdate.image"); active != "" && active != image {
			return false
		}
	}
	return slices.Contains(rec.Receipts, engine.Receipt{Kind: "ClusterVersion", Name: "version", UID: uid(got), Basis: id}) && slices.Contains(rec.Receipts, engine.Receipt{Kind: "OpenShiftRelease", Name: t.Version, UID: image, Basis: id})
}
