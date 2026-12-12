package v1alpha1

import (
	"errors"
	"io/fs"
	"iter"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

type GitServerSpec struct {
	Managed ManagedGitServer `json:"managed"`
}
type ManagedGitServer struct {
	AddonBindingRef string `json:"addonBindingRef"`
	URL             string `json:"url"`
}

func (s GitServerSpec) validate() error {
	u, err := url.Parse(s.Managed.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !validName(s.Managed.AddonBindingRef) {
		return errors.New("expected a binding and credential-free HTTPS address")
	}
	return nil
}

type GitRepositorySpec struct {
	Description string    `json:"description,omitempty"`
	ServerRef   string    `json:"serverRef"`
	Project     string    `json:"project"`
	Branch      string    `json:"branch,omitempty"`
	SyncBack    *SyncBack `json:"syncBack,omitempty"`
}
type SyncBack struct {
	Interval string `json:"interval,omitempty"`
}

func (s GitRepositorySpec) validate() error {
	if !validName(s.ServerRef) || !relativePath(s.Project) {
		return errors.New("invalid server reference or project path")
	}
	if s.SyncBack != nil && s.SyncBack.Interval != "" && !positiveDuration(s.SyncBack.Interval) {
		return errors.New("invalid sync interval")
	}
	return nil
}

func positiveDuration(value string) bool {
	d, err := time.ParseDuration(value)
	return err == nil && d > 0
}
func relativePath(path string) bool {
	return fs.ValidPath(path) && path != "." && !strings.ContainsAny(path, "\\\x00")
}

type GitOpsEngineSpec struct {
	Managed ManagedEngine `json:"managed"`
}
type ManagedEngine struct {
	AddonBindingRef string `json:"addonBindingRef"`
}

func (s GitOpsEngineSpec) validate() error {
	if !validName(s.Managed.AddonBindingRef) {
		return errors.New("invalid engine binding reference")
	}
	return nil
}

type GitOpsBindingSpec struct {
	RepositoryRef string        `json:"repositoryRef"`
	EngineRef     string        `json:"engineRef"`
	Destination   TargetSet     `json:"destination"`
	Access        ProjectAccess `json:"access" explicit:"*"`
	SyncPolicy    SyncPolicy    `json:"syncPolicy"`
}
type SyncPolicy struct {
	SelfHeal bool `json:"selfHeal"`
	Prune    bool `json:"prune"`
}
type ProjectAccess struct {
	Admin      *bool          `json:"admin,omitempty"`
	Namespaces []string       `json:"namespaces,omitzero"`
	Kinds      []ResourceKind `json:"kinds,omitzero"`
}
type ResourceKind struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
}

func (s GitOpsBindingSpec) validate() error {
	if s.RepositoryRef == Blueprint || !validName(s.RepositoryRef) || !validName(s.EngineRef) {
		return errors.New("expected a layer and engine reference")
	}
	if s.Destination.Kind != OpenShiftCluster && s.Destination.Kind != Fleet {
		return errors.New("invalid destination kind")
	}
	return nil
}

var resourceKindName = regexp.MustCompile("^[A-Za-z][A-Za-z0-9]*$")

// The API checks the shape of a grant. Admission still requires the actual
// API discovery, rendered resources and effective project policy.
func (a ProjectAccess) validate() error {
	if a.Admin != nil {
		if !*a.Admin || a.Namespaces != nil || a.Kinds != nil {
			return errors.New("admin must be true and exclusive")
		}
		return nil
	}
	if len(a.Namespaces) == 0 || len(a.Kinds) == 0 {
		return errors.New("a delegated grant needs namespaces and resource kinds")
	}
	for _, ns := range a.Namespaces {
		if !validName(ns) || ns == "openshift" || strings.HasPrefix(ns, "openshift-") || strings.HasPrefix(ns, "kube-") {
			return errors.New("invalid or privileged namespace")
		}
	}
	for _, resource := range a.Kinds {
		if !validDomain(resource.Group) || !resourceKindName.MatchString(resource.Kind) || resource.Group == "rbac.authorization.k8s.io" || resource.Group == "argoproj.io" || resource.Group == "core" && resource.Kind == "Namespace" {
			return errors.New("invalid or administrative resource grant")
		}
	}
	return nil
}

type FleetSpec struct {
	Hubs    FleetHubs  `json:"hubs"`
	Members *Selection `json:"members,omitempty"`
}
type FleetHubs struct {
	ActiveClusterRef   string   `json:"activeClusterRef"`
	PassiveClusterRefs []string `json:"passiveClusterRefs,omitzero"`
}

func (h FleetHubs) validate() error {
	names := append(slices.Clone(h.PassiveClusterRefs), h.ActiveClusterRef)
	return Selection{Names: names}.validate()
}

type AddonRef struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func (r AddonRef) validate() error {
	if !validName(r.Name) || r.Version == "" {
		return errors.New("invalid package name or version")
	}
	return nil
}

type AddonBindingSpec struct {
	Addon        AddonRef          `json:"addon"`
	Targets      TargetSet         `json:"targets"`
	GitOps       *GitPlacement     `json:"gitOps,omitempty"`
	Inputs       *BindingInputs    `json:"inputs,omitempty"`
	Overrides    []BindingOverride `json:"overrides,omitzero"`
	AfterRefs    []string          `json:"afterRefs,omitzero"`
	AfterAllRefs []string          `json:"afterAllRefs,omitzero"`
}

type GitPlacement struct {
	RepositoryRef string `json:"repositoryRef"`
	Path          string `json:"path,omitempty"`
	PerCluster    *bool  `json:"perCluster,omitempty"`
}
type BindingInputs struct {
	Values  map[string]any           `json:"values,omitzero"`
	Objects map[string]string        `json:"objects,omitzero"`
	Secrets map[string]string        `json:"secrets,omitzero"`
	From    map[string]BindingOutput `json:"from,omitzero"`
}

func (b BindingInputs) validate() error {
	seen := map[string]bool{}
	for _, keys := range []iter.Seq[string]{maps.Keys(b.Values), maps.Keys(b.Objects), maps.Keys(b.Secrets), maps.Keys(b.From)} {
		for key := range keys {
			if key == "" || seen[key] {
				return errors.New("empty or duplicate binding input name")
			}
			seen[key] = true
		}
	}
	for _, group := range []map[string]string{b.Objects, b.Secrets} {
		for _, ref := range group {
			if !validName(ref) {
				return errors.New("invalid input reference")
			}
		}
	}
	return nil
}

type BindingOutput struct {
	BindingRef string `json:"bindingRef"`
	Output     string `json:"output"`
}

func (s BindingOutput) validate() error {
	if !validName(s.BindingRef) || s.Output == "" {
		return errors.New("invalid output reference")
	}
	return nil
}

type BindingOverride struct {
	Targets Selection     `json:"targets"`
	Inputs  BindingInputs `json:"inputs"`
}

func (s AddonBindingSpec) validate() error {
	switch s.Targets.Kind {
	case OpenShiftCluster, CephCluster, Machine, Fleet:
	default:
		return errors.New("invalid add-on target")
	}
	if p := s.GitOps; p != nil {
		if !validName(p.RepositoryRef) || p.RepositoryRef == Blueprint {
			return errors.New("a GitOps layer is required")
		}
		if p.Path != "" && (!relativePath(p.Path) || strings.Split(p.Path, "/")[0] == "argocd") || p.Path == "" && p.PerCluster != nil {
			return errors.New("invalid GitOps path")
		}
	}
	seen := map[string]bool{}
	for _, refs := range [][]string{s.AfterRefs, s.AfterAllRefs} {
		for _, ref := range refs {
			if !validName(ref) || seen[ref] {
				return errors.New("duplicate or invalid ordering reference")
			}
			seen[ref] = true
		}
	}
	return nil
}

type AddonContentSpec struct {
	Addon AddonRef      `json:"addon"`
	Steps []ContentStep `json:"steps"`
}
type ContentStep struct {
	Name     string `json:"name"`
	Renderer string `json:"renderer" enum:"kustomize,helm"`
}

func (s AddonContentSpec) validate() error {
	seen := map[string]bool{}
	for _, step := range s.Steps {
		if !validName(step.Name) || seen[step.Name] {
			return errors.New("invalid or duplicate content step name")
		}
		seen[step.Name] = true
	}
	return nil
}

type ReleasePathSpec struct {
	Steps []ReleaseStep `json:"steps"`
}
type ReleaseStep struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Channel string `json:"channel"`
	Image   string `json:"image,omitempty"`
}

func (s ReleasePathSpec) validate() error {
	if len(s.Steps) == 0 {
		return errors.New("missing release steps")
	}
	for i, step := range s.Steps {
		if i > 0 && step.From != s.Steps[i-1].To {
			return errors.New("disconnected release steps")
		}
		if step.Channel == "" || !releaseNumber.MatchString(step.From) || !releaseNumber.MatchString(step.To) || !advances(step.From, step.To) {
			return errors.New("expected an advancing release and a channel")
		}
	}
	return nil
}

// CheckEndpoints checks the selected input and Git versions. The vendor's
// current support and image evidence are separate execution prerequisites.
func (s ReleasePathSpec) CheckEndpoints(input, target, channel string) error {
	if err := s.validate(); err != nil {
		return err
	}
	last := s.Steps[len(s.Steps)-1]
	if s.Steps[0].From != input || last.To != target || last.Channel != channel {
		return errors.New("release route does not connect the selected endpoints")
	}
	return nil
}

// Canonical decimal components compare by length, then lexically, without overflow.
func advances(from, to string) bool {
	a, b := strings.Split(from, "."), strings.Split(to, ".")
	for i, x := range a {
		if len(x) != len(b[i]) {
			return len(x) < len(b[i])
		}
		if x != b[i] {
			return x < b[i]
		}
	}
	return false
}
