package v1alpha1

import (
	"fmt"
	"slices"
)

// Before a cluster install, prepare hosts whose OS already exists. A
// machine add-on consuming that cluster must run after the installation.
func (g *bindingGraph) installationOrder(edges map[string][]string) error {
	machines := map[string][]*bindingRun{}
	upgrades := map[string][]*bindingRun{}
	for _, r := range g.runs {
		id := r.target.Identity()
		if r.target.Kind == Machine {
			machines[id] = append(machines[id], r)
		}
		if r.target.Kind == CephCluster && RoleOf(r.spec.Addon.Name) == RoleCephReleaseTransition {
			upgrades[id] = append(upgrades[id], r)
		}
	}
	for _, o := range g.objects {
		if o.Kind != OpenShiftCluster && o.Kind != CephCluster {
			continue
		}
		id := o.Identity()
		for _, host := range edges[id] {
			for _, r := range machines[host] {
				if !slices.Contains(edges[r.id()], id) && r.target.Spec.(*MachineSpec).OS.ClusterInstalled == nil {
					edges[id] = append(edges[id], r.id())
				}
			}
		}
		hops := upgrades[id]
		if len(hops) == 0 {
			continue
		}
		last, err := upgradeChain(o.Spec.(*CephClusterSpec), hops)
		if err != nil {
			return &ObjectProblem{Identity: id, Cause: err}
		}
		for consumer, needs := range edges {
			if slices.Contains(needs, id) && !slices.ContainsFunc(hops, func(r *bindingRun) bool { return r.id() == consumer }) {
				edges[consumer] = append(needs, last.id())
			}
		}
	}
	return nil
}

// Compare declared release pairs offline. A provider must also resolve and
// pin the image digests and prove the installed prefix before acting.
func releaseInput(value any) (CephRelease, bool) {
	v, _ := value.(map[string]any)
	image, _ := v["daemonImage"].(string)
	version, _ := v["hostPackageVersion"].(string)
	r := CephRelease{DaemonImage: image, HostPackageVersion: version}
	return r, len(v) == 2 && r.valid()
}

func upgradeChain(cluster *CephClusterSpec, hops []*bindingRun) (*bindingRun, error) {
	bySource := map[CephRelease]*bindingRun{}
	targets := map[*bindingRun]CephRelease{}
	for _, r := range hops {
		from, validFrom := releaseInput(r.spec.Inputs.Values["from"])
		to, validTo := releaseInput(r.spec.Inputs.Values["to"])
		if !validFrom || !validTo || bySource[from] != nil || from.DaemonImage == to.DaemonImage {
			return nil, fmt.Errorf("%s: ambiguous or incomplete Ceph transition", r.id())
		}
		bySource[from] = r
		targets[r] = to
	}
	current := cluster.Release
	visited := map[CephRelease]bool{}
	var previous *bindingRun
	for range hops {
		next := bySource[current]
		if next == nil {
			return nil, fmt.Errorf("disconnected Ceph upgrade chain")
		}
		visited[current] = true
		if previous != nil && (next.spec.DependsOn == nil || !slices.Contains(next.spec.DependsOn.SameTargetRefs, previous.name)) {
			return nil, fmt.Errorf("%s: dependsOn.sameTargetRefs must include %s", next.id(), previous.name)
		}
		current = targets[next]
		if visited[current] {
			return nil, fmt.Errorf("%s: repeated Ceph release", next.id())
		}
		previous = next
	}
	return previous, nil
}
