package v1alpha1

import "slices"

// ClusterKinds own member Machines and a release. Names are unique across
// them, so a bare cluster name resolves to one object.
var ClusterKinds = []Kind{OpenShiftCluster, CephCluster}

// KubernetesKinds answer a kubeconfig and an API endpoint.
var KubernetesKinds = []Kind{OpenShiftCluster}

// ClusterRefKind is the kind named by a bare cluster reference: Fleet hubs
// and members and a KubeVirt host cluster.
const ClusterRefKind = OpenShiftCluster

var (
	sessionTargetKinds = append([]Kind{Machine}, ClusterKinds...)
	// A Fleet reaches Kubernetes through its active hub.
	kubernetesTargetKinds = append(slices.Clone(KubernetesKinds), Fleet)
	bindingTargetKinds    = append(slices.Clone(sessionTargetKinds), Fleet)
)

func (k Kind) IsCluster() bool    { return slices.Contains(ClusterKinds, k) }
func (k Kind) IsKubernetes() bool { return slices.Contains(KubernetesKinds, k) }

// ID returns the identity of the object of this kind with the name.
func (k Kind) ID(name string) string { return string(k) + "/" + name }

// KubernetesCluster finds the Kubernetes cluster with the name in an index
// keyed by identity.
func KubernetesCluster(index map[string]Object, name string) (Object, bool) {
	for _, k := range KubernetesKinds {
		if o, ok := index[k.ID(name)]; ok {
			return o, true
		}
	}
	return Object{}, false
}

// HubIdentity names the cluster where a Fleet runs.
func (f FleetSpec) HubIdentity() string { return ClusterRefKind.ID(f.Hubs.ActiveClusterRef) }

// ClusterIdentity names the cluster a run delivers to: its own target, or
// the active hub of a Fleet.
func (r Run) ClusterIdentity() string { return r.ClusterKind().ID(r.ClusterName()) }

// ClusterKind is the kind of the run's delivery cluster.
func (r Run) ClusterKind() Kind {
	if _, ok := r.Target.Spec.(*FleetSpec); ok {
		return ClusterRefKind
	}
	return r.Target.Kind
}
