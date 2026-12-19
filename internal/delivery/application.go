package delivery

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/yamlformat"
)

// Entry is the first child to stage for a binding. Its branch is the
// eventual active branch. Activation still requires an approved revision.
type Entry struct {
	Repository, Path string
	child            application
}

type application struct {
	APIVersion string `json:"apiVersion" yaml:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Spec struct {
		Project string `json:"project"`
		Source  struct {
			RepoURL        string `json:"repoURL" yaml:"repoURL"`
			Path           string `json:"path"`
			TargetRevision string `json:"targetRevision" yaml:"targetRevision"`
		} `json:"source"`
		Destination struct {
			Server    string `json:"server"`
			Namespace string `json:"namespace,omitempty"`
		} `json:"destination"`
		SyncPolicy struct {
			Automated struct {
				SelfHeal *bool `json:"selfHeal" yaml:"selfHeal"`
				Prune    *bool `json:"prune"`
			} `json:"automated"`
			SyncOptions []string `json:"syncOptions,omitzero" yaml:"syncOptions"`
		} `json:"syncPolicy" yaml:"syncPolicy"`
	} `json:"spec"`
}

func (e Entry) YAML() ([]byte, error) {
	if e.child.Metadata.Namespace == "" {
		return nil, PendingInput
	}
	return yamlformat.Marshal(e.child)
}

// Check keeps Git's policy and compares the complete route. Unknown
// fields, a second source and additional YAML documents require review.
func (e Entry) Check(data []byte) error {
	if e.child.Metadata.Namespace == "" {
		return PendingInput
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	var actual application
	bad := errors.New("engine.application-file-added: invalid child or changed route")
	if d.Decode(&actual) != nil || d.Decode(new(any)) != io.EOF {
		return bad
	}
	want := e.child
	if actual.APIVersion != want.APIVersion || actual.Kind != want.Kind || actual.Metadata != want.Metadata || actual.Spec.Project != want.Spec.Project || actual.Spec.Source != want.Spec.Source || actual.Spec.Destination != want.Spec.Destination {
		return bad
	}
	policy := actual.Spec.SyncPolicy
	if policy.Automated.SelfHeal == nil || policy.Automated.Prune == nil || len(policy.SyncOptions) > 1 || len(policy.SyncOptions) == 1 && policy.SyncOptions[0] != "ServerSideApply=true" {
		return bad
	}
	return nil
}

type Entries map[string]Entry

// Use the complete blueprint, even for a scoped plan. Other targets
// can share a published branch with the selected cluster.
func (a Entries) CheckPaths(repo string, tree Layer) error {
	allowed := map[string]Entry{}
	for _, e := range a {
		if e.Repository == repo {
			allowed[e.Path] = e
		}
	}
	for _, file := range tree.paths {
		if !strings.HasPrefix(file, api.EngineRoot+"/") {
			continue
		}
		entry, ok := allowed[file]
		if !ok {
			return fmt.Errorf("engine.application-file-added: unbound entry in %s", repo)
		}
		if err := entry.Check(tree.files[file]); err != nil {
			return fmt.Errorf("%s/%s: %w", repo, file, err)
		}
	}
	return nil
}

func Applications(b *blueprint.Admission) (Entries, error) {
	index := map[string]api.Object{}
	for _, o := range b.Objects {
		index[o.Identity()] = o
	}
	// A host cluster may itself be a bootstrap prerequisite. Only
	// dependencies on the Git server's own cluster default to no self-heal.
	serverClusters := map[string]bool{}
	for _, o := range b.Objects {
		if server, ok := o.Spec.(*api.GitServerSpec); ok && server.Managed != nil {
			for _, binding := range b.Bindings {
				if binding.BindingRef == server.Managed.AddonBindingRef {
					serverClusters[binding.TargetName] = true
				}
			}
		}
	}
	result := Entries{}
	for _, binding := range b.Bindings {
		if binding.RepositoryRef == "" {
			continue
		}
		run := b.Runs[binding.ID()]
		cluster := run.ClusterName()
		id := b.GitOpsBindingID(cluster, binding.RepositoryRef)
		route, ok := index[id].Spec.(*api.GitOpsBindingSpec)
		if !ok || route.RepositoryRef != binding.RepositoryRef {
			return nil, errors.New("engine.invalid: missing application route")
		}
		repo, ok := index["GitRepository/"+binding.RepositoryRef].Spec.(*api.GitRepositorySpec)
		if !ok {
			return nil, errors.New("engine.invalid: missing Git repository")
		}
		server, ok := index["GitServer/"+repo.ServerRef].Spec.(*api.GitServerSpec)
		if !ok {
			return nil, errors.New("engine.invalid: missing Git server")
		}
		engine, ok := index["GitOpsEngine/"+route.EngineRef].Spec.(*api.GitOpsEngineSpec)
		if !ok {
			return nil, errors.New("engine.invalid: missing GitOps engine")
		}
		goal := api.BindingGoal{BindingRef: engine.Managed.AddonBindingRef, TargetKind: run.ClusterKind(), TargetName: cluster}
		namespace, err := EngineNamespace(b.Runs[b.RunID(goal)])
		if err != nil {
			return nil, err
		}
		folder := run.Binding.Addon.Name
		if repeat := run.Package.Repeatable; repeat != nil && *repeat {
			folder += "-" + binding.BindingRef
		}
		for _, step := range run.Package.Flow {
			if step.K8s == nil || step.K8s.ApplyBy == "bootwright" {
				continue
			}
			content, err := Prepare(b, binding, step)
			if err != nil && !errors.Is(err, PendingInput) {
				return nil, err
			}
			var a application
			a.APIVersion, a.Kind = "argoproj.io/v1alpha1", "Application"
			a.Metadata.Name, a.Metadata.Namespace = folder+"-"+step.Name, namespace
			a.Spec.Project = "layer-" + binding.RepositoryRef
			a.Spec.Source.RepoURL = api.GitProjectURL(server.BaseURL(), repo.Project)
			a.Spec.Source.Path, a.Spec.Source.TargetRevision = content.Path, repo.Branch
			a.Spec.Destination.Server = "https://kubernetes.default.svc"
			a.Spec.Destination.Namespace = route.Access.DefaultNamespace
			if len(route.Access.Namespaces) == 1 {
				a.Spec.Destination.Namespace = route.Access.Namespaces[0]
			}
			policy := route.InitialSyncPolicy
			if binding.Delivery == "bootstrap" && serverClusters[cluster] {
				policy.SelfHeal = false
			}
			if overrides := step.K8s.Sync; overrides != nil {
				if overrides.SelfHeal != nil {
					policy.SelfHeal = *overrides.SelfHeal
				}
				if overrides.Prune != nil {
					policy.Prune = *overrides.Prune
				}
				if overrides.ServerSideApply != nil && *overrides.ServerSideApply {
					a.Spec.SyncPolicy.SyncOptions = []string{"ServerSideApply=true"}
				}
			}
			a.Spec.SyncPolicy.Automated.SelfHeal = &policy.SelfHeal
			a.Spec.SyncPolicy.Automated.Prune = &policy.Prune
			result[binding.ID()+"/"+step.Name] = Entry{binding.RepositoryRef, api.EngineFilePath(cluster, a.Metadata.Name+".yaml"), a}
		}
	}
	return result, nil
}

var namespaceName = regexp.MustCompile("^[a-z0-9]([-a-z0-9]*[a-z0-9])?$")

func EngineNamespace(run api.Run) (string, error) {
	if run.Package != nil {
		for _, cap := range run.Package.Delivers {
			if cap.Capability != "gitOpsEngine" {
				continue
			}
			for _, out := range cap.Outputs {
				if out.Name != "namespace" {
					continue
				}
				var value string
				switch {
				case out.Value != nil:
					value = *out.Value
				case out.FromStep != nil:
					return "", nil
				case run.Binding.Inputs != nil:
					if _, pending := run.Binding.Inputs.From[out.InputRef]; pending {
						return "", nil
					}
					value, _ = run.Binding.Inputs.Values[out.InputRef].(string)
				}
				if len(value) <= 63 && namespaceName.MatchString(value) {
					return value, nil
				}
			}
		}
	}
	return "", errors.New("engine.invalid: invalid or missing engine namespace")
}
