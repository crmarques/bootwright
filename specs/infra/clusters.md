# Clusters

- **Area:** `clusters` (rules `CLUSTERS-n`, codes `clusters.*`)
- **Owns:** `KubernetesCluster` and `StorageCluster`: members, addresses, the checks
  before a build, when a cluster is complete, its login, clusters that others run
- **Related:** [machines](machines.md), [networks](networks.md),
  [calls](../core/calls.md), [build](../lifecycle/build.md),
  [safety](../lifecycle/safety.md)

## Model

A **cluster** joins several Machines into one system with its own identity, release and
administrator login. Its `extension` names the product. What only that product has is in
`config`, and its rules are in the spec of the extension.

| Kind | Its members | Who writes their operating system |
| --- | --- | --- |
| `KubernetesCluster` | Machines with `os.clusterInstalled` | The installer of the cluster, from a medium that starts each member |
| `StorageCluster` | Machines with `os.install` or `os.provided` | It is there before the cluster is built |

| Word | Meaning |
| --- | --- |
| Member | One entry of `nodes`. It gives one Machine a role in the cluster. |
| Endpoint | A name and an address at which clients reach the cluster |
| Identity | The id that the product gives to this one cluster. A cluster that is built again has another one. |

The DNS domain of a cluster is `<cluster>.<domains.clusters>`, for example
`east.clusters.example.test`.

### From the medium to the cluster

```
 names and addresses proved ─► inputs, login and medium made ─► login saved
      ─► every member starts from the medium ─► the installer joins them
      ─► complete: release, members, health ─► medium out ─► add-ons
```

The [flows](../core/calls.md#flows) give the exact operations. Nothing in a cluster can
be repaired in the middle: a build that failed starts again with new inputs, a new
medium and a new identity ([build](../lifecycle/build.md)).

### A cluster that others run

```yaml
apiVersion: bootwright.io/v1alpha1
kind: KubernetesCluster
metadata:
  name: hub

spec:
  managed: false
  extension: demo-kube         # optional: which product it is
  kubeconfigRef: hub-kubeconfig
```

Bootwright installs and removes nothing of such a cluster. It only installs add-ons on
it, and an engine. Both forms give the same facts to them: `apiURL`,
`kubernetesVersion`, `clusterID`, and `appsDomain` where the product has one.

## Rules

### Members and addresses

- **CLUSTERS-1** Each member MUST name exactly one Machine, and a Machine MUST be a
  member of at most one cluster (`input.invalid`).
- **CLUSTERS-2** A `KubernetesCluster` MUST take only Machines with
  `os.clusterInstalled`, and each such Machine MUST be a member of one. A
  `StorageCluster` MUST take only others (`input.invalid`).
- **CLUSTERS-4** The host name of each member and the name of each endpoint MUST be
  unique in the environment (`input.invalid`).
- **CLUSTERS-33** With more than one member, `endpoints` MUST give an address of its own
  for `api` and for `ingress`, inside a network of the members. The cluster itself holds
  them. With one member, both are the install address of this member, and another one is
  refused (`input.invalid`).
- **CLUSTERS-34** A spread rule with `required` MUST be proved before the first member
  starts: the members of this role are on different hosts. Physical members always are.
  For virtual ones, the provider proves it ([PROVIDERS-70](providers.md)).

### Before the first member starts

- **CLUSTERS-5** Before the first effect on a member, Bootwright MUST prove every row of
  this table (`clusters.not-ready`).

  | What | Proof |
  | --- | --- |
  | Names | Each endpoint name, and each member name that the product needs, resolves on the controller, and only to the declared address. |
  | Addresses | Nothing answers on an address that the cluster will hold itself, or on the install address of a member. All members are off then, so an answer comes from another machine. |
  | Images | The registry gives the first image of the release, with the declared trust and login. |

- **CLUSTERS-35** Before a build starts again, every member that an earlier try started
  MUST be off and without its medium. A member that still runs could join the new
  cluster or hold its addresses. For a cluster that was never `done`, or that a
  `destroy` began to remove, an API that gives no answer does not stop this. Each member
  still proves itself.
- **CLUSTERS-37** A cluster MUST NOT be built on a Machine that the record of another
  cluster names, also when that one failed (`clusters.machine-taken`). Else the removal of
  the old cluster would switch off members of the new one. The removal of a cluster MUST
  refuse in the same way, before its first effect, when the record of another cluster
  names one of its members: `capture` can have found it there.

### Complete

- **CLUSTERS-10** Each login that the build makes MUST be saved as soon as it exists.
  When it exists before the first member starts, no member starts before it is saved.
- **CLUSTERS-11** `read` MUST answer `present` only when the cluster has the owner mark
  and its recorded identity, runs the declared release, has every declared member and no
  other, and reports itself healthy.
- **CLUSTERS-15** An unhealthy cluster MUST be `partial`, with what makes it unhealthy.
  It is never `absent`.

### Use

- **CLUSTERS-14** Before each use of a cluster, Bootwright MUST compare its identity
  with the record. Another identity makes it `foreign` (`safety.foreign`), and nothing
  on it changes.
- **CLUSTERS-28** Bootwright MUST accept a kubeconfig only with one cluster, one user
  and one context that joins both. The server is an `https` URL with its authority in
  the file. The user has a token or a client certificate in the file. One that names a
  program or another file is refused (`clusters.login`).
- **CLUSTERS-29** Before the first add-on on a cluster, Bootwright MUST prove that the
  API answers with the certificate of the kubeconfig, and that the login has the rights
  of an administrator (`clusters.login`).

### Removal

- **CLUSTERS-22** A `KubernetesCluster` MUST count as removed only when each member is
  off and holds no medium of this context. A silent API proves nothing.
- **CLUSTERS-36** A `StorageCluster` MUST be removed with the procedure of its product
  while all its members still run, before one of them is removed.

### Clusters that others run

- **CLUSTERS-27** The identity of a cluster with `managed: false` is the UID of its
  namespace `kube-system`. Bootwright MUST record it at the first use. A new kubeconfig
  that leads to another cluster is `foreign` until `forget` drops the record.
- **CLUSTERS-31** `read` of the extension that such a cluster names MUST prove that it
  is this product (`clusters.wrong-product`).

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `clusters.not-ready` | CLUSTERS-5 | Correct the DNS record, free the address or repair the registry login that the message names, then run `apply` again. |
| `clusters.login` | CLUSTERS-28, CLUSTERS-29 | Give a kubeconfig of an administrator with everything inside the file, with `bootwright secret set`. |
| `clusters.machine-taken` | CLUSTERS-37 | When only the name changed, take the old name back. When nobody needs the other cluster, run the named `destroy` first. Else use other machines. For a removal, `forget` the old cluster: nothing of it is removed. |
| `clusters.wrong-product` | CLUSTERS-31 | Correct `extension` or the kubeconfig. Without `extension`, the cluster counts as one of an unknown product. |

## Kinds

- [KubernetesCluster](../../apis/core/KubernetesCluster.yaml),
  [StorageCluster](../../apis/core/StorageCluster.yaml)
