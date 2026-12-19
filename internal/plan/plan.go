// Package plan expands an admitted blueprint into a target-specific graph.
// Plans contain identities and digests. Private inputs stay in the pinned tree.
package plan

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
)

type Plan struct {
	ReleaseRepositories []string `json:"releaseRepositories,omitempty"`
	Goals               []string `json:"goals"`
	Steps               []Step   `json:"steps"`
}

type Step struct {
	ImmutableMembers map[string]string `json:"immutableMembers,omitempty"`
	OptionalSecret   bool              `json:"optionalSecret,omitempty"`

	RetireWith    []string            `json:"retireWith,omitempty"`
	Initial       string              `json:"initial,omitempty"`
	Profile       *api.MachineProfile `json:"profile,omitempty"`
	ServiceTag    string              `json:"serviceTag,omitempty"`
	ServiceImage  string              `json:"serviceImage,omitempty"`
	Ownership     string              `json:"ownership,omitempty"`
	Immutable     string              `json:"immutable,omitempty"`
	ID            string              `json:"id"`
	Object        string              `json:"object"`
	Source        string              `json:"source"`
	Target        string              `json:"target,omitempty"`
	Action        string              `json:"action"`
	Timeout       string              `json:"timeout,omitempty"`
	Needs         []string            `json:"needs,omitzero"`
	Request       string              `json:"request"`
	Binding       *api.BindingPlan    `json:"binding,omitempty"`
	PackageDigest string              `json:"packageDigest,omitempty"`
	FlowStep      string              `json:"flowStep,omitempty"`
	Reverts       string              `json:"reverts,omitempty"`
	Application   *Content            `json:"application,omitempty"`
	Candidate     *Content            `json:"candidate,omitempty"`
}

// Content identifies first values or the content of a pinned repository.
type Content struct {
	Existing bool   `json:"existing,omitempty"`
	Edited   bool   `json:"differsFromSeed,omitempty"`
	Path     string `json:"path"`
	Renderer string `json:"renderer"`
	Digest   string `json:"sha256,omitempty"`
	Pending  bool   `json:"pending,omitempty"`
}

type graph struct {
	discover bool
	index    map[string]api.Object
	b        *blueprint.Admission
	steps    map[string]Step
	// Dependencies reference the final provider step, before adoption.
	last         map[string]string
	roots        map[string][]string
	engines      map[string]string
	declarations map[string]api.Object
}

func Build(b *blueprint.Admission, scope *api.TargetSet, withBindings bool) (*Plan, error) {
	return build(b, scope, withBindings, nil)
}

// Inventory plans the RAM-only inventory steps of the named Machines with
// every prerequisite they need, for machine discover (MACHINES-58). A Machine
// without an inventory step contributes no step.
func Inventory(b *blueprint.Admission, names []string) (*Plan, error) {
	return build(b, &api.TargetSet{Kind: api.Machine, Names: names}, false, func(g *graph) []string {
		var roots []string
		for _, name := range names {
			if _, ok := g.steps[InventoryID(name)]; ok {
				roots = append(roots, InventoryID(name))
			}
		}
		return roots
	})
}

func build(b *blueprint.Admission, scope *api.TargetSet, withBindings bool, only func(*graph) []string) (*Plan, error) {
	goals, err := b.BindingGoals(b.Objects, scope, withBindings)
	if err != nil {
		return nil, err
	}
	g := graph{discover: only != nil, b: b, index: map[string]api.Object{}, steps: map[string]Step{}, last: map[string]string{}, roots: map[string][]string{}, engines: map[string]string{}, declarations: map[string]api.Object{}}
	managed := map[string]bool{}
	for _, o := range b.Objects {
		if server, ok := o.Spec.(*api.GitServerSpec); ok && server.Managed != nil {
			managed[server.Managed.AddonBindingRef] = true
		}
		g.index[o.Identity()] = o
	}
	for _, o := range b.Objects {
		if s, ok := o.Spec.(*api.GitOpsEngineSpec); ok {
			for _, r := range b.Bindings {
				if r.BindingRef == s.Managed.AddonBindingRef {
					fixed, err := g.immutable(o)
					if err != nil {
						return nil, err
					}
					id := on(o.Identity(), r.TargetKind.ID(r.TargetName))
					g.engines[r.TargetName] = id
					if err := g.add(Step{ID: id, Object: o.Identity(), Immutable: fixed, Target: r.TargetName, Action: "verifyEngine", Needs: []string{r.ID()}}, s); err != nil {
						return nil, err
					}
					g.roots[o.Identity()] = append(g.roots[o.Identity()], id)
				}
			}
		}
	}
	for _, o := range b.Objects {
		if err := g.builtin(o); err != nil {
			return nil, err
		}
	}
	for _, binding := range b.Bindings {
		if err := g.flow(binding); err != nil {
			return nil, err
		}
	}
	if err := g.resolveDeclarations(); err != nil {
		return nil, err
	}
	var roots []string
	for _, o := range b.Objects {
		if scope == nil || scope.Matches(o) {
			roots = append(roots, g.roots[o.Identity()]...)
		}
	}
	for _, goal := range goals {
		// Management access can be enrolled once the server is running.
		// A service-only request ends before publishing to that same server.
		if scope != nil && scope.Kind == api.AddonBinding && managed[goal.BindingRef] {
			roots = append(roots, g.last[b.RunID(goal)])
			continue
		}
		roots = append(roots, g.roots[b.RunID(goal)]...)
	}
	if len(roots) == 0 && scope != nil && !slices.ContainsFunc(b.Objects, scope.Matches) {
		return nil, errors.New("selection has no runnable targets")
	}
	if only != nil {
		roots = only(&g)
	}
	slices.Sort(roots)
	p, err := g.order(slices.Compact(roots))
	if err != nil {
		return nil, err
	}
	if scope == nil || scope.Kind != api.Secret {
		g.markOptionalSecrets(p)
	}
	if err := p.CheckLifecycle(); err != nil {
		return nil, err
	}
	selected := make(map[string]bool, len(p.Steps))
	for _, step := range p.Steps {
		selected[step.ID] = true
	}
	for _, binding := range b.Bindings {
		r := b.Runs[binding.ID()]
		if binding.RepositoryRef == "" || api.RoleOf(r.Binding.Addon.Name) != api.RoleClusterRelease {
			continue
		}
		if selected[r.Target.Identity()] {
			p.ReleaseRepositories = append(p.ReleaseRepositories, binding.RepositoryRef)
		}
	}
	slices.Sort(p.ReleaseRepositories)
	p.ReleaseRepositories = slices.Compact(p.ReleaseRepositories)
	return p, nil
}

func on(id, target string) string { return id + " on " + target }
func (g *graph) authority(run api.Run, repo string) string {
	id := g.b.GitOpsBindingID(run.ClusterName(), repo)
	if id == "" {
		return ""
	}
	return on(id, run.ClusterIdentity())
}

func stepRequest(s Step, request any) (string, error) {
	object := s.Object
	if s.Binding != nil && s.Binding.RunName != "" {
		object = "AddonBinding/" + s.Binding.RunName
	}
	data, err := json.Marshal([]any{s.Action, object, s.Target, s.PackageDigest, request})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
func (g *graph) add(s Step, request any) error {
	if _, duplicate := g.steps[s.ID]; duplicate {
		return fmt.Errorf("duplicate step %s", s.ID)
	}
	pin, err := stepRequest(s, request)
	if err != nil {
		return err
	}
	s.Request = pin
	s.Source = g.b.File(s.Object)
	g.steps[s.ID] = s
	return nil
}

func (g *graph) builtin(o api.Object) error {
	o = canonical(o)
	key := o.Identity()
	immutable, err := g.immutable(o)
	if err != nil {
		return err
	}
	s := Step{ID: key, Object: key, Immutable: immutable, ImmutableMembers: immutableMembers(o.Spec), Needs: slices.Clone(g.b.Needs[key]), Action: "verify"}
	switch spec := o.Spec.(type) {
	case *api.AddonBindingSpec, *api.GitOpsEngineSpec:
		return nil
	case *api.GitOpsBindingSpec:
		for dest := range g.b.Destinations(key) {
			cluster := dest.Cluster
			id := on(key, dest.ClusterID)
			needs := append(slices.Clone(s.Needs), dest.TargetID, g.engines[cluster])
			if err := g.add(Step{ID: id, Object: key, Immutable: immutable, Target: cluster, Action: "authorize", Needs: needs}, spec); err != nil {
				return err
			}
			g.roots[key] = append(g.roots[key], id)
		}
		return nil
	case *api.GitRepositorySpec:
		s.Action = "publish"
	case *api.GitServerSpec:
		if spec.Managed != nil {
			s.Action = "configure"
			for _, r := range g.b.Bindings {
				if r.BindingRef == spec.Managed.AddonBindingRef {
					s.Needs = append(s.Needs, r.ID())
				}
			}
		}
	case *api.SecretSpec:
		for _, server := range g.b.Objects {
			gs, ok := server.Spec.(*api.GitServerSpec)
			if !ok || gs.Managed == nil || gs.Managed.ManagementTokenRef != o.Metadata.Name {
				continue
			}
			for _, binding := range g.b.Bindings {
				if binding.BindingRef != gs.Managed.AddonBindingRef {
					continue
				}
				run := g.b.Runs[binding.ID()]
				cfg, err := addons.AutomaticManagement(run)
				if err != nil {
					return err
				}
				if cfg != nil {
					s.Action, s.Target, s.Timeout = "enroll", server.Identity(), "15m"
					s.Needs = append(s.Needs, binding.ID())
					g.roots[key] = []string{key}
					return g.add(s, []any{spec, cfg, gs.Managed, binding.ID()})
				}
			}
		}
		if spec.Generate != nil {
			s.Action = "generate"
		}
	case *api.MachineSpec:
		if h := spec.Hardware; h != nil && h.ProviderRef != "" {
			provider, ok := g.index["MachineProvider/"+h.ProviderRef].Spec.(*api.MachineProviderSpec)
			if !ok || provider.Profile(h.ProfileRef) == nil {
				return fmt.Errorf("unresolved profile for %s", key)
			}
			s.Profile = provider.Profile(h.ProfileRef)
			if (provider.VSphere != nil || provider.Libvirt != nil) && spec.OS.Install != nil {
				allocate := s
				allocate.ID += "/allocate"
				allocate.Action = "allocate"
				allocate.Timeout = "1h"
				if err := g.add(allocate, o.Spec); err != nil {
					return err
				}
				s.Needs = append(slices.Clone(s.Needs), allocate.ID)
			}
		}
		if id, err := g.inventory(o, spec, s); err != nil {
			return err
		} else if id != "" {
			s.Needs = append(slices.Clone(s.Needs), id)
		}
		if spec.OS.Install != nil {
			s.Initial, err = stepRequest(s, spec.OS.Install)
			if err != nil {
				return err
			}
			normalized := *spec
			normalized.OS.Install = &api.MachineInstall{}
			o.Spec = &normalized
		}
		if spec.OS.ClusterInstalled != nil && spec.Hardware.HostRef != "" {
			s.Action = "claim"
		} else if spec.OS.Provided == nil {
			s.Action = "provision"
			if spec.OS.Install != nil {
				s.Timeout = "4h"
			}
		}
	case *api.NetworkSpec:
		s.Action, s.Ownership = "declare", "external"
		fixed := api.NetworkSpec{}
		if spec.Libvirt != nil {
			s.Action, s.Ownership = "provision", "managed"
			fixed = *spec
			fixed.SiteRefs = nil
			libvirt := *spec.Libvirt
			if libvirt.HostAddressing == "" {
				libvirt.HostAddressing = "static"
			}
			fixed.Libvirt = &libvirt
		}
		data, err := json.Marshal(fixed)
		if err != nil {
			return err
		}
		s.Immutable = fmt.Sprintf("%x", sha256.Sum256(data))
		normalized := *spec
		normalized.SiteRefs = slices.Clone(spec.SiteRefs)
		slices.Sort(normalized.SiteRefs)
		o.Spec = &normalized
	case api.ServiceMember:
		if spec.ManagedBinding() == nil {
			g.declarations[key] = o
			return nil
		}
		s.Action = "configure"
	case *api.OpenShiftClusterSpec:
		s.Timeout, s.Action = g.installTimeout(spec), "install"
		access, err := g.clusterInputs(&s, spec)
		if err != nil {
			return err
		}
		g.roots[key] = []string{key}
		return g.add(s, []any{s.Immutable, access})
	case *api.CephClusterSpec:
		s.Timeout = "6h"
		s.Action = "install"
		s.Initial, err = stepRequest(s, []any{spec.Release, spec.Orchestration.PreflightPackageVersion})
		if err != nil {
			return err
		}
		normalized := *spec
		normalized.Release = api.CephRelease{}
		normalized.Orchestration.PreflightPackageVersion = ""
		o.Spec = &normalized
	case *api.CephReplicationSpec:
		s.Timeout = "6h"
		s.Action = "configure"
		normalized := *spec
		normalized.PoolPairs = slices.Clone(spec.PoolPairs)
		slices.SortFunc(normalized.PoolPairs, func(a, b api.CephPoolPair) int { return strings.Compare(a.PoolRef, b.PoolRef) })
		for i := range normalized.PoolPairs {
			pair := &normalized.PoolPairs[i]
			pair.ImageRefs = slices.Clone(pair.ImageRefs)
			slices.Sort(pair.ImageRefs)
		}
		o.Spec = &normalized
	case *api.CephNVMeoFSubsystemSpec:
		s.Timeout = "4h"
		s.Action = "configure"
	case api.CephMember:
		s.Action = "configure"
	case *api.EnvironmentSpec:
		// Execution tools are pinned separately from every consumer's desired state.
		env := *spec
		env.BuildTools = nil
		o.Spec = &env
		g.declarations[key] = o
		return nil
	case *api.BareMetalHostSpec, *api.EgressProfileSpec, *api.EntitlementSpec, *api.MachineNetworkConfigSpec, *api.MachineInstallProfileSpec, *api.OIDCProviderSpec, *api.LDAPServerSpec, *api.LoadBalancerSpec:
		g.declarations[key] = o
		return nil
	case *api.MachineProviderSpec:
		// Profiles are creation inputs for individual guests. They do not
		// reconfigure the hypervisor or change any existing VM.
		provider := *spec
		switch {
		case spec.Baremetal != nil:
			g.declarations[key] = o
			return nil
		case spec.Libvirt != nil:
			host := *spec.Libvirt
			host.MachineProfiles = nil
			provider.Libvirt = &host
			s.Action = "provision"
		case spec.VSphere != nil:
			host := *spec.VSphere
			host.MachineProfiles = nil
			provider.VSphere = &host
		case spec.KubeVirt != nil:
			host := *spec.KubeVirt
			host.MachineProfiles = nil
			provider.KubeVirt = &host
		default:
			return fmt.Errorf("%s selects no known provider arm", key)
		}
		o.Spec = &provider
	case *api.MachineImageSpec:
		if spec.URL != "" {
			s.Timeout = "6h"
		}
	case *api.FleetSpec:
	default:
		return fmt.Errorf("no step definition for %s", o.Kind)
	}
	g.roots[key] = []string{key}
	if routes := g.b.ImageSources[o.Identity()]; len(routes) > 0 {
		return g.add(s, []any{o.Spec, routes})
	}
	return g.add(s, o.Spec)
}

// Static configuration and external services have no lifecycle step.
// The consumer pins the declaration and depends on the credentials it reads.
func (g *graph) resolveDeclarations() error {
	for id, s := range g.steps {
		var deps []string
		live, initial := map[string]any{}, map[string]any{}
		var expand func(string, bool)
		expand = func(key string, creation bool) {
			o, ok := g.declarations[key]
			if !ok {
				if !slices.Contains(deps, key) {
					deps = append(deps, key)
				}
				return
			}
			inputs := live
			if s.Initial != "" && (creation || o.Kind == api.MachineInstallProfile || strings.HasPrefix(s.Object, "OpenShiftCluster/")) {
				inputs = initial
				creation = true
			}
			if _, seen := inputs[key]; seen {
				return
			}
			inputs[key] = canonical(o).Spec
			for _, dep := range g.b.Needs[key] {
				expand(dep, creation)
			}
		}
		for _, key := range s.Needs {
			expand(key, false)
		}
		for _, part := range []struct {
			pin    *string
			inputs map[string]any
		}{{&s.Request, live}, {&s.Initial, initial}} {
			if len(part.inputs) == 0 {
				continue
			}
			raw, err := json.Marshal([]any{*part.pin, part.inputs})
			if err != nil {
				return err
			}
			*part.pin = fmt.Sprintf("%x", sha256.Sum256(raw))
		}
		if len(live)+len(initial) > 0 {
			s.Needs = deps
			g.steps[id] = s
		}
	}
	return nil
}

func (g *graph) order(roots []string) (*Plan, error) {
	var path []string
	active := map[string]int{}
	done := map[string]bool{}
	p := &Plan{Goals: roots}
	var visit func(string) error
	visit = func(id string) error {
		if done[id] {
			return nil
		}
		if i, ok := active[id]; ok {
			return fmt.Errorf("plan.cycle: %s", strings.Join(append(path[i:], id), " -> "))
		}
		s, ok := g.steps[id]
		if !ok {
			return fmt.Errorf("unresolved dependency %q of %s", id, strings.Join(path, " -> "))
		}
		active[id] = len(path)
		path = append(path, id)
		for i, n := range s.Needs {
			if last := g.last[n]; last != "" {
				s.Needs[i] = last
			}
		}
		slices.Sort(s.Needs)
		s.Needs = slices.Compact(s.Needs)
		for _, n := range s.Needs {
			if err := visit(n); err != nil {
				return err
			}
		}
		delete(active, id)
		path = path[:len(path)-1]
		p.Steps = append(p.Steps, s)
		done[id] = true
		return nil
	}
	// Reject a broken graph even when the requested scope hides the cycle.
	for _, id := range roots {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	selected := len(p.Steps)
	for _, id := range slices.Sorted(maps.Keys(g.steps)) {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	p.Steps = slices.Clip(p.Steps[:selected])
	// A child is staged before any following step may run. Only after
	// every selected child of a pair passes may its root begin tracking.
	children := map[string][]string{}
	for _, s := range p.Steps {
		if s.Action != "adopt" && s.Action != "reconcile" {
			continue
		}
		run := g.b.Runs[s.Binding.ID()]
		pair := g.authority(run, s.Binding.RepositoryRef)
		children[pair] = append(children[pair], s.ID)
	}
	// A watched branch can serve several roots. Its single conditional
	// publication waits for every selected child across those roots.
	byRepository := map[string][]string{}
	for _, step := range p.Steps {
		if step.Action == "reconcile" || step.Action == "adopt" {
			key := "GitRepository/" + step.Binding.RepositoryRef
			byRepository[key] = append(byRepository[key], step.ID)
		}
	}
	var promotions []Step
	for i := range p.Steps {
		step := &p.Steps[i]
		if ids, ok := byRepository[step.ID]; ok && step.Action == "publish" {
			promote := *step
			step.ID += "/stage"
			step.Action = "stage"
			promote.Needs = append([]string{step.ID}, ids...)
			promotions = append(promotions, promote)
		}
		for k, need := range step.Needs {
			if _, ok := byRepository[need]; ok {
				step.Needs[k] = need + "/stage"
			}
		}
	}
	p.Steps = append(p.Steps, promotions...)
	for _, pair := range slices.Sorted(maps.Keys(children)) {
		parent, ok := g.steps[pair]
		if !ok {
			return nil, errors.New("unresolved GitOps pair")
		}
		stage := Step{ID: pair + "/activate", Object: parent.Object, Target: parent.Target, Needs: append(slices.Clone(children[pair]), "GitRepository/"+g.index[parent.Object].Spec.(*api.GitOpsBindingSpec).RepositoryRef), Action: "activate"}
		if err := g.add(stage, []any{parent.Request, stage.Needs}); err != nil {
			return nil, err
		}
		p.Steps = append(p.Steps, g.steps[stage.ID])
		p.Goals = append(p.Goals, stage.ID)
	}
	return p, nil
}

// The step outlasts the longest run its nodes can need, whatever boot width
// the run is lent, and never less than six hours.
func (g *graph) installTimeout(spec *api.OpenShiftClusterSpec) string {
	var arms []api.InstallBounds
	for _, node := range spec.Nodes {
		machine, _ := g.index["Machine/"+node.MachineRef].Spec.(*api.MachineSpec)
		if machine == nil || machine.Hardware == nil {
			continue
		}
		provider, _ := g.index["MachineProvider/"+machine.Hardware.ProviderRef].Spec.(*api.MachineProviderSpec)
		if provider == nil {
			continue
		}
		if backend, err := provider.Backend(); err == nil {
			arms = append(arms, backend.Install)
		}
	}
	hours := max(6, int((api.InstallCeiling(arms)+time.Hour-1)/time.Hour))
	return fmt.Sprintf("%dh", hours)
}
