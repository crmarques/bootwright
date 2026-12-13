package v1alpha1

import (
	"strings"
	"testing"
)

// OBJECTS-13 through OBJECTS-19. Empty values and absent keys are distinct.
func TestTargetSelection(t *testing.T) {
	cluster := Object{Kind: OpenShiftCluster, Metadata: Metadata{Name: "workload", Labels: map[string]string{"role": "", "region": "east"}}}
	selected := TargetSet{Kind: OpenShiftCluster, Selector: &LabelSelector{
		MatchLabels: map[string]string{"role": ""},
		MatchExpressions: []LabelExpression{
			{Key: "region", Operator: "In", Values: []string{"east", "west"}},
			{Key: "role", Operator: "Exists"},
			{Key: "hub", Operator: "NotIn", Values: []string{"yes"}},
			{Key: "excluded", Operator: "DoesNotExist"},
		},
	}}
	if !selected.Matches(cluster) {
		t.Fatal("expected matching labels")
	}
	delete(cluster.Metadata.Labels, "role")
	if selected.Matches(cluster) {
		t.Fatal("missing label matched an empty value")
	}
	named := TargetSet{Kind: OpenShiftCluster, Names: []string{"workload"}}
	if !named.Matches(cluster) {
		t.Fatal("explicit name did not match")
	}
	cluster.Kind = CephCluster
	if named.Matches(cluster) {
		t.Fatal("selection crossed kinds")
	}
}

func TestGitOpsBindings(t *testing.T) {
	const start = `repositoryRef: platform
engineRef: local

destination:
  kind: OpenShiftCluster
  names:
    - east

initialSyncPolicy:
  prune: false
  selfHeal: true

`
	const delegated = `namespaces:
  - shop

kinds:
  - group: apps
    kind: Deployment`
	multi := strings.Replace(delegated, "shop", "shop\n  - bank", 1)
	for _, access := range []string{delegated, "admin: true", "defaultNamespace: bank\n\n" + multi} {
		if _, err := Decode(wire(GitOpsBinding, start+yamlField("access", access))); err != nil {
			t.Fatal(err)
		}
	}
	for _, access := range []string{
		"{}",
		"admin: false",
		multi,
		"defaultNamespace: other\n\n" + multi,
		"defaultNamespace: shop\n\nadmin: true",
		strings.Replace(delegated, "shop", "shop\n  - shop", 1),
		delegated + "\n\n  - group: apps\n    kind: Deployment",
		"admin: true\nnamespaces: []",
		"namespaces:\n  - shop",
		strings.Replace(delegated, "shop", "kube-system", 1),
		strings.Replace(delegated, "Deployment", "Depl?yment", 1),
		strings.Replace(delegated, "apps", "argoproj.io", 1),
	} {
		if _, err := Decode(wire(GitOpsBinding, start+yamlField("access", access))); err == nil {
			t.Errorf("invalid grant accepted %s", access)
		}
	}
	const names = "\n  names:\n    - east"
	for _, spec := range []string{
		strings.Replace(start, "platform", Blueprint, 1),
		strings.Replace(start, "false", "yes", 1),
		strings.Replace(start, names, "\n  selector: {}", 1),
		strings.Replace(start, names, names+"\n    - east", 1),
		strings.Replace(start, names, names+`

  selector:
    matchLabels:
      site: east`, 1),
	} {
		if _, err := Decode(wire(GitOpsBinding, spec+yamlField("access", delegated))); err == nil {
			t.Error("accepted invalid binding", spec)
		}
	}
}

// BINDINGS-8 applies separately to defaults and to each overriding entry.
func TestBindingInputGroupsAndContentPaths(t *testing.T) {
	const binding = `addon:
  name: app
  version: v1

targets:
  kind: Machine
  names:
    - one

`
	for _, end := range []string{
		`inputs:
  values:
    item: ok

  from:
    item:
      bindingRef: producer
      outputRef: name`,
		`overrides:
  - targets:
      names:
        - one
    inputs:
      values:
        item: ok

      from:
        item:
          bindingRef: producer
          outputRef: name`,
		`gitOps:
  repositoryRef: platform
  path: ../escape`,
		`gitOps:
  repositoryRef: platform
  path: argocd/admin`,
	} {
		if _, err := Decode(wire(AddonBinding, binding+end)); err == nil {
			t.Error("invalid source", end)
		}
	}
	const valid = `inputs:
  values:
    item: first

overrides:
  - targets:
      names:
        - one
    inputs:
      values:
        item: second`
	if _, err := Decode(wire(AddonBinding, binding+valid)); err != nil {
		t.Fatal(err)
	}
	const content = `addon:
  name: app
  version: v1

`
	const step = `- name: app
  renderer: helm`
	for _, steps := range []string{step + "\n\n" + step, strings.Replace(step, "app", "../admin", 1)} {
		if _, err := Decode(wire(AddonContent, content+yamlField("steps", steps))); err == nil {
			t.Fatal("invalid step folder accepted")
		}
	}
}

// OPENSHIFT-50. A channel can point ahead or use a custom graph.
func TestOpenShiftChannels(t *testing.T) {
	for _, tc := range []struct {
		channel string
		valid   bool
	}{
		{"stable-4.9", false}, {"eus-4.8", false}, {"stable-4.10", true},
		{"fast-4.11", true}, {"custom-4.8", true}, {"invalid channel", false},
	} {
		release := OpenShiftRelease{Version: "4.10.7", Channel: tc.channel}
		if release.ValidChannel() != tc.valid {
			t.Error(tc.channel)
		}
	}
}

// VERSIONS-8. A monotone route still needs the requested endpoints.
func TestReleasePath(t *testing.T) {
	const spec = `steps:
  - from: 4.9.8
    to: 4.9.10
    channel: stable-4.9

  - from: 4.9.10
    to: 4.10.1
    channel: stable-4.10`
	docs, err := Decode(wire(ReleasePath, spec))
	if err != nil {
		t.Fatal(err)
	}
	route := docs[0].Spec.(*ReleasePathSpec)
	if err := route.CheckEndpoints("4.9.8", "4.10.1", "stable-4.10"); err != nil {
		t.Fatal(err)
	}
	if route.CheckEndpoints("4.9.8", "4.10.2", "stable-4.10") == nil || route.CheckEndpoints("4.9.8", "4.10.1", "fast-4.10") == nil {
		t.Fatal("wrong target accepted")
	}
	for _, bad := range []string{
		strings.Replace(spec, "from: 4.9.10", "from: 4.9.11", 1),
		strings.Replace(spec, "to: 4.10.1", "to: 4.9.8", 1),
		strings.Replace(spec, "from: 4.9.8", "from: 4.9.08", 1),
		strings.Replace(spec, "stable-4.10", "stable-4.9", 1),
	} {
		if _, err := Decode(wire(ReleasePath, bad)); err == nil {
			t.Error("accepted invalid route", bad)
		}
	}
}

// GIT-56 and ENGINE-24 distinguish a controller credential from a grant
// dedicated to a single repository on a single engine.
func TestGitServerAndReadGrant(t *testing.T) {
	const external = `external:
  url: https://git.example.test
  readCredentialsRef: controller
  writeCredentialsRef: publisher
  trustBundleRef: ca`
	const managed = `managed:
  addonBindingRef: git-server
  namespace: platform
  managementTokenRef: gitlab-owner-token
  url: https://git.example.test`
	for _, spec := range []string{managed, external} {
		if _, err := Decode(wire(GitServer, spec)); err != nil {
			t.Fatal(err)
		}
	}
	for _, spec := range []string{
		managed + "\n\n" + external,
		strings.Replace(managed, "namespace:", "group:", 1),
		strings.Replace(managed, "managementTokenRef:", "ownerTokenRef:", 1),
		strings.Replace(managed, "git.example.test", "git.example.test/another", 1),
		strings.Replace(external, "publisher", "controller", 1),
		strings.Replace(external, "https://", "https://user@", 1),
		strings.Replace(external, "https://", "http://", 1),
		strings.Replace(external, "test", "test?x", 1),
	} {
		if _, err := Decode(wire(GitServer, spec)); err == nil {
			t.Errorf("accepted invalid GitServer %s", spec)
		}
	}
	b := GitOpsBindingSpec{RepositoryRef: "layer", EngineRef: "local", ReadCredentialsRef: "grant",
		Destination: TargetSet{Kind: OpenShiftCluster, Names: []string{"one"}}}
	if err := b.validate(); err != nil {
		t.Fatal(err)
	}
	b.Destination.Names = append(b.Destination.Names, "two")
	if err := b.validate(); err == nil {
		t.Fatal("accepted a credential spanning destinations")
	}
}

// OBJECTS-26, ENGINE-26 and BINDINGS-31 keep the scope of a grant together.
func TestGitOpsExplicitScope(t *testing.T) {
	for _, field := range []string{
		"GitOpsBinding:\n  repositoryRef: apps",
		"GitOpsBinding:\n  engineRef: engine",
		"GitOpsBinding:\n  destination:\n    kind: OpenShiftCluster",
		"GitOpsBinding:\n  readCredentialsRef: token",
		"GitServer:\n  external:\n    url: https://git.example.test",
		"AddonBinding:\n  gitOps:\n    repositoryRef: apps",
		"AddonBinding:\n  direct:\n    access:\n      admin: true",
		"AddonBinding:\n  targets:\n    kind: OpenShiftCluster",
	} {
		if _, err := Decode(environmentWith(field)); err == nil || !strings.Contains(err.Error(), "spec.defaults") {
			t.Errorf("accepted inherited grant %s: %v", field, err)
		}
	}
}
