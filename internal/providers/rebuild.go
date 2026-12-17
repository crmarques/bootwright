package providers

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Review is supplied by a separate authority. Its expiry can be renewed,
// but the operation always pins the exact set of reviewed artifacts and hops.
type releaseReview struct {
	Context            string         `json:"context"`
	Blueprint          string         `json:"blueprint"`
	Repository         string         `json:"repository"`
	Commit             string         `json:"commit"`
	Cluster            string         `json:"cluster"`
	Method             string         `json:"method"`
	Checked            time.Time      `json:"checked"`
	Expires            time.Time      `json:"expires"`
	Available          bool           `json:"available"`
	SignaturesVerified bool           `json:"signaturesVerified"`
	Supported          bool           `json:"supported"`
	Connected          bool           `json:"connected"`
	Build              engine.Rebuild `json:"build"`
}

func (r releaseReview) matches(now time.Time, owner string, op *engine.Operation, t engine.ReleaseTarget) bool {
	return owner != "" && r.Context == owner && r.Blueprint == op.Commit && op.Commit != "" && r.Cluster == t.Cluster && r.Repository == t.Repository && r.Commit == t.Commit && r.Commit != "" && r.Method == op.ReleaseRebuild[t.Cluster] && r.Available && r.SignaturesVerified && r.Supported && (r.Method == "direct" || r.Connected) && !r.Checked.IsZero() && !now.Before(r.Checked) && now.Before(r.Expires)
}
func (p *runtime) reviewed(t engine.ReleaseTarget) (engine.Rebuild, error) {
	var r releaseReview
	file := filepath.Join("/etc/bootwright/releases", p.active.ID, t.Cluster+"."+p.op.ReleaseRebuild[t.Cluster]+".json")
	if protectedDocument(file, &r) != nil || !r.matches(time.Now(), p.active.ID, p.op, t) {
		return engine.Rebuild{}, fmt.Errorf("compatibility.source-unknown: %s requires current release evidence for %s to %s at %s", t.Cluster, t.Input, t.Version, file)
	}
	return r.Build, nil
}

func validateBuild(t engine.ReleaseTarget, version string, artifacts map[string]string, route api.ReleasePathSpec, build engine.Rebuild) error {
	if build.Version != version || !releaseImage.MatchString(build.Image) || !maps.Equal(artifacts, build.Artifacts) || len(build.Steps) != len(route.Steps) {
		return fmt.Errorf("compatibility.source-unknown: %s lacks reviewed installer or release evidence for %s to %s", t.Cluster, t.Input, t.Version)
	}
	image := build.Image
	for i, s := range route.Steps {
		h := build.Steps[i]
		if h.From != s.From || h.To != s.To || h.Channel != s.Channel || !releaseImage.MatchString(h.Image) || s.Image != "" && s.Image != h.Image || h.Image == image {
			return diagnostics.ErrReleaseNotAccepted.Detailf("%s %s to %s", t.Cluster, s.From, s.To)
		}
		image = h.Image
	}
	if t.Image != "" && t.Image != image {
		return diagnostics.ErrReleaseNotAccepted.Detailf("%s %s image differs from Git", t.Cluster, t.Version)
	}
	return nil
}

// PinRebuilds checks the entire selected set before any provider can act.
// Acknowledgement on a running cluster carries no permission to modify it.
func PinRebuilds(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State, continuing bool) error {
	rt := newRuntime(active, b, op)
	for _, t := range op.ReleaseTargets {
		id := "OpenShiftCluster/" + t.Cluster
		rec := state.Records[id]
		if t.Version == t.Input || rec.Outcome == "done" {
			continue
		}
		if op.ReleaseRebuild[t.Cluster] != "direct" && op.ReleaseRebuild[t.Cluster] != "replay" {
			return invalidTarget
		}
		var route api.ReleasePathSpec
		if op.ReleaseRebuild[t.Cluster] == "replay" {
			tree, err := rt.tree(ctx, t.Repository)
			if err != nil {
				return err
			}
			route, err = replayRoute(tree, t)
			if err != nil {
				return err
			}
		}
		docs, err := rt.documents(t.Cluster)
		if err != nil {
			return err
		}
		version := rt.installationVersion(t.Cluster, t.Input)
		installer, clients := openshiftArtifacts(version, docs.fips())
		names := []string{installer, clients}
		for _, step := range route.Steps {
			_, hop := openshiftArtifacts(step.To, docs.fips())
			names = append(names, hop)
		}
		artifacts := map[string]string{}
		for _, name := range names {
			a, err := store.VerifiedArtifact(name, "")
			if err != nil {
				return fmt.Errorf("compatibility.source-unknown: %s requires %s for %s to %s", t.Cluster, name, t.Input, t.Version)
			}
			artifacts[name] = a.Digest
		}
		build, err := rt.reviewed(t)
		if err != nil {
			return err
		}
		if err = validateBuild(t, version, artifacts, route, build); err != nil {
			return err
		}
		if continuing && !reflect.DeepEqual(op.Rebuilds[t.Cluster], build) || rec.Outcome != "" && (state.Last == nil || !reflect.DeepEqual(state.Last.Rebuilds[t.Cluster], build)) {
			return fmt.Errorf("versions.rebuild-way-conflict: %s", t.Cluster)
		}
		if op.Rebuilds == nil {
			op.Rebuilds = map[string]engine.Rebuild{}
		}
		op.Rebuilds[t.Cluster] = build
		for i, s := range op.Plan.Steps {
			if s.ID == id {
				op.Plan.Steps[i].Timeout = fmt.Sprintf("%dh", 6+4*len(route.Steps))
			}
		}
	}
	return nil
}

func (d clusterInstall) checkBuild() error {
	b, ok := d.op.Rebuilds[d.name]
	if !ok {
		return nil
	}
	current, err := d.reviewed(d.releaseTarget(d.name))
	if err != nil || !reflect.DeepEqual(b, current) {
		return installUnverified
	}
	for name, hash := range b.Artifacts {
		if _, err := d.store.VerifiedArtifact(name, hash); err != nil {
			return err
		}
	}
	return nil
}
