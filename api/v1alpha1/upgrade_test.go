package v1alpha1

import (
	"maps"
	"slices"
	"testing"
)

func TestUpgradeChain(t *testing.T) {
	objects, packages := exampleDocuments(t)
	var first Object
	for _, o := range objects {
		if spec, ok := o.Spec.(*AddonBindingSpec); ok && spec.Addon.Name == "ceph-upgrade" {
			first = o
			break
		}
	}
	next := *first.Spec.(*AddonBindingSpec)
	in := *next.Inputs
	v := maps.Clone(in.Values)
	v["from"] = v["to"]
	v["to"] = map[string]any{"daemonImage": "ceph:next", "hostPackageVersion": "21.0.1-1"}
	in.Values = v
	next.Inputs = &in
	next.DependsOn = nil
	second := first
	second.Metadata.Name = "second-hop"
	second.Spec = &next
	objects = append(objects, second)
	if err := ValidateBlueprint(objects, packages); err == nil {
		t.Fatal("disconnected hop accepted")
	}
	next.DependsOn = &BindingDependencies{SameTargetRefs: []string{first.Metadata.Name}}
	graph, err := ResolveDependencies(objects, packages)
	if err != nil {
		t.Fatal(err)
	}
	cluster := "CephCluster/ceph-stretch"
	if !slices.ContainsFunc(graph.Needs[cluster], func(id string) bool { return graph.Runs[id].Target.Kind == Machine }) {
		t.Fatal("machine prerequisite missing")
	}
	var pools int
	for _, o := range objects {
		if o.Kind == CephPool {
			pools++
			if !slices.Contains(graph.Needs[o.Identity()], graph.RunID(BindingGoal{"second-hop", CephCluster, "ceph-stretch"})) {
				t.Fatal("pool before upgrades")
			}
		}
	}
	if pools == 0 {
		t.Fatal("no pool checked")
	}
	v["to"] = first.Spec.(*AddonBindingSpec).Inputs.Values["from"]
	if err = ValidateBlueprint(objects, packages); err == nil {
		t.Fatal("repeated release accepted")
	}
}
