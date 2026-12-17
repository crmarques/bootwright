package providers

import (
	"context"
	"errors"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Keep evidence dimensions independent. An absent observation is never a pass.
type Readiness struct {
	Candidate string `json:"candidate"`
	Live      string `json:"live"`
	Recovery  string `json:"recovery"`
}
type RouteEvidence struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}
type ReleaseReadiness struct {
	Target       engine.ReleaseTarget `json:"target"`
	Installed    string               `json:"installed,omitempty"`
	LastObserved time.Time            `json:"lastObserved,omitzero"`
	Transition   string               `json:"transition"`
	Direct       RouteEvidence        `json:"direct"`
	Replay       RouteEvidence        `json:"replay"`
}

func (p *runtime) assessRoute(ctx context.Context, t engine.ReleaseTarget, method string) RouteEvidence {
	if t.Version == t.Input {
		return RouteEvidence{State: "not-applicable"}
	}
	// Never alter an executable plan while comparing hypothetical installs.
	op := *p.op
	op.Plan = &plan.Plan{Steps: slices.Clone(p.op.Plan.Steps)}
	op.ReleaseTargets = []engine.ReleaseTarget{t}
	op.ReleaseRebuild = map[string]string{t.Cluster: method}
	op.Rebuilds = nil
	err := PinRebuilds(ctx, p.store, p.active, p.b, &op, &engine.State{}, false)
	if err == nil {
		return RouteEvidence{State: "pass"}
	}
	state := "unknown"
	if errors.Is(err, diagnostics.ErrReleaseNotAccepted) {
		state = "fail"
	}
	return RouteEvidence{state, err.Error()}
}

func (r *CopyReport) summarize() {
	r.Readiness = Readiness{Candidate: "pass", Live: "not-applicable", Recovery: "not-applicable"}
	if len(r.Installed) > 0 {
		r.Readiness.Live = "pass"
	}
	for _, f := range r.Failures {
		if f.Level == "plan" {
			r.Readiness.Live = "unknown"
			continue
		}
		if f.Reason == "verified renderer profile unavailable" && r.Readiness.Candidate != "fail" {
			r.Readiness.Candidate = "unknown"
		} else {
			r.Readiness.Candidate = "fail"
		}
	}
	for _, release := range r.Releases {
		if release.Transition == "unknown" && r.Readiness.Live == "pass" {
			r.Readiness.Live = "unknown"
		}
		if release.Transition == "fail" {
			r.Readiness.Live = "fail"
		}
		if release.Direct.State == "not-applicable" {
			continue
		}
		if release.Direct.State == "pass" || release.Replay.State == "pass" {
			if r.Readiness.Recovery == "not-applicable" {
				r.Readiness.Recovery = "pass"
			}
		} else if release.Direct.State == "fail" && release.Replay.State == "fail" {
			r.Readiness.Recovery = "fail"
		} else if r.Readiness.Recovery != "fail" {
			r.Readiness.Recovery = "unknown"
		}
	}
}

func transition(v object, t engine.ReleaseTarget) string {
	if condition(v, "Degraded", "True", "") || condition(v, "Progressing", "True", "") || pathValue(v, "spec.desiredUpdate.force") == true {
		return "fail"
	}
	from := textField(v, "status.history[0].version")
	if from == "" || textField(v, "status.history[0].state") != "Completed" {
		return "unknown"
	}
	if from == t.Version {
		if t.Image != "" && t.Image != textField(v, "status.history[0].image") {
			return "fail"
		}
		return "pass"
	}
	image := t.Image
	if image == "" {
		updates, _ := pathValue(v, "status.availableUpdates").([]any)
		for _, item := range updates {
			u, _ := item.(object)
			if textField(u, "version") == t.Version {
				image = textField(u, "image")
			}
		}
	}
	if !releaseImage.MatchString(image) || textField(v, "spec.channel") != t.Channel || !recommended(v, engine.ReleaseHop{From: from, To: t.Version, Image: image, Channel: t.Channel}) {
		return "fail"
	}
	return "pass"
}

// Only the previously enrolled route may open a live connection. The
// candidate supplies the proposed version, never the endpoint or credentials.
func (d publication) checkTransitions(ctx context.Context) error {
	expected := map[string]bool{}
	for _, binding := range d.b.Bindings {
		run := d.b.Runs[binding.ID()]
		if binding.RepositoryRef == d.name && api.RoleOf(run.Binding.Addon.Name) == api.RoleClusterRelease {
			expected[run.Target.Metadata.Name] = true
		}
	}
	for _, t := range d.op.ReleaseTargets {
		if t.Repository != d.name {
			continue
		}
		if !expected[t.Cluster] || t.Commit == "" || t.Commit != d.op.Commits[d.name] {
			return invalidTarget
		}
		delete(expected, t.Cluster)
		c, err := d.access(ctx, t.Cluster)
		if err != nil {
			return err
		}
		v, err := c.get(ctx, api.ResourceCheck{Kind: "ClusterVersion", Name: "version", APIVersion: "config.openshift.io/v1"})
		if err != nil || textField(v, "spec.clusterID") != c.id || transition(v, t) != "pass" {
			return rejectedRelease
		}
		if textField(v, "status.history[0].version") != t.Version && t.Version != t.Input {
			if d.assessRoute(ctx, t, "direct").State != "pass" && d.assessRoute(ctx, t, "replay").State != "pass" {
				return reviewRequired
			}
		}
	}
	if len(expected) != 0 {
		return invalidTarget
	}
	return nil
}
