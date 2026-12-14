package plan

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
)

func TestDayTwoInputs(t *testing.T) {
	b := example(t, "cloud-platform")
	objs := map[string]api.Object{}
	for _, o := range b.Objects {
		objs[o.Identity()] = o
	}
	trees := map[string][]desiredstate.SourceFile{}
	pins := map[string]string{"blueprint": strings.Repeat("0", 40)}
	for _, name := range []string{"governance", "cluster-base", "management", "infra-basic", "platform"} {
		source, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/gitops-repos/"+name)
		if err != nil {
			t.Fatal(err)
		}
		trees[name] = source.Files
		pins[name] = strings.Repeat("a", 40)
	}
	steps := func() map[string]Step {
		p, err := Build(b, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.PinContent(b, pins, func(repo, rev string) ([]desiredstate.SourceFile, error) { return trees[repo], nil }, func(string) bool { return false }); err != nil {
			t.Fatal(err)
		}
		out := map[string]Step{}
		for _, s := range p.Steps {
			out[s.ID] = s
		}
		return out
	}
	first := steps()
	log := func(change string, s Step) {
		prev := first[s.ID]
		if s.Immutable != prev.Immutable || s.Initial == prev.Initial || s.Request != prev.Request {
			t.Errorf("%s incorrectly classified", change)
		}
	}
	machine := "Machine/ceph-dc1-01"
	m := objs[machine].Spec.(*api.MachineSpec)
	old := m.OS.Install.ProfileRef
	profile := objs["MachineInstallProfile/"+old].Spec.(*api.MachineInstallProfileSpec)
	prior := profile.OS.Version
	profile.OS.Version = "9.99"
	log("RHEL profile content", steps()[machine])
	profile.OS.Version = prior
	m.OS.Install.ProfileRef = "next"
	log("RHEL profile ref (hash only)", steps()[machine])
	m.OS.Install.ProfileRef = old
	cluster := "CephCluster/ceph-stretch"
	ceph := objs[cluster].Spec.(*api.CephClusterSpec)
	before := ceph.Release
	ceph.Release.HostPackageVersion = "20.2.2-1"
	log("Ceph baseline (hash only)", steps()[cluster])
	ceph.Release = before
	pins["infra-basic"] = strings.Repeat("b", 40)
	trees["infra-basic"] = append(trees["infra-basic"], desiredstate.NewSourceFile("day2-readme.md", []byte("Docs")))
	for id, s := range steps() {
		if s.Request != first[id].Request && s.Action != "publish" && s.Action != "stage" {
			t.Errorf("unrelated markdown invalidated %s", id)
		}
	}
	pins["infra-basic"] = strings.Repeat("a", 40)
	trees["infra-basic"] = trees["infra-basic"][:len(trees["infra-basic"])-1]
	for _, binding := range b.Bindings {
		run := b.Runs[binding.ID()]
		if run.Binding.Addon.Name != "cert-manager" {
			continue
		}
		run.Binding.Inputs.Values["channel"] = "synthetic"
		for id, s := range steps() {
			if strings.HasPrefix(id, binding.ID()+"/") && s.Candidate != nil {
				if !s.Candidate.Existing || s.Request != first[id].Request {
					t.Fatal("changed seed invalidates existing layer", id)
				}
			}
		}
		return
	}
	t.Fatal("expected binding")
}

func TestDayTwoRepositoryScope(t *testing.T) {
	b := example(t, "cloud-platform")
	p := &Plan{Steps: []Step{
		{ID: "shared"},
		{ID: "first", Object: "GitRepository/first", Needs: []string{"shared"}},
		{ID: "unrelated", Object: "GitRepository/other", Needs: []string{"shared"}},
		{ID: "dependency", Object: "GitRepository/required"},
		{ID: "consumer", Needs: []string{"dependency", "first"}},
	}}
	repos := p.RepositoryScope(b, []string{"first"})
	if len(p.Steps) != 4 || repos["other"] || !repos["required"] || !repos["first"] || !repos[api.Blueprint] {
		t.Fatal(repos, p.Steps)
	}
}
