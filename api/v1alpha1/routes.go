package v1alpha1

import (
	"errors"
	"fmt"
	"iter"
	"net/url"
	"slices"
	"strings"
)

// MemberNames resolves the same selection for package prerequisites and Helm inputs.
func (f FleetSpec) MemberNames(objects []Object) []string {
	if f.Members == nil {
		return nil
	}
	selection := TargetSet{Kind: OpenShiftCluster, Names: f.Members.Names, Selector: f.Members.Selector}
	var names []string
	for _, o := range objects {
		if selection.Matches(o) {
			names = append(names, o.Metadata.Name)
		}
	}
	slices.Sort(names)
	return names
}

// A Fleet runs at its active hub, but remains a distinct add-on target.
func clusterFor(target Object) string {
	if f, ok := target.Spec.(*FleetSpec); ok {
		return f.Hubs.ActiveClusterRef
	}
	return target.Metadata.Name
}

func (g *bindingGraph) checkFleet(id string, s *FleetSpec, members map[string]string) error {
	hubs := append(slices.Clone(s.Hubs.PassiveClusterRefs), s.Hubs.ActiveClusterRef)
	for _, hub := range hubs {
		for _, c := range []string{"fleetHub", "gitOpsEngine"} {
			if len(g.capabilities[capabilityKey{"OpenShiftCluster/" + hub, c}]) == 0 {
				return fmt.Errorf("missing %s on hub %s", c, hub)
			}
		}
	}
	if m := s.Members; m != nil {
		targets, err := g.selectFor(id+" spec.members", g.objects, TargetSet{OpenShiftCluster, m.Names, m.Selector})
		if err != nil {
			return err
		}
		for _, target := range targets {
			member := target.Metadata.Name
			if old := members[member]; old != "" && old != s.Hubs.ActiveClusterRef {
				return fmt.Errorf("conflicting hubs for member %s", member)
			}
			members[member] = s.Hubs.ActiveClusterRef
		}
	}
	return nil
}

// A GitOps route retains the selected object even when a Fleet resolves
// to a hub. Only admission matches selectors and decides which grant owns a pair.
type deliveryRoutes struct {
	byPair       map[routeKey]string
	destinations map[string][]Destination
}

type Destination struct {
	TargetID string
	Cluster  string
}

func (d *Dependencies) Destinations(bindingID string) iter.Seq[Destination] {
	return slices.Values(d.routes.destinations[bindingID])
}

// GitOpsBindingID returns the owning object identity, or "" for an unbound pair.
func (d *Dependencies) GitOpsBindingID(cluster, repository string) string {
	return d.routes.byPair[routeKey{cluster, repository}]
}

// ClusterName resolves an OpenShift or Fleet run to its delivery cluster.
func (r Run) ClusterName() string { return clusterFor(r.Target) }

type routeIndex struct {
	*bindingGraph
	engines           map[string]string
	grants            map[string]bool
	managedNamespaces map[string]string
	projects          map[string]bool
	names             map[string]bool
	folders           map[string][]string
}

type routeKey struct{ cluster, repo string }

func (g *bindingGraph) validateRoutes() error {
	g.routes = deliveryRoutes{byPair: map[routeKey]string{}, destinations: map[string][]Destination{}}
	v := routeIndex{
		bindingGraph:      g,
		engines:           map[string]string{},
		grants:            map[string]bool{},
		managedNamespaces: map[string]string{},
		projects:          map[string]bool{},
		names:             map[string]bool{},
		folders:           map[string][]string{},
	}
	var problems []error
	members := map[string]string{}
	for _, o := range g.objects {
		var err error
		switch s := o.Spec.(type) {
		case *FleetSpec:
			err = g.checkFleet(o.Identity(), s, members)
		case *GitOpsEngineSpec:
			err = v.engine(o.Metadata.Name, s)
		case *GitServerSpec:
			err = v.server(o.Metadata.Name, s)
		}
		if err != nil {
			problems = append(problems, &ObjectProblem{Identity: o.Identity(), Cause: err})
		}
	}
	if len(problems) > 0 {
		return errors.Join(problems...)
	}
	for _, o := range g.objects {
		var err error
		switch s := o.Spec.(type) {
		case *GitRepositorySpec:
			err = v.repository(s)
		case *GitOpsBindingSpec:
			err = v.route(o.Identity(), s)
		}
		if err != nil {
			problems = append(problems, &ObjectProblem{Identity: o.Identity(), Cause: err})
		}
	}
	if len(problems) > 0 {
		return errors.Join(problems...)
	}
	for _, r := range g.runs {
		if err := v.placement(r); err != nil {
			problems = append(problems, r.problem("spec.gitOps", err))
		}
	}
	return errors.Join(problems...)
}

func (a *AddonSpec) Provides(capability string) bool {
	return slices.ContainsFunc(a.Delivers, func(c Capability) bool { return c.Capability == capability })
}

func (v *routeIndex) engine(name string, s *GitOpsEngineSpec) error {
	ref := s.Managed.AddonBindingRef
	if a := v.packages[ref]; a == nil || !a.Provides("gitOpsEngine") || a.Target.Kind != OpenShiftCluster {
		return errors.New("missing or invalid engine binding")
	}
	for _, r := range v.byName[ref] {
		cluster := r.target.Metadata.Name
		if v.engines[cluster] != "" {
			return fmt.Errorf("invalid or duplicate engine on %s", cluster)
		}
		v.engines[cluster] = name
	}
	return nil
}

func (v *routeIndex) grant(name string) error {
	s, ok := lookup[SecretSpec](v.index, Secret, name)
	if !ok || (s.Type != "token" && s.Type != "usernamePassword") || v.grants[name] {
		return errors.New("expected a dedicated Git credential of type token or usernamePassword")
	}
	v.grants[name] = true
	return nil
}

func (v *routeIndex) server(name string, s *GitServerSpec) error {
	if e := s.External; e != nil {
		if e.TrustBundleRef != "" {
			b, ok := lookup[SecretSpec](v.index, Secret, e.TrustBundleRef)
			if !ok || b.Type != "caBundle" {
				return errors.New("expected a Git CA bundle")
			}
		}
		if err := v.grant(e.ReadCredentialsRef); err != nil {
			return err
		}
		return v.grant(e.WriteCredentialsRef)
	}
	runs := v.byName[s.Managed.AddonBindingRef]
	if len(runs) != 1 || runs[0].target.Kind != OpenShiftCluster || !runs[0].addon.Provides("gitServer") {
		return errors.New("managed Git needs one gitServer provider on one cluster")
	}
	r := runs[0]

	u, err := url.Parse(s.Managed.URL)
	// Typed producers were linked above. Their actual results need
	// the same comparison before the consumer can issue a write.
	_, produced := r.spec.Inputs.From["host"]
	if err != nil || !produced && r.spec.Inputs.Values["host"] != u.Hostname() {
		return errors.New("managed Git host differs from declared endpoint")
	}
	owner := s.Managed.ManagementTokenRef
	secret, ok := lookup[SecretSpec](v.index, Secret, owner)
	if !ok || secret.Type != "token" || secret.Generate != nil {
		return errors.New("managed Git requires a token Secret without spec.generate for the management credential")
	}
	for _, run := range v.runs {
		for _, ref := range run.spec.Inputs.Secrets {
			if ref == owner {
				return errors.New("Git management token cannot be an add-on input")
			}
		}
	}
	if err := v.grant(owner); err != nil {
		return err
	}
	v.managedNamespaces[name] = s.Managed.Namespace
	return nil
}

func (v *routeIndex) repository(s *GitRepositorySpec) error {
	server, ok := lookup[GitServerSpec](v.index, GitServer, s.ServerRef)
	if !ok {
		return errors.New("missing Git server")
	}
	if group := v.managedNamespaces[s.ServerRef]; group != "" && (!strings.HasPrefix(s.Project, group+"/") || strings.Count(s.Project, "/") != 1) {
		return errors.New("project outside managed namespace")
	}
	var endpoint string
	if server.External != nil {
		endpoint = server.External.URL
	} else {
		endpoint = server.Managed.URL
	}
	key := strings.ToLower(strings.TrimSuffix(endpoint, "/") + "/" + strings.TrimSuffix(s.Project, ".git"))
	if v.projects[key] {
		return errors.New("duplicate Git project")
	}
	v.projects[key] = true
	return nil
}

func (v *routeIndex) claim(cluster, name string) error {
	key := cluster + "/" + name
	if !validName(name) || v.names[key] {
		return fmt.Errorf("invalid or conflicting generated name on %s", cluster)
	}
	v.names[key] = true
	return nil
}

func (v *routeIndex) route(id string, s *GitOpsBindingSpec) error {
	repo, ok := lookup[GitRepositorySpec](v.index, GitRepository, s.RepositoryRef)
	if !ok {
		return errors.New("missing repository")
	}
	server, ok := lookup[GitServerSpec](v.index, GitServer, repo.ServerRef)
	if !ok {
		return errors.New("missing Git server")
	}
	if _, ok := lookup[GitOpsEngineSpec](v.index, GitOpsEngine, s.EngineRef); !ok {
		return errors.New("missing engine")
	}
	if server.External != nil {
		if err := v.grant(s.ReadCredentialsRef); err != nil {
			return err
		}
	} else if s.ReadCredentialsRef != "" {
		return errors.New("managed Git issues its own engine grants")
	}
	targets, err := v.selectFor(id+" spec.destination", v.objects, s.Destination)
	if err != nil {
		return err
	}
	for _, target := range targets {
		cluster := clusterFor(target)
		key := routeKey{cluster, s.RepositoryRef}
		if v.engines[cluster] != s.EngineRef || v.routes.byPair[key] != "" {
			return fmt.Errorf("missing engine or duplicate repository route on %s", cluster)
		}
		if err := v.claim(cluster, "root-"+s.RepositoryRef); err != nil {
			return err
		}
		if !validName("layer-" + s.RepositoryRef) {
			return errors.New("invalid layer project name")
		}
		v.routes.byPair[key] = id
		v.routes.destinations[id] = append(v.routes.destinations[id], Destination{TargetID: target.Identity(), Cluster: cluster})
	}
	return nil
}

func (v *routeIndex) placement(r *bindingRun) error {
	cluster := clusterFor(r.target)
	folder := r.spec.Addon.Name
	if repeat := r.addon.Repeatable; repeat != nil && *repeat {
		folder += "-" + r.name
	}
	if git := r.spec.GitOps; git != nil {
		if v.routes.byPair[routeKey{cluster, git.RepositoryRef}] == "" {
			return fmt.Errorf("no GitOps route to %s", cluster)
		}
		if v.byName[r.name][0] == r {
			path := folder
			if git.Path != "" {
				path = git.Path
			}
			for _, other := range v.folders[git.RepositoryRef] {
				if strings.HasPrefix(path+"/", other+"/") || strings.HasPrefix(other+"/", path+"/") {
					return errors.New("overlapping layer folders")
				}
			}
			v.folders[git.RepositoryRef] = append(v.folders[git.RepositoryRef], path)
		}
	}
	for _, step := range r.addon.Flow {
		if step.K8s != nil {
			if err := v.claim(cluster, folder+"-"+step.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasHubRole(objects []Object, name, role string) bool {
	found := false
	for _, o := range objects {
		f, ok := o.Spec.(*FleetSpec)
		if !ok {
			continue
		}
		if f.Hubs.ActiveClusterRef == name {
			if role != "active" {
				return false
			}
			found = true
		}
		if slices.Contains(f.Hubs.PassiveClusterRefs, name) {
			if role != "passive" {
				return false
			}
			found = true
		}
	}
	return found
}
