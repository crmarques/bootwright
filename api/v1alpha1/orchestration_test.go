package v1alpha1

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func exampleInputs(t *testing.T, dir string, omit ...string) map[string][]byte {
	t.Helper()
	root := filepath.Join("../../examples", dir)
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".yaml" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		for _, prefix := range omit {
			if strings.HasPrefix(rel, prefix) {
				return nil
			}
		}
		files[rel] = readFixture(t, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestProvisioningModes(t *testing.T) {
	all, docs := exampleDocuments(t)
	service := exampleInputs(t, "standalone/input-files")
	base := exampleInputs(t, "cloud-platform/input-files", "git/", "gitops/", "fleets/", "clusters/hub-", "infra/machines/hub-", "infra/providers/kubevirt-", "secrets/git.yaml", "clusters/ceph-stretch/gitlab-buckets/")
	for name := range base {
		if strings.HasPrefix(name, "addon-bindings/") && !strings.HasPrefix(name, "addon-bindings/ceph-") {
			delete(base, name)
		}
	}
	for _, scenario := range []struct {
		name                 string
		runs, repos, engines int
	}{
		{"standalone", 0, 0, 0},
		{"multi-site", 8, 0, 0},
		{"direct", 9, 0, 0},
		{"transfer", 10, 1, 1},
		{"complete", 42, 6, 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			files := maps.Clone(base)
			objects := all
			switch scenario.name {
			case "standalone":
				files = service
			case "direct", "transfer":
				for k, v := range exampleInputs(t, "delivery/"+scenario.name) {
					files["delivery/"+k] = v
				}
			}
			if scenario.name != "complete" {
				var err error
				objects, err = DecodeBlueprint(files)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := ValidateBlueprint(objects, docs); err != nil {
				t.Fatal(err)
			}
			if scenario.name == "transfer" {
				for name, server := range exampleInputs(t, "git-servers") {
					if !strings.HasSuffix(name, "-external.yaml") {
						continue
					}
					inputs := maps.Clone(files)
					inputs["delivery/shared.yaml"] = server
					external, err := DecodeBlueprint(inputs)
					if err != nil {
						t.Fatal(name, err)
					}
					if err := ValidateBlueprint(external, docs); err != nil {
						t.Fatal(name, err)
					}
				}
				grant, _ := lookup[GitOpsBindingSpec](objectIndex(objects), GitOpsBinding, "infra-basic")
				grant.ReadCredentialsRef = "controller-read"
				if err := ValidateBlueprint(objects, docs); err == nil || !strings.Contains(err.Error(), "dedicated Git credential") {
					t.Fatalf("expected rejection of a shared controller and engine grant, got %v", err)
				}
				grant.ReadCredentialsRef = "east-reader"
			}
			deps, err := ResolveDependencies(objects, docs)
			if err != nil {
				t.Fatal(err)
			}
			goals, err := deps.BindingGoals(objects, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			var repos, engines int
			for _, o := range objects {
				switch o.Kind {
				case GitRepository:
					repos++
				case GitOpsEngine:
					engines++
				}
			}
			if len(goals) != scenario.runs || repos != scenario.repos || engines != scenario.engines {
				t.Fatalf("%d runs, %d repositories and %d engines", len(goals), repos, engines)
			}
		})
	}
}

// PLAN-38, PLAN-66, PLAN-67. A mandatory prerequisite may still pull in another target.
// Expansion applies only to the originally selected targets.
func TestScopedGoals(t *testing.T) {
	objects, packages := exampleDocuments(t)
	deps, err := ResolveDependencies(objects, packages)
	if err != nil {
		t.Fatal(err)
	}
	scope := &TargetSet{Kind: OpenShiftCluster, Names: []string{"ocp-east"}}
	plain, err := deps.BindingGoals(objects, scope, false)
	if err != nil || len(plain) != 0 {
		t.Fatalf("unexpected optional runs %v: %v", plain, err)
	}
	expanded, err := deps.BindingGoals(objects, scope, true)
	if err != nil || len(expanded) != 11 || !slices.Contains(expanded, BindingGoal{"platform-apps", OpenShiftCluster, "ocp-east"}) {
		t.Fatalf("unexpected expanded goals %v: %v", expanded, err)
	}
	named, err := deps.BindingGoals(objects, &TargetSet{Kind: AddonBinding, Names: []string{"platform-apps"}}, false)
	if err != nil || len(named) != 2 {
		t.Fatalf("unexpected binding goals %v: %v", named, err)
	}
	scope.Names = []string{"unknown"}
	if _, err := deps.BindingGoals(objects, scope, true); err == nil {
		t.Fatal("accepted unresolved scope")
	}
}

func TestRejectInvalidBlueprint(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(map[string]Object)
	}{
		{"hosting cycle", "MachineProvider/kubevirt-ocp-east", func(m map[string]Object) {
			m["AddonBinding/virtualization"].Spec.(*AddonBindingSpec).DependsOn = &BindingDependencies{AllTargetRefs: []string{"git-server"}}
		}},
		{"cycle", "cycle", func(m map[string]Object) {
			m["AddonBinding/governance-quotas"].Spec.(*AddonBindingSpec).DependsOn = &BindingDependencies{AllTargetRefs: []string{"platform-apps"}}
		}},
		{"producer", "producer", func(m map[string]Object) {
			m["AddonBinding/git-server"].Spec.(*AddonBindingSpec).Inputs.From["storageClass"] = BindingOutput{"load-balancer", "blockStorageClass"}
		}},
		{"missing output", "incompatible", func(m map[string]Object) {
			m["AddonBinding/git-server"].Spec.(*AddonBindingSpec).Inputs.From["storageClass"] = BindingOutput{"data-foundation", "missing"}
		}},
		{"secret type", "incompatible Secret", func(m map[string]Object) {
			m["AddonBinding/git-server"].Spec.(*AddonBindingSpec).Inputs.Secrets["trustBundle"] = "gitlab-owner-token"
		}},
		{"external service", "missing external service", func(m map[string]Object) {
			delete(m["AddonBinding/git-server"].Spec.(*AddonBindingSpec).ExternalServices, "dns")
		}},
		{"range override", "reachable machine networks", func(m map[string]Object) {
			b := m["AddonBinding/load-balancer"].Spec.(*AddonBindingSpec)
			b.Overrides[1].Inputs = b.Overrides[0].Inputs
		}},
		{"overlap", "overlapping layer", func(m map[string]Object) {
			m["AddonBinding/fleet-policies"].Spec.(*AddonBindingSpec).GitOps.Path = "quotas/inner"
		}},
		{"route", "no GitOps route", func(m map[string]Object) {
			m["GitOpsBinding/platform"].Spec.(*GitOpsBindingSpec).Destination = TargetSet{Kind: OpenShiftCluster, Names: []string{"ocp-west"}}
		}},
		{"managed host", "host differs", func(m map[string]Object) {
			m["AddonBinding/git-server"].Spec.(*AddonBindingSpec).Inputs.Values["host"] = "wrong.example.test"
		}},
		{"service private key", "requires a Secret", func(m map[string]Object) {
			for _, o := range m {
				if a, ok := o.Spec.(*ArtifactServerSpec); ok {
					a.TLS.SecretRef = "internal-ca"
				}
			}
		}},
		{"project", "duplicate Git project", func(m map[string]Object) {
			m["GitRepository/platform"].Spec.(*GitRepositorySpec).Project = "platform/infra-basic"
		}},
		{"generated Owner credential", "token Secret without spec.generate", func(m map[string]Object) {
			m["Secret/gitlab-owner-token"].Spec.(*SecretSpec).Generate = &SecretGeneration{}
		}},
		{"credential scope", "token Secret without spec.generate", func(m map[string]Object) {
			m["GitServer/platform-git"].Spec.(*GitServerSpec).Managed.ManagementTokenRef = "gitlab-root-password"
		}},
		{"authority", "certificate authorities", func(m map[string]Object) {
			m["Secret/internal-ca-bundle"].Spec.(*SecretSpec).Generate.AuthorityRefs = []string{"gitlab-owner-token"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects, docs := exampleDocuments(t)
			tc.change(objectIndex(objects))
			if err := ValidateBlueprint(objects, docs); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("expected %q, got %v", tc.reason, err)
			}
		})
	}
}

// GIT-37 and ENGINE-6. Git names are unique on the engine after expansion.
func TestGitIdentityCollisions(t *testing.T) {
	objects, docs := exampleDocuments(t)
	index := objectIndex(objects)
	duplicate := index["GitOpsEngine/argocd"]
	duplicate.Metadata.Name = "other"
	if err := ValidateBlueprint(append(slices.Clone(objects), duplicate), docs); err == nil || !strings.Contains(err.Error(), "duplicate engine") {
		t.Fatalf("expected duplicate engine, got %v", err)
	}
	repo := index["GitRepository/platform"]
	repo.Metadata.Name = "metallb"
	repo.Spec = &GitRepositorySpec{ServerRef: "platform-git", Project: "platform/metallb"}
	grant := index["GitOpsBinding/platform"]
	grant.Metadata.Name = "metallb"
	b := *grant.Spec.(*GitOpsBindingSpec)
	b.RepositoryRef = "metallb"
	grant.Spec = &b
	// This root would be root-metallb. Rename the test package and step
	// to produce that same name on both selected clusters.
	for i, o := range docs {
		if o.Identity() == "Addon/metallb" {
			docs[i].Metadata.Name = "root"
			a := o.Spec.(*AddonSpec)
			a.Flow[0].Name = "metallb"
			a.Flow[0].K8s.Path = "k8s/metallb"
		}
	}
	index["AddonBinding/load-balancer"].Spec.(*AddonBindingSpec).Addon.Name = "root"
	if err := ValidateBlueprint(append(objects, repo, grant), docs); err == nil || !strings.Contains(err.Error(), "conflicting generated name") {
		t.Fatalf("expected collision between a child and root, got %v", err)
	}
}
