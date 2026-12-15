package providers

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
)

// CheckTools uses execution's tool selection without binding drivers, resolving
// credentials, contacting vendors or populating the controller's client cache.
func CheckTools(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State, record func(string, bool, string, string)) {
	view, cleanup, err := store.TemporaryClients()
	if err != nil {
		record("tool inspection", false, "private scratch space unavailable", "Check temporary directory permissions and free space.")
		return
	}
	defer cleanup()
	pending := state.Last != nil && !state.Last.Complete
	if !pending && op.Commits != nil {
		// Rendering may pin tools on this disposable operation, never on the saved one.
		targets, e := ReleaseTargets(ctx, view, active, b, op, state)
		var renderer *workspace.RendererError
		if errors.As(e, &renderer) {
			record("release targets", false, renderer.Problem, renderer.Remedy)
		} else {
			record("release targets", e == nil, "local release inputs or renderer unavailable", "Verify the pinned Git copies and renderer checks.")
		}
		if e == nil {
			op.ReleaseTargets = targets
		}
	}
	p := newRuntime(active, b, op)
	p.store = view
	p.checkHostTools(record)
	keys, renderers := p.requiredTools(state)
	needed := map[string]bool{}
	for _, key := range append(keys, renderers...) {
		needed[key] = true
	}
	for key := range op.Tools {
		needed[key] = true
	}
	policy, err := readToolPolicy()
	record("tool policy", err == nil, "invalid or unsafe tool policy", "Check /etc/bootwright/tools.json and its permissions.")
	if err != nil {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(needed)) {
		if ctx.Err() != nil {
			return
		}
		prior := op.Tools[key]
		const remedy = "Check the approved version, catalog artifact, cache and revocations."
		if pending && prior.Version == "" {
			record(key, false, "unfinished operation has no tool pin", "Review the unfinished operation before replanning.")
			continue
		}
		if key == "helm" || key == "kustomize" {
			_, pin, err := view.Renderer(ctx, key, p.rendererOverride(key), prior, policy.Revoked)
			label := key
			if err == nil {
				label += " " + pin.Version
			}
			var renderer *workspace.RendererError
			if errors.As(err, &renderer) {
				record(label, false, renderer.Problem, renderer.Remedy)
			} else {
				record(label, err == nil, "renderer unavailable or incompatible", remedy)
			}
			continue
		}
		pin, err := p.clientPin(policy, key, prior)
		tool, _, _ := strings.Cut(key, "/")
		if tool == "openshift-clients" || tool == "running" {
			tool = "oc"
		}
		if err == nil {
			_, err = view.Client(tool, pin.Version, pin.ArtifactSHA256)
		}
		label := key
		if tool == "oc" {
			label += " (oc, kubectl)"
		}
		if os.IsNotExist(err) {
			artifact, version, _, _ := p.clientChoice(policy, key, prior)
			record(label, false, "catalog artifact missing", "Import "+artifact+"-"+version+" with bootwright catalog artifact add after verifying its SHA-256.")
		} else {
			record(label, err == nil, "unapproved or damaged client", remedy)
		}
	}
}

func (p *runtime) checkHostTools(record func(string, bool, string, string)) {
	tools := map[string]bool{}
	for _, s := range p.op.Plan.Steps {
		obj := p.index[s.Object]
		switch obj.Spec.(type) {
		case *api.CephClusterSpec:
			tools["skopeo"] = true
		case *api.NTPServerSpec, *api.DNSServerSpec, *api.ProxySpec, *api.RegistrySpec, *api.ArtifactServerSpec:
			if svc, err := services.NewManaged(nil, nil, p.active.Name, p.active.ID, p.op.ID, obj, p.b.Objects); err == nil {
				image, _, _ := svc.ServiceImage()
				if !strings.Contains(image, "@") {
					tools["skopeo"] = true
				}
				if svc.RemoteMachine() == "" {
					tools["podman"] = true
				}
			}
		}
		if s.Binding != nil && p.b.Runs[s.Binding.ID()].Binding.Addon.Name == "fdf-external-ceph" {
			tools["skopeo"] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		_, err := nativeexec.Qualify("/usr/bin/" + name)
		record(name, err == nil, "missing or unsafe executable", "Install the host "+name+" package and check its permissions.")
	}
}
