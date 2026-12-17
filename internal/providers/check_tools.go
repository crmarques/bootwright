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
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/workspace"
)

// CheckTools uses execution's tool selection without binding drivers, resolving
// credentials, contacting vendors or populating the controller's client cache.
func CheckTools(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State, report func(string, bool, string, string)) Preparation {
	return inspectTools(ctx, store, active, b, op, state, report, nil)
}

// PlanTools resolves a fresh scope without changing the reviewed operation.
func PlanTools(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State, choose func([]engine.ReleaseTarget) (map[string]string, error)) (Preparation, error) {
	copy := *op
	copy.Tools = nil
	var choiceErr error
	plan := inspectTools(ctx, store, active, b, &copy, state, func(string, bool, string, string) {}, func(targets []engine.ReleaseTarget) {
		copy.ReleaseRebuild, choiceErr = choose(targets)
	})
	return plan, choiceErr
}

// blockedLine joins a problem and its remedy as sentences, whether or not
// the problem already ends with a period.
func blockedLine(label, problem, remedy string) string {
	line := label + " — " + strings.TrimRight(strings.TrimSpace(problem), ".") + "."
	if remedy = strings.TrimSpace(remedy); remedy != "" {
		line += " " + remedy
	}
	return line
}

func inspectTools(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State, report func(string, bool, string, string), selectRoutes func([]engine.ReleaseTarget)) (plan Preparation) {
	plan.Context = active.Name
	record := func(label string, ok bool, problem, remedy string) {
		if !ok {
			plan.Blocked = append(plan.Blocked, blockedLine(label, problem, remedy))
		}
		report(label, ok, problem, remedy)
	}
	available := func(label, problem, remedy string) {
		plan.preparable = append(plan.preparable, label)
		report(label, false, problem, remedy)
	}
	view, cleanup, err := store.TemporaryClients()
	if err != nil {
		record("tool inspection", false, "private scratch space unavailable", "Check temporary directory permissions and free space.")
		return
	}
	defer cleanup()
	var missingRenderer string
	pending := state.Last != nil && !state.Last.Complete
	if !pending && op.Commits != nil {
		// Rendering may pin tools on this disposable operation, never on the saved one.
		targets, e := ReleaseTargets(ctx, view, active, b, op, state)
		var renderer *workspace.RendererError
		if errors.As(e, &renderer) {
			if renderer.MissingVersion != "" {
				missingRenderer = renderer.Tool
				available("release targets", "awaiting renderer", "Prepare the missing renderer before checking release targets.")
			} else {
				record("release targets", false, renderer.Problem, renderer.Remedy)
			}
		} else {
			record("release targets", e == nil, "local release inputs or renderer unavailable", "Verify the pinned Git copies and renderer checks.")
		}
		if e == nil {
			op.ReleaseTargets = targets
			if selectRoutes != nil {
				var changed []engine.ReleaseTarget
				for _, t := range targets {
					if t.Version != t.Input && state.Records["OpenShiftCluster/"+t.Cluster].Outcome != "done" {
						changed = append(changed, t)
					}
				}
				selectRoutes(changed)
			}
		}
	}
	p := newRuntime(active, b, op)
	p.store = view
	for _, name := range p.hostTools() {
		path, err := checkHostTool(name, probeHostTool)
		if os.IsNotExist(err) {
			plan.Packages = append(plan.Packages, name)
			available(name, "missing "+path, "Run bootwright controller prepare to install the missing host packages with DNF.")
			continue
		}
		record(name, err == nil, "unsafe executable", "Verify ownership and permissions of "+path+" and its parent directories.")
	}
	keys, renderers := p.requiredTools(state)
	needed := map[string]bool{}
	if missingRenderer != "" {
		needed[missingRenderer] = true
	}
	for _, t := range op.ReleaseTargets {
		if !pending && op.ReleaseRebuild[t.Cluster] == "replay" {
			tree, e := p.tree(ctx, t.Repository)
			path, parseErr := replayRoute(tree, t)
			if e != nil || parseErr != nil {
				record("replay "+t.Cluster, false, "release path unavailable", "Verify the selected replay route in Git.")
				continue
			}
			for _, hop := range path.Steps {
				needed["openshift-clients/"+hop.To] = true
			}
		}
	}
	for _, key := range append(keys, renderers...) {
		needed[key] = true
	}
	for key := range op.Tools {
		needed[key] = true
	}
	policy, err := toolpolicy.Read()
	record("tool policy", err == nil, "invalid or unsafe tool policy", "Check /etc/bootwright/tools.json and its permissions.")
	if err != nil {
		return
	}
	unusable := inspectSigners(ctx, policy, report)
	// Verify independent artifacts concurrently. Only the ordered merge may
	// change the acquisition plan or invoke the caller's report callback.
	type probe struct {
		tool string
		pin  engine.ToolPin
		err  error
	}
	ordered := slices.Sorted(maps.Keys(needed))
	results := make([]probe, len(ordered))
	err = parallel.Each(ctx, len(ordered), func(ctx context.Context, i int) error {
		key := ordered[i]
		prior := op.Tools[key]
		if pending && prior.Version == "" {
			return nil
		}
		r := &results[i]
		if key == "helm" || key == "kustomize" {
			_, r.pin, r.err = view.Renderer(ctx, key, p.rendererOverride(key), prior, policy.Revoked)
			return nil
		}
		r.pin, r.err = p.clientPin(policy, key, prior)
		r.tool, _, _ = strings.Cut(key, "/")
		if r.tool == "openshift-clients" || r.tool == "running" {
			r.tool = "oc"
		}
		if r.err == nil {
			_, r.err = view.Client(r.tool, r.pin)
		}
		return nil
	})
	if err != nil {
		return
	}
	for i, key := range ordered {
		tool, pin, err := results[i].tool, results[i].pin, results[i].err
		prior := op.Tools[key]
		const remedy = "Check the approved version, catalog artifact, cache and revocations."
		if pending && prior.Version == "" {
			record(key, false, "unfinished operation has no tool pin", "Review the unfinished operation before replanning.")
			continue
		}
		if key == "helm" || key == "kustomize" {

			label := key
			if err == nil {
				label += " " + pin.Version
			}
			if err == nil && blockedPin(policy, pin) {
				err = unavailableTool
			}
			var renderer *workspace.RendererError
			if errors.As(err, &renderer) {
				version := rendererDownload(policy, key, renderer.MissingVersion, p.rendererOverride(key))
				a, ok := p.acquisition(policy, key, version, "")
				ok = ok && signerUsable(a, unusable)
				if !pending && prior.Version == "" && ok && plan.add(a) {
					available(label, renderer.Problem, "Run bootwright controller prepare or "+renderer.Remedy)
				} else if renderer.MissingVersion != "" {
					record(label, false, renderer.Problem, unapprovedRemedy(policy, key, renderer.MissingVersion))
				} else {
					record(label, false, renderer.Problem, renderer.Remedy)
				}
			} else {
				record(label, err == nil, "renderer unavailable or incompatible", remedy)
			}
			continue
		}
		label := key
		if tool == "oc" {
			label += " (oc, kubectl)"
		}
		if os.IsNotExist(err) {
			artifact, version, pair, _ := p.clientChoice(policy, key, prior)
			a, ok := p.acquisition(policy, artifact, version, pair.SHA256)
			ok = ok && signerUsable(a, unusable)
			if !pending && prior.Version == "" && ok && plan.add(a) {
				available(label, "catalog artifact missing", "Run bootwright controller prepare to "+a.Action+" "+a.Name+a.releaseApproval()+" or use bootwright catalog artifact add for offline import.")
				continue
			}
			if reason := unusable[a.Signer]; a.Approval == toolpolicy.ApprovalSigner && reason != "" {
				record(label, false, "the key of signer "+a.Signer+" is unusable: "+reason, "Add the vendor's current key with bootwright controller trust signer add.")
				continue
			}
			record(label, false, "catalog artifact missing", unapprovedRemedy(policy, artifact, version))
		} else {
			record(label, err == nil, "unapproved or damaged client", remedy)
		}
	}
	return plan
}

// inspectSigners reports each declared key as controller check does
// (CONTROLLER-13). An unusable key blocks only the downloads it would
// approve, never unrelated preparation.
func inspectSigners(ctx context.Context, policy toolpolicy.Policy, report func(string, bool, string, string)) map[string]string {
	unusable := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(policy.Signers)) {
		reason := policy.KeyProblem(name)
		if reason == "" {
			if _, err := toolpolicy.Inspect(ctx, policy.Key(name)); err != nil {
				_, reason, _ = strings.Cut(err.Error(), ": ")
			}
		}
		if reason != "" {
			unusable[name] = reason
			report("signer "+name, false, "key unusable: "+reason, "Add the vendor's current key with bootwright controller trust signer add.")
			continue
		}
		report("signer "+name, true, "", "")
	}
	return unusable
}

func signerUsable(a Acquisition, unusable map[string]string) bool {
	return a.Approval != toolpolicy.ApprovalSigner || unusable[a.Signer] == ""
}

func rendererDownload(policy toolpolicy.Policy, tool, missing, override string) string {
	if missing == "" {
		return ""
	}
	selector := override
	if selector == "" {
		selector, _, _ = strings.Cut(missing, ".")
	}
	if version := workspace.RendererDownload(tool, selector, policy.Downloads); version != "" {
		return version
	}
	source, _ := toolpolicy.VendorURL(tool, missing)
	if _, _, covered := policy.SignerFor(tool, toolpolicy.Host(source)); covered {
		return missing
	}
	return ""
}

func probeHostTool(path string) error {
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	_, err := nativeexec.Qualify(path)
	return err
}

func checkHostTool(name string, probe func(string) error) (string, error) {
	paths := hostToolPaths(name)
	for _, path := range paths {
		if err := probe(path); !os.IsNotExist(err) {
			return path, err
		}
	}
	return strings.Join(paths, " or "), os.ErrNotExist
}

func hostToolPaths(name string) []string {
	if paths, ok := inventoryTools[name]; ok {
		return paths
	}
	return []string{"/usr/bin/" + name}
}

// Inventory runs on the controller even when the OS target is remote.
var inventoryTools = map[string][]string{
	"lorax":          {"/usr/bin/mkksiso"},
	"xorriso":        {"/usr/bin/xorriso"},
	"squashfs-tools": {"/usr/bin/unsquashfs", "/usr/sbin/unsquashfs"},
	"e2fsprogs":      {"/usr/sbin/debugfs"},
	"binutils":       {"/usr/bin/readelf"},
	"dracut":         {"/usr/bin/lsinitrd"},
}

func (p *runtime) hostTools() []string {
	tools := map[string]bool{}
	for _, s := range p.op.Plan.Steps {
		obj := p.index[s.Object]
		switch spec := obj.Spec.(type) {
		case *api.MachineSpec:
			if h := spec.Hardware; h != nil && h.HostRef != "" && h.RootDisk != nil && (h.MaintenanceImageRef != "" || spec.OS.Install != nil) {
				for pkg := range inventoryTools {
					tools[pkg] = true
				}
			}
		case *api.CephClusterSpec:
			tools["skopeo"] = true
		case *api.OpenShiftClusterSpec:
			if len(p.managedMirrors(s.Object)) > 0 {
				tools["skopeo"] = true
			}
		case *api.NTPServerSpec, *api.DNSServerSpec, *api.ProxySpec, *api.RegistrySpec, *api.ArtifactServerSpec:
			if svc, err := services.NewManaged(nil, nil, p.active.Name, p.active.ID, p.op.ID, obj, p.b.Objects); err == nil {
				image, _, _ := svc.ServiceImage()
				if !strings.Contains(image, "@") {
					tools["skopeo"] = true
				}
			}
		}
		if s.Binding != nil && api.RoleOf(p.b.Runs[s.Binding.ID()].Binding.Addon.Name) == api.RoleExternalCephExport {
			tools["skopeo"] = true
		}
	}
	return slices.Sorted(maps.Keys(tools))
}
