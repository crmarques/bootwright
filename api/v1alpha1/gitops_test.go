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

syncPolicy:
  prune: false
  selfHeal: true

`
	const delegated = `namespaces:
  - shop

kinds:
  - group: apps
    kind: Deployment`
	for _, access := range []string{delegated, "admin: true"} {
		if _, err := Decode(wire(GitOpsBinding, start+yamlField("access", access))); err != nil {
			t.Fatal(err)
		}
	}
	for _, access := range []string{
		"{}",
		"admin: false",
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
	const names = "\n\n  names:\n    - east"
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
      output: name`,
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
          output: name`,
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
	} {
		if _, err := Decode(wire(ReleasePath, bad)); err == nil {
			t.Error("accepted invalid route", bad)
		}
	}
}
