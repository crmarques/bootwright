package providers

import (
	"context"
	"errors"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/renderer"
	"github.com/crmarques/bootwright/internal/workspace"
)

type CopyReport struct {
	Readiness   Readiness                   `json:"readiness"`
	Releases    map[string]ReleaseReadiness `json:"releases,omitempty"`
	Renders     map[string]RenderEvidence   `json:"renders,omitempty"`
	Tools       map[string]engine.ToolPin   `json:"tools,omitempty"`
	Rendered    int                         `json:"rendered"`
	Failures    []Finding                   `json:"failures"`
	Installed   map[string]string           `json:"installed,omitempty"`
	Differences []string                    `json:"differences,omitempty"`
}

type Finding struct {
	Step   string `json:"step"`
	Level  string `json:"level"`
	Reason string `json:"reason"`
}

// CheckCopies never generates a credential or stages content. A candidate
// cannot cause a connection to a cluster named by an untrusted blueprint.
func CheckCopies(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, p *plan.Plan, commits map[string]string, live bool) (CopyReport, error) {
	report := CopyReport{Failures: []Finding{}}
	op := &engine.Operation{Plan: p, Commit: commits[api.Blueprint], Commits: commits}
	if live {
		if err := active.PinCredentials(op, false); err != nil {
			return report, err
		}
		report.Installed = map[string]string{}
	}
	rt := newRuntime(active, b, op)
	rt.store = store
	clusters := map[string]cluster{}
	state, err := active.Records()
	if err != nil {
		return report, err
	}
	op.ReleaseTargets, err = ReleaseTargets(ctx, store, active, b, op, state)
	if err != nil {
		return report, err
	}
	report.Releases = map[string]ReleaseReadiness{}
	for _, t := range op.ReleaseTargets {
		o, _ := rt.clusterObject(t.Cluster)
		rec := state.Records[o.Identity()]
		report.Releases[t.Cluster] = ReleaseReadiness{Target: t, Installed: verifiedRelease(rec), LastObserved: rec.ObservedAt, Transition: "unknown", Direct: rt.assessRoute(ctx, t, "direct"), Replay: rt.assessRoute(ctx, t, "replay")}
	}
	matching := func(id string) bool {
		r := state.Records[id]
		return live && r.Outcome == "done" && r.Identity != "" && r.Request != "" && r.Request == rt.steps[id].Request
	}
	fail := func(id, level, why string) { report.Failures = append(report.Failures, Finding{id, level, why}) }
	for _, o := range b.Objects {
		id := o.Identity()
		if rt.steps[id].ID == "" {
			continue
		}
		rec := state.Records[id]
		switch spec := o.Spec.(type) {
		case *api.OpenShiftClusterSpec:
			verified := false
			if matching(id) {
				name := o.Metadata.Name
				report.Installed[name] = "unknown"
				if c, err := rt.access(ctx, name); err == nil {
					clusters[name] = c
					version, err := c.get(ctx, api.ResourceCheck{APIVersion: "config.openshift.io/v1", Kind: "ClusterVersion", Name: "version"})
					if actual := textField(version, "status.history[0].version"); err == nil && actual != "" && textField(version, "status.history[0].state") == "Completed" {
						report.Installed[name] = actual
						if a, ok := report.Releases[name]; ok {
							a.Installed = actual
							a.Transition = transition(version, a.Target)
							report.Releases[name] = a
							if a.Transition == "fail" {
								fail(id, "plan", "versions.release-not-accepted: proposed update lacks a current recommendation")
							}
						}
						if target := rt.releaseTarget(name); target.Version != "" && (target.Version != actual || target.Image != "" && target.Image != textField(version, "status.history[0].image")) {
							report.Differences = append(report.Differences, "versions.running-differs-from-git: "+name+" completed "+actual+", Git requests "+target.Version)
						}
						if matching(id) {
							d := clusterInstall{runtime: rt, name: name, spec: spec}
							docs, e := rt.documents(name)
							if e == nil {
								_, _, e = d.installerBinary(docs)
								obs, checkErr := d.verify(ctx, c, rec)
								verified = e == nil && checkErr == nil && obs.Verified && len(rec.Receipts) > 0
							}
						}
					}
				}
			}
			if !verified {
				fail(id, "plan", "compatibility.source-unknown: installer and release verification required")
			}
		case *api.CephClusterSpec:
			verified := false
			if matching(id) {
				release := spec.Release
				chain, e := rt.completed(ctx, id, state)
				if e != nil {
					fail(id, "plan", "compatibility.source-unknown: Ceph upgrade history incomplete")
					continue
				}
				release, _ = observedCephRelease(release, rec, chain)
				proof, proofErr := rt.cephImage(ctx, id, rec.Identity, release)
				if proofErr == nil {
					for _, r := range rec.Receipts {
						repo, hash, ok := strings.Cut(r.UID, "@")
						if r.Kind == "CephImage" && r.Basis == rec.Identity && ok && proof.Digest == hash && proof.VerifiedRepositories[repo] == hash {
							verified = true
						}
					}
				}
			}
			if !verified {
				fail(id, "plan", "compatibility.source-unknown: Ceph release evidence required")
			}
		case *api.GitServerSpec:
			if !matching(id) || !rt.checkPublication(ctx, o.Metadata.Name, spec, state) {
				fail(id, "plan", "compatibility.source-unknown: protected publication and recovery access unverified")
			}
		}
	}
	owners := map[string]string{}
	trees := map[string]delivery.Layer{}
	for _, s := range p.Steps {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if s.Binding == nil || s.Candidate == nil {
			continue
		}
		d, err := rt.packageStep(s)
		if err != nil {
			return report, err
		}
		if len(d.step.K8s.Secrets) > 0 && (s.Action != "k8s" || !matching(s.ID)) {
			fail(s.ID, "plan", "compatibility.source-unknown: installed engine trust required")
			continue
		}
		candidate, err := d.prepare()
		if err != nil && !errors.Is(err, delivery.PendingInput) {
			return report, err
		}
		if repo := s.Binding.RepositoryRef; repo != "" && s.Action != "k8s" {
			if _, loaded := trees[repo]; !loaded {
				tree, e := rt.tree(ctx, repo)
				if e != nil {
					return report, e
				}
				trees[repo] = delivery.IndexLayer(tree)
			}
			if s.Application != nil && !s.Application.Existing {
				fail(s.ID, "whole", "missing Application")
			}
			candidate, err = candidate.Resolve(trees[repo], true)
		}
		if err != nil {
			fail(s.ID, "whole", "missing step content or inputs")
			continue
		}
		name := d.clusterName()
		profile, err := d.profile(ctx, clusters[name], candidate.Renderer)
		if err != nil {
			fail(s.ID, "whole", "verified renderer profile unavailable")
			continue
		}
		objects, err := renderer.Render(ctx, candidate, profile)
		if err != nil {
			fail(s.ID, "whole", "render or destination validation failed")
			continue
		}
		if renderedStep(s) {
			e, err := evidence(s, profile, op.Tools, objects)
			if err != nil {
				fail(s.ID, "whole", "renderer evidence unavailable")
				continue
			}
			if report.Renders == nil {
				report.Renders = map[string]RenderEvidence{}
			}
			report.Renders[s.ID] = e
		}
		report.Rendered++
		values, err := stepValues(candidate)
		set := resources{step: d.step, objects: objects, values: values}
		if err == nil {
			err = set.validateRender(s)
		}
		if errors.Is(err, approvalMismatch) {
			fail(s.ID, "contract", "packages.approve-mismatch: verify the Subscription, catalog selection and pinned inputs")
		} else if err != nil {
			fail(s.ID, "contract", "invalid effective resource or approval")
		}
		for _, obj := range set.observedObjects() {
			r := resource(obj)
			r.APIVersion, _, _ = strings.Cut(r.APIVersion, "/")
			key := name + "/" + keyOf(r)
			owner := d.runID() + "/" + s.FlowStep
			if old := owners[key]; old != "" && old != owner {
				fail(s.ID, "contract", "resource also controlled by "+old)
			}
			owners[key] = owner
			if c, ok := clusters[name]; live && ok && r.Kind == "Subscription" && s.Application != nil {
				note, e := c.operatorDifference(ctx, name, obj)
				if e != nil {
					fail(s.ID, "plan", "compatibility.source-unknown: operator state unavailable")
				} else if note != "" {
					report.Differences = append(report.Differences, "versions.running-differs-from-git: "+note)
				}
			}
		}
	}
	report.summarize()
	report.Tools = op.Tools
	return report, ctx.Err()
}

func (rt *runtime) checkPublication(ctx context.Context, name string, spec *api.GitServerSpec, state *engine.State) bool {
	server := gitServer{rt, spec}
	id := "GitServer/" + name
	observed, err := server.Observe(ctx, rt.steps[id], state.Records[id])
	if err != nil || !observed.Verified || observed.Identity != state.Records[id].Identity {
		return false
	}
	checked := false
	for _, o := range rt.b.Objects {
		repo, ok := o.Spec.(*api.GitRepositorySpec)
		if !ok || repo.ServerRef != name {
			continue
		}
		id := o.Identity()
		if rt.steps[id].ID == "" {
			continue
		}
		rec := state.Records[id]
		if rec.Outcome != "done" || len(rec.Receipts) != 1 || rec.Request != rt.steps[id].Request {
			return false
		}
		d := publication{server, o.Metadata.Name, repo}
		obs, err := d.Observe(ctx, rt.steps[id], rec)
		if err != nil || !obs.Verified || obs.Identity != rec.Identity {
			return false
		}
		checked = true
	}
	return checked
}

func (set *resources) validateRender(s plan.Step) error {
	objects := set.objects
	if len(objects) == 0 {
		return errors.New("empty package render")
	}
	for _, obj := range objects {
		r := resource(obj)
		if r.APIVersion == olmVersion && r.Kind == "CatalogSource" && !api.ValidCatalogImage(textField(obj, "spec.image")) {
			return approvalMismatch
		}
		if r.Kind == "ClusterVersion" && pathValue(obj, "spec.desiredUpdate.force") == true {
			return errors.New("forced release refused")
		}
		if s.Action == "bootstrap" || s.Action == "adopt" {
			annotations, _ := metadata(obj)["annotations"].(object)
			for _, key := range []string{"argocd.argoproj.io/hook", "argocd.argoproj.io/sync-wave", "helm.sh/hook", "helm.sh/hook-weight"} {
				if _, ok := annotations[key]; ok {
					return errors.New("bootstrap hooks and waves refused")
				}
			}
		}
		if s.Binding != nil && s.Binding.RepositoryRef != "" && s.Action != "k8s" {
			switch r.Kind {
			case "Application", "ApplicationSet", "AppProject", "Secret":
				return errors.New("engine wiring or secret in a delegated folder")
			}
		}
	}
	var targets []approvalTarget
	for _, a := range set.step.Approve {
		target, err := resolveApproval(a, set.values, objects)
		if err != nil {
			return err
		}
		targets = append(targets, target)
	}
	set.approvals = targets
	return nil
}
