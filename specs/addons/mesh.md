# A service mesh over several clusters

- **Area:** `cluster-addons` (rules `CLUSTER-ADDONS-n`)
- **Owns:** The add-ons `service-mesh` and `service-mesh-peers`: Red Hat OpenShift Service
  Mesh without sidecars on each cluster, and the connection between the clusters
- **Related:** [cluster groups](../gitops/groups.md), [secrets](../trust/secrets.md),
  [networks](networks.md), [load balancer](load-balancer.md)
- **Background:** `knowledge_base/openshift/service-mesh.md`

## Model

A workload in the mesh finds another one by the name of its Service, on whichever cluster it
runs. Both prove who they are, and a rule names the workloads that may ask. Nothing of this
depends on an address, so a rule still holds after a move.

```
            one root authority
       signs │              │ signs
   authority of east    authority of west
             │              │
 ocp-east    ▼              ▼    ocp-west
 workload ─► proxy ═══════► gateway ─► proxy ─► workload
             of the node    port 15008
 control plane ───reads which workloads run there───► API
```

| Add-on | Bound to | Does |
| --- | --- | --- |
| `service-mesh` | Each cluster of the mesh | Installs the mesh, with an authority of the cluster and a gateway for the others |
| `service-mesh-peers` | The same clusters | Connects the cluster with the other members of a group, and proves it |

Each cluster has its own control plane. When one is lost, the mesh on the others goes on.

## What the workloads do themselves

Bootwright gives the mesh. A namespace joins it with the label
`istio.io/dataplane-mode: ambient`. Its Services and rules are content of the workload. A
Service that shall be reached from another cluster exists there too, with the same name and
the label `istio.io/global: "true"`. The rules are the same on every member, because each
cluster looks only at its own.

The gateway for users is content too, with its certificate and its routes. The
[load balancer](load-balancer.md) leads a domain to it.

## Rules

- **CLUSTER-ADDONS-58** `service-mesh` MUST pin its operator to one version with an approval,
  and Istio to one version. The authority MUST be there before Istio starts, else Istio makes
  one of its own that no other cluster trusts.
- **CLUSTER-ADDONS-59** From the first workload on, the mesh MUST refuse a connection that
  does not prove who asks, unless the operator changes this for a namespace. Two pods MUST
  answer for the gateway.
- **CLUSTER-ADDONS-60** `service-mesh-peers` MUST give the control plane of its target a login
  of its own on each other member, for the account that the product has for this. It MUST go
  from one API to the other: never into a message, a record, Git or a file that stays.
- **CLUSTER-ADDONS-61** Before it connects anything, it MUST refuse members whose authorities
  have different roots. It MUST leave the login of somebody else as it is
  (`safety.foreign`).
- **CLUSTER-ADDONS-62** It MUST be done only when real traffic proved the way from its target
  to each other member: at the same time, a workload gets from there what a rule allows it,
  and is refused what no rule allows. What the proof needs MUST be gone afterwards on every
  member that answers, also when it fails or is stopped. When the traffic proved the way, it
  waits for this as long as the step has time: the API of a member can restart. The next run
  MUST take away what a killed one left, before it proves anything.
- **CLUSTER-ADDONS-63** It MUST take away the login for a cluster that is lost or left the
  group, so that no workload is sent there. It has no login on this cluster any more, so it
  MUST name what a person deletes there. Its removal MUST take away every login that it made
  on the target and on the members of now, also for a target that left the group.

## Kinds

- `Addon`: `addon.yaml` in `addons/service-mesh/` and `addons/service-mesh-peers/`, each with
  its inputs
