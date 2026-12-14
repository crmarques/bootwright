package providers

import (
	"context"
	"errors"
	"regexp"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/renderer"
)

// RenderEvidence is public. The profile digest omits local paths, and
// includes the exact tool, grant, rendered folder and discovery inputs.
type RenderEvidence struct {
	Profile   string `json:"profile"`
	Resources string `json:"resources"`
}

type renderReview struct {
	Controller    RenderEvidence `json:"controller"`
	Engine        string         `json:"engine"`
	InstanceUID   string         `json:"instanceUID"`
	Deployment    string         `json:"deployment"`
	DeploymentUID string         `json:"deploymentUID"`
	Generation    int64          `json:"generation"`
}

var deploymentName = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
var parityRequired = errors.New("engine.invalid: independent render review missing, stale or different")

func renderedStep(s plan.Step) bool {
	return (s.Action == "adopt" || s.Action == "reconcile") && s.Candidate != nil
}

func evidence(s plan.Step, profile renderer.Profile, tools map[string]engine.ToolPin, objects []object) (RenderEvidence, error) {
	var result RenderEvidence
	if !renderedStep(s) {
		return result, nil
	}
	pin := tools[s.Candidate.Renderer]
	if s.Candidate.Renderer != "directory" && pin.SHA256 == "" {
		return result, parityRequired
	}
	profile.Helm, profile.Kustomize = "", ""
	result.Profile = digest([]any{s.ID, s.Target, s.Candidate.Path, s.Candidate.Digest, s.Candidate.Renderer, profile, pin})
	var err error
	result.Resources, err = renderer.Digest(objects)
	return result, err
}

func (r renderReview) matches(actual RenderEvidence) bool {
	return actual.Profile != "" && actual.Resources != "" && r.Controller == actual && r.Engine == actual.Resources && r.InstanceUID != "" && deploymentName.MatchString(r.Deployment) && r.DeploymentUID != "" && r.Generation > 0
}

// Explicit pushes, including replacement, use the already checked candidate.
// They must never open an endpoint from the candidate to obtain a render.
func (proof publicationReview) matchesCopies(repo string, p *plan.Plan, checks CopyReport) bool {
	for _, s := range p.Steps {
		if renderedStep(s) && s.Binding != nil && s.Binding.RepositoryRef == repo && !proof.Renders[s.ID].matches(checks.Renders[s.ID]) {
			return false
		}
	}
	return true
}

// Check the reviewed repo-server rollout against the deployed engine again
// immediately before transfer. A new rollout requires fresh evidence.
func (d childStep) parity(ctx context.Context, a routeAccess, s plan.Step, e RenderEvidence) error {
	r := a.proof.Renders[s.ID]
	if !r.matches(e) || r.InstanceUID != a.instance.UID || !time.Now().Before(a.proof.Expires) {
		return parityRequired
	}
	deployment, err := a.get(ctx, api.ResourceCheck{APIVersion: "apps/v1", Kind: "Deployment", Name: r.Deployment, Namespace: d.route.namespace})
	if err != nil || uid(deployment) != r.DeploymentUID {
		return parityRequired
	}
	// API object numbers from oc are JSON numbers decoded into float64.
	generation := float64(r.Generation)
	replicas, _ := pathValue(deployment, "spec.replicas").(float64)
	if replicas < 1 || pathValue(deployment, "metadata.generation") != generation || pathValue(deployment, "status.observedGeneration") != generation {
		return parityRequired
	}
	for _, field := range []string{"replicas", "readyReplicas", "updatedReplicas", "availableReplicas"} {
		if pathValue(deployment, "status."+field) != replicas {
			return parityRequired
		}
	}
	return nil
}
