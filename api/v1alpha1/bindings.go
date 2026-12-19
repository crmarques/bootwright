package v1alpha1

import (
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
)

// ValidateBlueprint checks cross-document constraints against a complete
// DecodeBlueprint result and the pinned Addon descriptors. It does no I/O.
// Native identities, permissions and readiness need separate observation.
func ValidateBlueprint(objects, packages []Object) error {
	_, err := (&ResolvedBlueprint{Objects: objects}).admit(packages, AdmissionChecks{}, false)
	return err
}

// PlanBindings checks a complete blueprint and orders binding runs by their
// declared prerequisites. Runtime observations and authorization still gate
// every effect. This order alone never proves that a transfer is safe.
func PlanBindings(objects, packages []Object) ([]BindingPlan, error) {
	graph, err := ResolveDependencies(objects, packages)
	if err != nil {
		return nil, err
	}
	return graph.Bindings, nil
}

// Dependencies retains the exact runs and edges used during admission.
// Keys are object identities or the target-specific ID of a binding run.
type Dependencies struct {
	routes          deliveryRoutes
	ImageSources    map[string][]ImageRoute
	EmptySelections []string
	Bindings        []BindingPlan
	Needs           map[string][]string
	Runs            map[string]Run
}

type Run struct {
	Target  Object
	Binding AddonBindingSpec
	Package *AddonSpec
}

func (p BindingGoal) ID() string {
	return "AddonBinding/" + p.BindingRef + " on " + string(p.TargetKind) + "/" + p.TargetName
}

func ResolveDependencies(objects, packages []Object) (*Dependencies, error) {
	if err := (&ResolvedBlueprint{Objects: objects}).CheckReferences(packages); err != nil {
		return nil, err
	}
	return resolveDependencies(objects, packages, false)
}

func resolveDependencies(objects, packages []Object, materialize bool) (*Dependencies, error) {
	if !slices.ContainsFunc(objects, func(o Object) bool { return o.Kind == Environment }) {
		return nil, errors.New("blueprint requires one Environment")
	}
	// These checks share only the validated input. Never build edges on
	// an incomplete inventory or use partially expanded package runs.
	infra, infraErr := newInfrastructure(objects)
	g, bindingErr := expandBindings(objects, packages)
	if err := errors.Join(infraErr, ValidateCeph(objects), bindingErr); err != nil {
		return nil, err
	}
	if materialize {
		for _, o := range objects {
			if c, ok := o.Spec.(*OpenShiftClusterSpec); ok && len(c.Nodes) > 0 {
				c.Networking = clusterRanges(c.Networking, infra.installNetworks[c.Nodes[0].MachineRef].ip.BitLen())
			}
		}
	}
	dependencyErr := g.validateDependencies(infra)
	if err := errors.Join(dependencyErr, infra.validateAddressRanges(g.ranges), g.validateRoutes()); err != nil {
		return nil, err
	}
	bindings, err := g.deliveryOrder()
	if err != nil {
		return nil, err
	}
	slices.Sort(g.emptySelections)
	result := &Dependencies{routes: g.routes, ImageSources: infra.imageSources, EmptySelections: g.emptySelections, Bindings: bindings, Needs: g.edges, Runs: map[string]Run{}}
	for _, r := range g.runs {
		result.Runs[r.id()] = Run{r.target, r.spec, r.addon}
	}
	return result, nil
}

type bindingRun struct {
	inputSources map[string]string
	name         string
	target       Object
	spec         AddonBindingSpec
	addon        *AddonSpec
	needs        []*bindingRun
}

func (r *bindingRun) inputPath(group, name string) string {
	if group == "" {
		return "spec.inputs"
	}
	return fmt.Sprintf("%s.%s[%q]", r.inputSources[name], group, name)
}

func (r *bindingRun) problem(field string, err error) *ObjectProblem {
	return &ObjectProblem{Identity: "AddonBinding/" + r.name, Field: field, Cause: fmt.Errorf("on %s: %w", r.target.Identity(), err)}
}

func (r *bindingRun) id() string {
	return r.plan().ID()
}

type bindingGraph struct {
	routes          deliveryRoutes
	emptySelections []string
	edges           map[string][]string
	order           []string
	objects         []Object
	index           map[string]Object
	runs            []*bindingRun
	byName          map[string][]*bindingRun
	packages        map[string]*AddonSpec
	capabilities    map[capabilityKey][]*bindingRun
	ranges          []rangeClaim
}

type capabilityKey struct{ target, name string }

// Record empty object selectors separately from missing explicit targets and CLI scope.
func (g *bindingGraph) selectFor(path string, candidates []Object, set TargetSet) ([]Object, error) {
	matches, err := selectTargets(candidates, set)
	if err == nil && set.Selector != nil && len(matches) == 0 {
		g.emptySelections = append(g.emptySelections, path)
	}
	return matches, err
}

func selectTargets(objects []Object, set TargetSet) ([]Object, error) {
	var targets []Object
	for _, o := range objects {
		if set.Matches(o) {
			targets = append(targets, o)
		}
	}
	if len(targets) < len(set.Names) {
		return nil, fmt.Errorf("unresolved %s target", set.Kind)
	}
	return targets, nil
}

// Overlay one input at a time, including changes of source. Never mutate
// shared defaults or merge the contents of a list or open map.
func (b *BindingInputs) overlay(next BindingInputs, sources map[string]string, path string) {
	for _, keys := range []iter.Seq[string]{maps.Keys(next.Values), maps.Keys(next.Objects), maps.Keys(next.Secrets), maps.Keys(next.From)} {
		for key := range keys {
			sources[key] = path
			delete(b.Values, key)
			delete(b.Objects, key)
			delete(b.Secrets, key)
			delete(b.From, key)
		}
	}
	maps.Copy(b.Values, next.Values)
	maps.Copy(b.Objects, next.Objects)
	maps.Copy(b.Secrets, next.Secrets)
	maps.Copy(b.From, next.From)
}

func effectiveBinding(b AddonBindingSpec, target Object) (AddonBindingSpec, map[string]string) {
	sources := map[string]string{}
	in := &BindingInputs{Values: map[string]any{}, Objects: map[string]string{}, Secrets: map[string]string{}, From: map[string]BindingOutput{}}
	if b.Inputs != nil {
		in.overlay(*b.Inputs, sources, "spec.inputs")
	}
	for i, ov := range b.Overrides {
		if (TargetSet{target.Kind, ov.Targets.Names, ov.Targets.Selector}).Matches(target) {
			in.overlay(ov.Inputs, sources, fmt.Sprintf("spec.overrides[%d].inputs", i))
		}
	}
	b.Inputs = in
	b.Overrides = nil
	return b, sources
}

func expandBindings(objects, packages []Object) (*bindingGraph, error) {
	catalog := map[AddonRef]*AddonSpec{}
	for _, o := range packages {
		if a, ok := o.Spec.(*AddonSpec); ok {
			ref := AddonRef{Name: o.Metadata.Name, Version: a.Version}
			if catalog[ref] != nil {
				return nil, fmt.Errorf("%s: duplicate package version", o.Identity())
			}
			catalog[ref] = a
		}
	}
	g := &bindingGraph{
		objects:      objects,
		index:        objectIndex(objects),
		byName:       map[string][]*bindingRun{},
		packages:     map[string]*AddonSpec{},
		capabilities: map[capabilityKey][]*bindingRun{},
	}
	var problems []error
	seen := map[string]bool{}
	for _, o := range objects {
		b, ok := o.Spec.(*AddonBindingSpec)
		if !ok {
			continue
		}
		report := func(field string, err error) {
			problems = append(problems, &ObjectProblem{Identity: o.Identity(), Field: field, Cause: err})
		}
		a := catalog[b.Addon]
		if a == nil || a.Target.Kind != b.Targets.Kind {
			report("spec.addon", errors.New("missing package version or wrong target kind"))
			continue
		}
		g.packages[o.Metadata.Name] = a
		targets, err := g.selectFor(o.Identity()+" spec.targets", objects, b.Targets)
		if err != nil {
			report("spec.targets", err)
			continue
		}
		if err := a.checkPlacement(*b); err != nil {
			report("", err)
			continue
		}
		if git := b.GitOps; git != nil {
			if _, ok := lookup[GitRepositorySpec](g.index, GitRepository, git.RepositoryRef); !ok {
				report("spec.gitOps.repositoryRef", errors.New("missing repository"))
			}
		}
		if deps := b.DependsOn; deps != nil {
			for _, refs := range [][]string{deps.SameTargetRefs, deps.AllTargetRefs} {
				for _, name := range refs {
					if _, ok := lookup[AddonBindingSpec](g.index, AddonBinding, name); !ok {
						report("spec.dependsOn", fmt.Errorf("unknown prerequisite %s", name))
					}
				}
			}
		}
		for i, ov := range b.Overrides {
			path := fmt.Sprintf("%s spec.overrides[%d].targets", o.Identity(), i)
			if _, err := g.selectFor(path, targets, TargetSet{b.Targets.Kind, ov.Targets.Names, ov.Targets.Selector}); err != nil {
				report(fmt.Sprintf("spec.overrides[%d].targets", i), fmt.Errorf("unselected target: %w", err))
			}
		}
		for _, target := range targets {
			if role := a.Target.HubRole; role != "" && !hasHubRole(objects, target.Metadata.Name, role) {
				report("spec.targets", fmt.Errorf("%s must be a declared %s Fleet hub with no conflicting role", target.Identity(), role))
				continue
			}
			if m, ok := target.Spec.(*MachineSpec); ok && m.OS.Uninstalled != nil {
				report("spec.targets", fmt.Errorf("uninstalled target %s cannot run add-ons", target.Identity()))
				continue
			}
			r := &bindingRun{name: o.Metadata.Name, target: target, addon: a}
			r.spec, r.inputSources = effectiveBinding(*b, target)
			before := len(problems)
			a.checkInputs(r.spec, func(group, name string, err error) {
				p := r.problem(r.inputPath(group, name), err)
				p.Code = "bindings.invalid"
				problems = append(problems, p)
			})
			if len(problems) != before {
				continue
			}
			key := b.Addon.Name + "/" + target.Identity()
			if seen[key] && (a.Repeatable == nil || !*a.Repeatable) {
				problems = append(problems, r.problem("spec.addon", errors.New("duplicate non-repeatable add-on")))
				continue
			}
			seen[key] = true
			g.runs = append(g.runs, r)
			g.byName[r.name] = append(g.byName[r.name], r)
			for _, d := range a.Delivers {
				k := capabilityKey{target.Identity(), d.Capability}
				g.capabilities[k] = append(g.capabilities[k], r)
			}
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	return g, nil
}

func isAuthority(s *SecretSpec) bool {
	return s.Generate != nil && s.Generate.Authority != nil && *s.Generate.Authority
}

func (g *bindingGraph) checkAuthorities(s *SecretSpec) error {
	if s.Generate == nil {
		return nil
	}
	refs := s.Generate.AuthorityRefs
	if ref := s.Generate.IssuerRef; ref != nil {
		refs = []string{*ref}
	}
	for i, ref := range refs {
		ca, ok := lookup[SecretSpec](g.index, Secret, ref)
		if !ok || !isAuthority(ca) || slices.Contains(refs[:i], ref) {
			return errors.New("expected distinct certificate authorities")
		}
	}
	return nil
}

func (g *bindingGraph) link(r *bindingRun) error {
	var problems []error
	report := func(field, code string, err error) {
		p := r.problem(field, err)
		p.Code = code
		problems = append(problems, p)
	}
	inputs := r.spec.Inputs
	declared := r.addon.declaredInputs()
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		d := declared[name]
		if ref, ok := inputs.Objects[name]; ok {
			if _, ok := g.index[string(d.objectKind)+"/"+ref]; !ok {
				report(r.inputPath("objects", name), "input.unknown-reference", fmt.Errorf("missing %s for input %s", d.objectKind, name))
			}
		}
		if ref, ok := inputs.Secrets[name]; ok {
			s, ok := lookup[SecretSpec](g.index, Secret, ref)
			if !ok || s.Type != d.typ || isAuthority(s) || s.Generate != nil && r.addon.SecretPolicy(name) == "prompt" || !slices.Equal(slices.Sorted(slices.Values(s.Parts)), slices.Sorted(slices.Values(d.parts))) {
				report(r.inputPath("secrets", name), "secrets.invalid", fmt.Errorf("incompatible Secret for input %s", name))
			}
		}
		if d.typ == "networkAttachments" {
			field := r.inputPath("values", name)
			if _, indirect := inputs.From[name]; indirect {
				report(field, "bindings.invalid", errors.New("networkAttachments require explicit network references"))
			} else if v, ok := inputs.Values[name]; ok {
				values, err := g.resolveAttachments(r, field, v.([]any))
				if err != nil {
					report(field, "bindings.invalid", err)
				} else {
					inputs.Values[name] = values
				}
			}
		}
		if d.typ == "addressPools" {
			field := r.inputPath("values", name)
			if _, indirect := inputs.From[name]; indirect {
				report(field, "bindings.invalid", errors.New("addressPools require explicit values"))
			} else if v, ok := inputs.Values[name]; ok {
				if err := g.resolvePools(r, field, v.([]any)); err != nil {
					report(field, "bindings.invalid", err)
				}
			}
		}
		if v, ok := inputs.Values[name]; ok && d.typ == "addressRanges" {
			g.ranges = append(g.ranges, rangeClaim{binding: r.name, field: r.inputPath("values", name), target: r.target, values: v.([]any)})
		}
	}
	same := func(name string) *bindingRun {
		for _, p := range g.byName[name] {
			if p.target.Identity() == r.target.Identity() {
				r.needs = append(r.needs, p)
				return p
			}
		}
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(inputs.From)) {
		from := inputs.From[name]
		p := same(from.BindingRef)
		if p == nil {
			report(r.inputPath("from", name)+".bindingRef", "bindings.invalid", fmt.Errorf("missing same-target producer for %s", name))
			continue
		}
		if err := r.addon.CheckOutput(name, *p.addon, from.OutputRef); err != nil {
			report(r.inputPath("from", name)+".outputRef", "bindings.invalid", fmt.Errorf("input %s: %w", name, err))
		}
	}
	if deps := r.spec.DependsOn; deps != nil {
		for i, ref := range deps.SameTargetRefs {
			if same(ref) == nil {
				report(fmt.Sprintf("spec.dependsOn.sameTargetRefs[%d]", i), "bindings.invalid", fmt.Errorf("missing same-target prerequisite %s", ref))
			}
		}
		for i, ref := range deps.AllTargetRefs {
			if len(g.byName[ref]) == 0 {
				report(fmt.Sprintf("spec.dependsOn.allTargetRefs[%d]", i), "bindings.invalid", fmt.Errorf("empty prerequisite %s", ref))
			}
			r.needs = append(r.needs, g.byName[ref]...)
		}
	}
	for _, req := range r.addon.Requires {
		field := "spec.targets"
		targets := []string{r.target.Identity()}
		if name := req.OnInput; name != "" {
			field = r.inputPath("objects", name)
			targets[0] = string(declared[name].objectKind) + "/" + inputs.Objects[name]
			if _, ok := g.index[targets[0]]; !ok {
				continue
			}
		}
		if req.OnFleet != "" {
			fleet, ok := r.target.Spec.(*FleetSpec)
			if !ok {
				return errors.New("onFleet requires a Fleet")
			}
			targets = []string{fleet.HubIdentity()}
			if req.OnFleet == "members" {
				targets = nil
				for _, name := range fleet.MemberNames(g.objects) {
					targets = append(targets, ClusterRefKind.ID(name))
				}
				if len(targets) == 0 {
					report(field, "bindings.not-delivered", fmt.Errorf("missing Fleet members for capability %s", req.Capability))
				}
			}
		}
		for _, target := range targets {
			providers := g.capabilities[capabilityKey{target, req.Capability}]
			if len(providers) == 0 {
				report(field, "bindings.not-delivered", fmt.Errorf("missing capability %s on %s", req.Capability, target))
			}
			r.needs = append(r.needs, providers...)
		}
	}
	return errors.Join(problems...)
}

// Installation prerequisites cross the target boundary. A VM cannot be
// created until its hosting cluster and required capabilities are ready.
// Git delivery itself follows the separate bootstrap and adoption stages.
func (g *bindingGraph) validateDependencies(infra *infrastructure) error {
	var problems []error
	edges := map[string][]string{}
	for _, r := range g.runs {
		if err := g.link(r); err != nil {
			problems = append(problems, err)
			continue
		}
		deps := []string{r.target.Identity()}
		for _, p := range r.needs {
			deps = append(deps, p.id())
		}
		declared := r.addon.declaredInputs()
		for _, name := range slices.Sorted(maps.Keys(r.spec.Inputs.Objects)) {
			deps = append(deps, string(declared[name].objectKind)+"/"+r.spec.Inputs.Objects[name])
		}
		for _, ref := range r.spec.Inputs.Secrets {
			deps = append(deps, "Secret/"+ref)
		}
		edges[r.id()] = deps
	}
	for _, o := range g.objects {
		key := o.Identity()
		switch s := o.Spec.(type) {
		case *SecretSpec:
			if err := g.checkAuthorities(s); err != nil {
				problems = append(problems, &ObjectProblem{Identity: key, Cause: err})
			}
		case *MachineSpec:
			if h := s.Hardware; h != nil {
				if h.HostRef != "" {
					edges[key] = []string{"BareMetalHost/" + h.HostRef}
				} else {
					edges[key] = []string{"MachineProvider/" + h.ProviderRef}
				}
			}
		case MemberMachiner:
			for _, name := range s.MemberMachines() {
				edges[key] = append(edges[key], "Machine/"+name)
			}
		case *CephObjectBucketSpec:
			edges[key] = []string{"CephObjectGateway/" + s.ObjectGatewayRef, "CephObjectUser/" + s.OwnerRef}
		case *CephObjectUserSpec:
			edges[key] = []string{"CephObjectGateway/" + s.ObjectGatewayRef}
		case *CephFilesystemSpec:
			edges[key] = []string{"CephCluster/" + s.ClusterRef, "CephPool/" + s.MetadataPoolRef, "CephPool/" + s.DefaultDataPoolRef}
			for _, pool := range s.AdditionalDataPoolRefs {
				edges[key] = append(edges[key], "CephPool/"+pool)
			}
		case *FleetSpec:
			edges[key] = []string{s.HubIdentity()}
		case *MachineProviderSpec:
			if host := s.KubeVirt; host != nil && host.HostClusterRef != "" {
				target := ClusterRefKind.ID(host.HostClusterRef)
				edges[key] = []string{target}
				for _, required := range host.Requires {
					providers := g.capabilities[capabilityKey{target, required}]
					if len(providers) == 0 {
						problems = append(problems, &ObjectProblem{Identity: key, Field: "spec.kubevirt.requires", Cause: fmt.Errorf("missing host capability %s", required)})
					}
					for _, p := range providers {
						edges[key] = append(edges[key], p.id())
					}
				}
			}
		case CephMember:
			edges[key] = []string{"CephCluster/" + s.CephClusterRef()}
		}
	}
	for _, o := range g.objects {
		if o.Kind != AddonBinding {
			edges[o.Identity()] = append(edges[o.Identity()], infra.prerequisites(o)...)
		}
	}
	if err := g.installationOrder(edges); err != nil {
		problems = append(problems, err)
	}
	for key, deps := range edges {
		slices.Sort(deps)
		edges[key] = slices.Compact(deps)
	}
	g.edges = edges
	return errors.Join(errors.Join(problems...), g.checkMirrorWriters(), g.checkOrder())
}

func (g *bindingGraph) checkOrder() error {
	var path []string
	var problems []error
	active, done := map[string]int{}, map[string]bool{}
	var visit func(string)
	visit = func(node string) {
		if done[node] {
			return
		}
		if start, ok := active[node]; ok {
			cycle := append(slices.Clone(path[start:]), node)
			problems = append(problems, &DependencyCycle{Nodes: cycle})
			return
		}
		active[node] = len(path)
		path = append(path, node)
		for _, parent := range g.edges[node] {
			visit(parent)
		}
		path = path[:len(path)-1]
		delete(active, node)
		done[node] = true
		g.order = append(g.order, node)
	}
	for _, node := range slices.Sorted(maps.Keys(g.edges)) {
		visit(node)
	}
	if len(problems) > 0 {
		g.order = nil
	}
	return errors.Join(problems...)
}

// DependencyCycle lists only resolved object and binding identities.
type DependencyCycle struct{ Nodes []string }

func (e *DependencyCycle) Error() string { return "dependency cycle: " + strings.Join(e.Nodes, " -> ") }
