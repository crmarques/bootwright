# service-mesh-peers

Connects a cluster with the other clusters of its mesh, and proves it with real traffic.
Bind it to the same clusters as [service-mesh](../service-mesh/README.md), and name their
`ClusterGroup` in the input `group`. It delivers `serviceMeshPeers`.

The step `connect` runs the program `connect.py`:

1. It compares the root authorities of the clusters. With different ones, no workload would
   trust one of the other cluster, so it stops.
2. It makes `Secret/istio-reader-<target>` on each other member: a login of the account that
   Istio has for this. The control plane of the target gets it as
   `Secret/istio-remote-secret-<member>`.
3. It takes such logins away for clusters that are lost or left the group.
4. It starts a small pod on each side, in the namespace `service-mesh-check`. The one on the
   other member has two ports, and its rule opens one of them. The pod on the target must get
   an answer from this one, and none from the other one. Then it removes all of this.

Why traffic: the control plane says that all is well also when the clusters do not reach each
other.

## What must exist before

- The nodes of the target reach the API of each other member (port 6443), and port 15008 of
  its gateway.
- The clusters use the same version of Istio.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | Nothing of this add-on runs. The control plane reads the logins at its start. |
| Look | `istioctl remote-clusters` says for each cluster whether the control plane reads it. |
| Prove it again | The block `Prove the connection` of the runbook |
| Restore | The runbook of this step, or destroy this binding and run `apply` again |

## What to know

- **The login does not end by itself.** With it, the control plane of one cluster can read
  the Secrets of the other one. So who rules one cluster of a mesh can read much of all of
  them. For a new login, destroy this binding and run `apply` again. In between, the
  workloads do not reach the other cluster.
- **A login stays behind** when a cluster leaves the group or is lost for good. Delete it in
  `istio-system` of each cluster that still runs: `Secret/istio-reader-<lost or left>` on the
  others, and `Secret/istio-reader-<other>` on the one that left. `apply` names it.
- **A cluster that leaves the group** also leaves the binding. Else `apply` refuses it. When
  only one cluster is left, take the whole binding out.
- **After the loss of a cluster**, take it out as the rules for a
  [group](../../specs/gitops/groups.md) say, and run `apply`. Until then, the control plane
  still sends a part of the requests to it.

## Owner mark and removal

The mark is the label `bootwright.io/owner`, on both logins and on each object of the proof.
`destroy` takes the logins away on both sides. Then the workloads of the target no longer
reach the other clusters. The other way ends when the same binding goes on those.

## Not proved yet

This package never ran on OpenShift.
