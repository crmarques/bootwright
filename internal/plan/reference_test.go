package plan

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Order alone is insufficient. Each prerequisite must be reachable even
// when the operator selects one bootstrap target out of the full graph.
func TestReference(t *testing.T) {
	b := example(t, "cloud-platform")
	p, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	deps := map[string]map[string]bool{}
	actions := map[string]string{}
	for _, s := range p.Steps {
		closure := map[string]bool{}
		for _, id := range s.Needs {
			if deps[id] == nil {
				t.Fatal("absent or unordered prerequisite", id)
			}
			closure[id] = true
			for prior := range deps[id] {
				closure[prior] = true
			}
		}
		deps[s.ID] = closure
		actions[s.ID] = s.Action
	}
	require := func(id string, needs ...string) {
		t.Helper()
		if deps[id] == nil {
			t.Error("missing", id)
			return
		}
		for _, n := range needs {
			if !deps[id][n] {
				t.Errorf("%s must depend on %s", id, n)
			}
		}
	}
	binding := func(target, addon, step string) string {
		return b.RunID(api.BindingGoal{BindingRef: addon, TargetKind: api.OpenShiftCluster, TargetName: target}) + "/" + step
	}
	const cluster = "CephCluster/ceph-stretch"
	require(cluster, "Machine/ceph-dc3-arbiter")
	for _, site := range []string{"east", "west"} {
		host, hub := "ocp-"+site, "hub-"+site
		provider := "MachineProvider/kubevirt-" + host
		require(provider, "OpenShiftCluster/"+host, binding(host, "virtualization", "instance"), binding(host, "secondary-networks", "networks"), binding(host, "data-foundation", "ceph-connection"))
		require("OpenShiftCluster/"+hub, provider)
		require(binding(host, "load-balancer", "pool"), binding(host, "load-balancer", "instance"))
		require(binding(host, "platform-apps", "content"), binding(host, "governance-quotas", "content"))
		require(binding(hub, "cluster-management", "hub"), "OpenShiftCluster/"+hub)
		for _, name := range []string{host, hub} {
			require(binding(name, "data-foundation", "ceph-connection"), cluster, binding(name, "data-foundation", "details-secret"))
			require("GitOpsEngine/argocd on OpenShiftCluster/"+name, binding(name, "gitops-engine", "instance"))
			require(binding(name, "cluster-release", "release"), "GitOpsBinding/cluster-base on OpenShiftCluster/"+name)
		}
	}
	const active = "hub-east"
	db := binding(active, "gitlab-services", "connections")
	check := binding(active, "git-server", "dependencies")
	instance := binding(active, "git-server", "instance")
	require(db, binding(active, "data-foundation", "ceph-connection"), "CephObjectUser/gitlab")
	buckets := 0
	for id, action := range actions {
		if strings.HasPrefix(id, "CephObjectBucket/cloud-gitlab-") {
			require(db, id)
			buckets++
		}
		if action == "bootstrap" {
			require(id+"/adopt", id)
			if actions[id+"/adopt"] != "adopt" {
				t.Error("missing adoption", id)
			}
		}
	}
	if buckets != 13 {
		t.Fatal("incomplete bucket set", buckets)
	}
	require(check, db)
	require(instance, check, binding(active, "git-server", "secrets"), binding(active, "cert-manager", "operator"))
	require("GitServer/platform-git", instance, "Secret/gitlab-owner-token")
	for _, layer := range []string{"blueprint", "cluster-base", "platform", "management", "governance", "infra-basic"} {
		require("GitRepository/"+layer, "GitServer/platform-git")
	}
	require(binding(active, "fleet-policies", "content"), binding(active, "cluster-management", "hub"))
}
