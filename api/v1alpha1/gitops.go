package v1alpha1

import (
	"errors"
	"io/fs"
	"iter"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type GitServerSpec struct {
	Managed  *ManagedGitServer  `json:"managed,omitempty" explicit:"*"`
	External *ExternalGitServer `json:"external,omitempty" explicit:"*"`
}
type ManagedGitServer struct {
	Namespace          string `json:"namespace"`
	ManagementTokenRef string `json:"managementTokenRef"`
	AddonBindingRef    string `json:"addonBindingRef"`
	URL                string `json:"url"`
}

type ExternalGitServer struct {
	URL                 string `json:"url"`
	ReadCredentialsRef  string `json:"readCredentialsRef"`
	WriteCredentialsRef string `json:"writeCredentialsRef"`
	TrustBundleRef      string `json:"trustBundleRef,omitempty"`
}

func (s GitServerSpec) validate() error {
	if !exactlyOne(s.Managed != nil, s.External != nil) {
		return errors.New("expected one managed or external Git server")
	}
	var endpoint string
	if m := s.Managed; m != nil {
		if !validName(m.Namespace) || !validName(m.ManagementTokenRef) {
			return errors.New("expected a top-level namespace and a management token reference")
		}
		if !validName(m.AddonBindingRef) {
			return errors.New("expected a managed Git server binding")
		}
		endpoint = m.URL
	} else {
		e := s.External
		if !validName(e.ReadCredentialsRef) || !validName(e.WriteCredentialsRef) || e.ReadCredentialsRef == e.WriteCredentialsRef || e.TrustBundleRef != "" && !validName(e.TrustBundleRef) {
			return errors.New("expected distinct read and write credentials and a valid optional trust bundle")
		}
		endpoint = e.URL
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(endpoint, "?#%") ||
		strings.HasSuffix(u.Host, ":") ||
		u.Path != "" && u.Path != "/" && !gitPath(strings.TrimPrefix(strings.TrimSuffix(u.Path, "/"), "/")) {
		return errors.New("expected a credential-free HTTPS address")
	}
	if s.Managed != nil && u.Path != "" && u.Path != "/" {
		return errors.New("managed Git requires an HTTPS origin")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return errors.New("invalid Git server port")
		}
	}
	return nil
}

type GitRepositorySpec struct {
	Description string    `json:"description,omitempty"`
	ServerRef   string    `json:"serverRef"`
	Project     string    `json:"project" explicit:"*"`
	Branch      string    `json:"branch,omitempty"`
	SyncBack    *SyncBack `json:"syncBack,omitempty"`
}
type SyncBack struct {
	Interval string `json:"interval,omitempty"`
}

const StagingPrefix = "bootwright-stage-"

var reservedStage = regexp.MustCompile("^" + StagingPrefix + "[0-9a-f]{40}$")

func (s GitRepositorySpec) validate() error {
	if reservedStage.MatchString(s.Branch) {
		return violation{"spec.branch", "reserved staging branch"}
	}
	if !validName(s.ServerRef) || !gitPath(s.Project) {
		return errors.New("invalid server reference or project path")
	}
	if s.Branch != "" && !validGitBranch(s.Branch) {
		return violation{"spec.branch", "expected a Git branch name"}
	}
	if s.SyncBack != nil && s.SyncBack.Interval != "" && !positiveDuration(s.SyncBack.Interval) {
		return violation{"spec.syncBack.interval", "invalid sync interval"}
	}
	return nil
}

// A project is a literal URL path, never an encoded path or a query.
func gitPath(value string) bool {
	if !relativePath(value) || strings.ContainsAny(value, "?#%") || strings.IndexFunc(value, func(r rune) bool { return r <= 32 || r == 127 }) >= 0 {
		return false
	}
	for part := range strings.SplitSeq(value, "/") {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

// Admission runs without a controller or a Git executable. Layer creation
// also checks the completed ref with git check-ref-format.
func validGitBranch(name string) bool {
	if name == "HEAD" || strings.HasPrefix(name, "-") || strings.HasSuffix(name, ".") ||
		strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.ContainsAny(name, "~^:?*[\\") ||
		strings.IndexFunc(name, func(r rune) bool { return r <= 32 || r == 127 }) >= 0 {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func positiveDuration(value string) bool {
	d, err := time.ParseDuration(value)
	return err == nil && d > 0
}
func relativePath(path string) bool {
	return fs.ValidPath(path) && path != "." && !strings.ContainsAny(path, "\\\x00")
}

type GitOpsEngineSpec struct {
	Managed ManagedEngine `json:"managed" explicit:"*"`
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
	RepositoryRef      string        `json:"repositoryRef" explicit:"*"`
	EngineRef          string        `json:"engineRef" explicit:"*"`
	Destination        TargetSet     `json:"destination" explicit:"*"`
	Access             ProjectAccess `json:"access" explicit:"*"`
	InitialSyncPolicy  SyncPolicy    `json:"initialSyncPolicy"`
	ReadCredentialsRef string        `json:"readCredentialsRef,omitempty" explicit:"*"`
}
type SyncPolicy struct {
	SelfHeal bool `json:"selfHeal"`
	Prune    bool `json:"prune"`
}
type ProjectAccess struct {
	DefaultNamespace string         `json:"defaultNamespace,omitempty"`
	Admin            *bool          `json:"admin,omitempty"`
	Namespaces       []string       `json:"namespaces,omitzero"`
	Kinds            []ResourceKind `json:"kinds,omitzero"`
}
type ResourceKind struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
}

func (s GitOpsBindingSpec) validate() error {
	if s.RepositoryRef == Blueprint || !validName(s.RepositoryRef) || !validName(s.EngineRef) {
		return errors.New("expected a layer and engine reference")
	}
	if s.ReadCredentialsRef != "" && (!validName(s.ReadCredentialsRef) || !s.Destination.Kind.IsKubernetes() || len(s.Destination.Names) != 1) {
		return errors.New("a repository read credential needs exactly one named cluster")
	}
	if !slices.Contains(kubernetesTargetKinds, s.Destination.Kind) {
		return errors.New("invalid destination kind")
	}
	return nil
}

// DelegatedVersion returns the reviewed namespaced API for a resource.
// Unknown kinds, RBAC, credentials and cluster administration fail closed.
func (k ResourceKind) DelegatedVersion() string {
	group := k.Group
	if slices.Contains(delegatedKinds[group], k.Kind) {
		if group == "core" {
			return "v1"
		}
		return group + "/v1"
	}
	return ""
}

var delegatedKinds = map[string][]string{
	"core":               {"ConfigMap", "LimitRange", "PersistentVolumeClaim", "Pod", "ResourceQuota", "Service"},
	"apps":               {"Deployment", "StatefulSet", "DaemonSet", "ReplicaSet"},
	"batch":              {"Job", "CronJob"},
	"networking.k8s.io":  {"Ingress", "NetworkPolicy"},
	"policy":             {"PodDisruptionBudget"},
	"route.openshift.io": {"Route"},
}

func (a ProjectAccess) validate() error {
	if a.Admin != nil {
		if !*a.Admin || a.DefaultNamespace != "" || a.Namespaces != nil || a.Kinds != nil {
			return errors.New("admin must be true and exclusive")
		}
		return nil
	}
	if len(a.Namespaces) == 0 || len(a.Kinds) == 0 {
		return errors.New("a delegated grant needs namespaces and resource kinds")
	}
	if (len(a.Namespaces) > 1 || a.DefaultNamespace != "") && !slices.Contains(a.Namespaces, a.DefaultNamespace) {
		return errors.New("defaultNamespace must select a granted namespace")
	}
	for i, ns := range a.Namespaces {
		if slices.Contains(a.Namespaces[:i], ns) {
			return errors.New("repeated namespace")
		}
		if !validName(ns) || ns == "openshift" || strings.HasPrefix(ns, "openshift-") || strings.HasPrefix(ns, "kube-") {
			return errors.New("invalid or privileged namespace")
		}
	}
	for i, resource := range a.Kinds {
		if slices.Contains(a.Kinds[:i], resource) {
			return errors.New("repeated resource grant")
		}
		if resource.DelegatedVersion() == "" {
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
	Addon            AddonRef                   `json:"addon" explicit:"*"`
	Targets          TargetSet                  `json:"targets" explicit:"*"`
	GitOps           *GitPlacement              `json:"gitOps,omitempty" explicit:"*"`
	Direct           *DirectPlacement           `json:"direct,omitempty" explicit:"*"`
	ExternalServices map[string]ExternalService `json:"externalServices,omitzero" explicit:"*"`
	Inputs           *BindingInputs             `json:"inputs,omitempty"`
	Overrides        []BindingOverride          `json:"overrides,omitzero"`
	DependsOn        *BindingDependencies       `json:"dependsOn,omitempty"`
}
type BindingDependencies struct {
	SameTargetRefs []string `json:"sameTargetRefs,omitzero"`
	AllTargetRefs  []string `json:"allTargetRefs,omitzero"`
}
type DirectPlacement struct {
	Access ProjectAccess `json:"access" explicit:"*"`
}
type ExternalService struct {
	Owner    string `json:"owner"`
	Recovery string `json:"recovery"`
}

type GitPlacement struct {
	RepositoryRef string `json:"repositoryRef" explicit:"*"`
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
	OutputRef  string `json:"outputRef"`
}

func (s BindingOutput) validate() error {
	if !validName(s.BindingRef) || s.OutputRef == "" {
		return errors.New("invalid output reference")
	}
	return nil
}

type BindingOverride struct {
	Targets Selection     `json:"targets"`
	Inputs  BindingInputs `json:"inputs"`
}

func (s AddonBindingSpec) validate() error {
	if !slices.Contains(bindingTargetKinds, s.Targets.Kind) {
		return errors.New("invalid add-on target")
	}
	if s.Direct != nil {
		if !s.Targets.Kind.IsKubernetes() || s.GitOps != nil {
			return errors.New("direct delivery requires a cluster and excludes gitOps")
		}
		if err := s.Direct.Access.validate(); err != nil {
			return err
		}
	}
	for name, service := range s.ExternalServices {
		if !validName(name) || strings.TrimSpace(service.Owner) == "" || strings.TrimSpace(service.Recovery) == "" {
			return errors.New("external service needs a valid name, owner and recovery procedure")
		}
	}
	if p := s.GitOps; p != nil {
		if !validName(p.RepositoryRef) || p.RepositoryRef == Blueprint {
			return errors.New("a GitOps layer is required")
		}
		if p.Path != "" && (!relativePath(p.Path) || strings.Split(p.Path, "/")[0] == strings.Split(EngineRoot, "/")[0]) || p.Path == "" && p.PerCluster != nil {
			return errors.New("invalid GitOps path")
		}
	}
	if s.DependsOn == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, refs := range [][]string{s.DependsOn.SameTargetRefs, s.DependsOn.AllTargetRefs} {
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
		target := OpenShiftRelease{Version: step.To, Channel: step.Channel}
		if !ValidReleaseNumber(step.From) || !target.ValidChannel() || !advances(step.From, step.To) {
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
