# Clusters

- **Area:** `clusters` (rules `CLUSTERS-n`, codes `clusters.*`)
- **Owns:** `KubernetesCluster`, `StorageCluster` and what is true for both
- **Related:** [interfaces](../core/interfaces.md), [machines](machines.md),
  [plan](../lifecycle/plan.md), [safety](../lifecycle/safety.md),
  [destroy](../lifecycle/destroy.md)

## Model

A **cluster** is one object that joins several Machines into one system with
its own identity, release, health and administrator login. There are two
cluster kinds:

| Kind | What it is | `extension` |
| --- | --- | --- |
| `KubernetesCluster` | A cluster that serves the Kubernetes API. | Required for a cluster that Bootwright builds. Optional for one that others run. |
| `StorageCluster` | A cluster that stores data. | Required. Bootwright builds it. |

The extension that a cluster names has the implementation of the
[interface](../core/interfaces.md) with the name of the kind. `Cluster` is
only the base that both interfaces extend. What only one product has is in
`config`, and its rules are in the spec of that extension.

| Term | Meaning |
| --- | --- |
| Member | An entry of the cluster that gives one Machine one or more roles. The implementation names the login of its members and the **administration member**, on which a cluster session runs ([access](../trust/access.md)). |
| Cluster that boots its members | The feature `bootsMembers`: the cluster installs the operating system of its Machines (`spec.os.clusterInstalled`). |
| Cluster on running machines | The Machines have their operating system before the cluster starts. |
| Endpoint | A name and an address where clients reach the cluster. |
| Cluster identity | The id that the product gives to this one cluster. A cluster that is built again has a new one. |
| Child object | An object whose definition states `memberOf` a cluster kind, for example a `StoragePool` of `store`. |
| Hop | One release change from one named release to the next. |

Both kinds share one set of names (OBJECTS-8). The DNS domain of a cluster is
`<cluster>.<domains.clusters>` ([environment](../api/environment.md)), for
example `east.clusters.example.test`.

A new cluster goes through these phases. The
[flows](../core/interfaces.md#flows) give the exact operations.

| Phase | Result |
| --- | --- |
| Inputs | The install inputs and, for `bootsMembers`, the media. |
| Checks | Names, addresses and services are ready (CLUSTERS-5). An implementation may need the row Registries before the inputs. |
| Install | Every member is in the cluster, and its identity and login are saved. |
| Hops | The release that desired state selects ([versions](../gitops/versions.md)). |
| Use | Child objects and add-on steps start. |

### What both kinds declare

The fields outside `config` mean the same for every product:

| Fields | `KubernetesCluster` | `StorageCluster` |
| --- | --- | --- |
| `nodes` | By `name`, each with `machineRef` and `role` | By `machineRef`, each with `labels` |
| `networks` | Those of the nodes, the pods and the services | The public and the private ones |
| Images | `registries` | `registry` |
| `security.fips`, `ssh.keyPairRef`, `egressProfileRef` | Yes | Yes |

The [definitions](#kinds) give every field, also those that only one kind has.
`config` holds what only one product has, for example the services of its
nodes. The extension gives the schema of `config`. Its implementation refuses
a declared native field that the product cannot carry out (INTERFACES-15).

### A Kubernetes cluster

`KubernetesCluster` has one of two forms:

| Form | Meaning |
| --- | --- |
| Managed: the default | The implementation of its `extension` installs and removes it. |
| External: `managed: false` | It exists and others run it. Bootwright gets a kubeconfig from the Secret that `kubeconfigRef` names. |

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

Both forms give the same facts to add-ons and the engine. An external cluster
gives no `clients`: use your own. One that names no `extension` may lack
`appsDomain`, and two things do not work there: an add-on that asks for a
product does not fit it (PACKAGES-3), and the engine allows no kinds of a
product (ENGINE-46).

| Fact | Used for |
| --- | --- |
| `clusterID` | Proof that it is the same cluster. |
| `installed` | Whether Bootwright installed it. It may create a namespace or a login of its own only on such a cluster. |
| `apiURL`, `kubeconfig` | Every call to the cluster, and the engine's own target entry. |
| `kubernetesVersion` | The version check of a [package](../gitops/packages.md). |
| `appsDomain` | The host names of content that opens a web address. |
| `clients` | The programs that `cluster client` runs ([access](../trust/access.md)). |

## Rules

### Members and endpoints

- **CLUSTERS-1** Each member MUST name exactly one Machine. A Machine MUST be
  named by at most one member of at most one cluster, and a member name MUST be
  unique in its cluster (`clusters.invalid`).
- **CLUSTERS-2** A cluster with `bootsMembers` MUST take only Machines with
  `spec.os.clusterInstalled`, and every such Machine MUST be a member of a
  cluster. Any other cluster MUST take only Machines whose operating system
  does not come from a cluster (`clusters.invalid`).
- **CLUSTERS-3** Each endpoint MUST have exactly one source of its address:

  | Who gives the address | Address |
  | --- | --- |
  | The cluster itself | A declared, unused address in a network of the members. |
  | A load balancer that others run | A declared address. |
  | A `LoadBalancer` object | The named address of that object. |
  | A node | The address of the only member. |

  A declared address beside one of the last two sources, or a choice between
  several addresses, is refused (`clusters.invalid`). The resolved address is
  the one in DNS records, checks, install inputs and facts.
- **CLUSTERS-4** The FQDN of a member and the name of an endpoint MUST each
  belong to one owner in the environment, also among the endpoint names of
  child objects (`clusters.invalid`). One owner may
  have several addresses, and one machine several names.

### Before the first member starts

- **CLUSTERS-5** Before the first effect on a member, Bootwright MUST prove
  each row of this table that the cluster uses. A row that fails blocks only
  this cluster (`clusters.not-ready`, or the code in the row).

  | What | Proof |
  | --- | --- |
  | Names | Each endpoint name and each member FQDN that needs DNS resolves only to the resolved address. |
  | Addresses | No host answers on an address that the cluster itself will hold (`safety.foreign`). An address from another source is not tried. |
  | Time | Each selected time server answers. |
  | Registries | Each selected registry answers with its declared trust and login. One that is only the origin of routes with `NeverContactSource` is not asked. |
  | Artifact server | Its endpoint answers with its declared trust, when members fetch media from it. |

### Install

- **CLUSTERS-6** The plan MUST list each member disk that the install writes as
  a `data-loss` effect of its own, with the Machine and the disk identity. The
  identity is proved again right before the write
  ([SAFETY-6](../lifecycle/safety.md)).
- **CLUSTERS-7** Members MUST start in parallel, except where two share a
  thing of their provider (SAFETY-38). An order between members comes only
  from the implementation. The time limit of an install grows with the number
  of parallel rounds.
- **CLUSTERS-8** A medium MUST stay offered to each member until the install
  is complete or failed. Bootwright then ejects it from each member, and
  withdraws it after that. An install with an unknown outcome keeps it.
- **CLUSTERS-9** Bootwright MUST record what identifies the new cluster
  before its first remote effect: the cluster identity when Bootwright
  chooses it, else the identity of the install inputs. It MUST write the
  owner mark before any other step of that cluster acts.
- **CLUSTERS-10** Bootwright MUST store each credential that the install makes
  as a produced value ([secrets](../trust/secrets.md)) as soon as it exists,
  and always before the step is `done`. When the credential exists before the
  first member starts, it is stored before that start.
- **CLUSTERS-11** Bootwright MUST record an install `done` only when the
  identity is recorded, the cluster runs the selected release, every declared
  member is in it and ready, and its health names no problem with a thing
  that the step made.

### An install with an unknown outcome

- **CLUSTERS-12** Bootwright MUST NOT start an install again while its outcome
  is unknown, or, with `bootsMembers`, after it failed with a started member.
  It takes the first row
  of this table that it can prove:

  | Proved | Bootwright |
  | --- | --- |
  | The product reports that this install failed. | Records the step `failed` with the message and the member that it names (`apply.step-failed`). The way out is `destroy`, then `apply`. |
  | The cluster answers with the recorded identity. | Continues that install and waits. It restarts no member that runs. |
  | No endpoint answers, and every member that runs shows only this install. | Starts the members that are off from the same medium, then waits. |
  | No member ever received the install, and nothing of it is offered. | Treats the cluster as `absent`. |
  | None of these. | Blocks only this cluster (`safety.unknown-state`). The message names two ways out: repair the access and apply again, or `destroy` the cluster and apply. |

- **CLUSTERS-13** Once a member may have received the install, Bootwright MUST
  NOT make its inputs, medium or identity again for that install. New ones
  could not reach the members that already started.

### A running cluster

- **CLUSTERS-14** Before each use of a cluster, Bootwright MUST compare its
  identity, and the owner mark of a cluster that it installed, with the
  record. Another identity, or a mark that does not hold, makes the cluster
  `foreign` (`safety.foreign`), and nothing on it changes.
- **CLUSTERS-32** After a restore, a cluster whose login the keyring lacks, or
  which refuses that login, MUST stay `unknown`, and nothing on it changes. The
  message names `secret set --of <Kind>/<name>` with a login that a person saved
  before it names `forget`. With a login that works, Bootwright compares the
  identity and the mark (CLUSTERS-14), and offers to take back a cluster that is
  newer than the backup (SAFETY-9).
- **CLUSTERS-15** Health is not existence. Bootwright MUST report an unhealthy
  cluster with what makes it unhealthy, and MUST NOT treat it as `absent` or
  install it again. A release other than the installed one is no change of
  the object.
- **CLUSTERS-16** After the install, Bootwright MUST change a cluster only
  through a changed `live` field, a member that joins or leaves, a hop, a
  replacement, a child object, an add-on step, a hand-off, a verified
  rotation of a login or an authority, or a step that a rule of its extension
  states. Other settings belong to the cluster and its
  [new owner](../lifecycle/handover.md).
- **CLUSTERS-17** A changed install release MUST NOT upgrade a running cluster.
  Its release changes only by declared hops, one at a time. Before a hop,
  Bootwright proves the identity, the source release and that no other
  release change runs. The next hop, and the steps that need the new release,
  wait until the hop is complete. A hop never goes back.

### A member joins or leaves

- **CLUSTERS-18** A member MUST join a running cluster only when its Machine is
  proved new to that cluster and its disk is proved unused.
  A member that is missing from the list of the cluster is no such proof
  (`safety.unknown-state`).
- **CLUSTERS-19** Bootwright MUST admit a joining member only after it bound
  the request to join to the proved Machine and to this attempt. A matching
  name is not enough. Any other request stays pending and is reported.
- **CLUSTERS-20** Bootwright MUST NOT remove a member because the declaration
  no longer names it. Only `destroy` makes a member leave, and it leaves
  before anything of its Machine is removed.
- **CLUSTERS-21** A member MUST leave through the safety check and the drain
  of the product. If one of them fails, nothing is removed: before a change
  with `destroy.leave-unsafe`, else with `apply.step-failed`. A timeout or a
  silent member never permits a forced leave
  ([destroy](../lifecycle/destroy.md)).

[Maintenance](../lifecycle/maintenance.md) owns the replacement of a member or
of a disk.

### Removal

- **CLUSTERS-22** `destroy` MUST remove a cluster with the procedure of its
  product, while its members still exist, and before it erases or removes any
  of their Machines. When the installer of the cluster wrote, or may have
  written, the systems of its members (`bootsMembers`), also of one that the
  operator started, the step is `done` only when each of them is off and its
  medium is out. If a provider does not answer, or a member that the procedure
  has to reach, the step is `unknown` and the record of the cluster stays.
- **CLUSTERS-23** The removal of a cluster MUST list, as `data-loss`, the
  cluster with its identity and each disk that the product clears. Bootwright
  clears no other disk in that step. Every other disk of a member follows
  `onRemoval` of its [Machine](machines.md).

### Child objects

- **CLUSTERS-24** A child object MUST wait until its cluster is `done` and its
  hops are complete.
- **CLUSTERS-25** The removal of a cluster MUST cover its child objects: the
  plan lists them, and Bootwright removes none of them one by one. An object
  that joins two clusters is not covered. It is withdrawn first, or the
  removal is refused (`destroy.in-use`).

### Kubernetes clusters

- **CLUSTERS-26** For an external cluster, Bootwright MUST install, upgrade and
  remove nothing of the cluster itself. An add-on with the role
  `clusterRelease`, `releaseHop` or `hostUpdate` is refused there
  (`bindings.invalid`), also when its product fits. So is an `addressPools`
  input whose pool lists `interfaces`: Bootwright does not know which interfaces
  its nodes need for themselves. `destroy` drops its record. An add-on step on
  it is retired as on a target that stays
  ([DESTROY-60](../lifecycle/retirement.md)): while a run on it still needs a
  disposition, `destroy` is refused (`destroy.disposition-required`).
- **CLUSTERS-27** The identity of an external cluster is the UID of its
  namespace `kube-system`. Bootwright MUST record it at the first use and
  check it at every later use (CLUSTERS-14). A changed kubeconfig that leads
  to another identity is `foreign` until the operator runs `forget` for the
  cluster.
- **CLUSTERS-31** Where an external cluster names an `extension`, Bootwright
  MUST call `observe` of that extension with the login of `kubeconfigRef`, at
  the first use and at every later one. It only reads, and also gives
  `appsDomain`. A cluster of another product is refused
  (`clusters.wrong-product`), and nothing on it changes.
- **CLUSTERS-28** Bootwright MUST accept a kubeconfig, supplied or produced,
  only with one cluster, one user and one context that names both. The server
  is an `https` URL with an embedded authority. The user has an embedded token
  or client certificate, never a program or a path. Any other is refused
  (`secrets.value-unfit`).
- **CLUSTERS-29** Before the first add-on or engine step on a cluster,
  Bootwright MUST prove that the API answers with the trusted certificate and
  the recorded identity, and that the login has the rights of an
  administrator (`clusters.not-ready`).
- **CLUSTERS-30** Add-ons and the GitOps engine MUST use only the facts of the
  model table, never the `extension` of the cluster, except where an add-on
  names the one that it needs (PACKAGES-3) and for `workloadKinds` (ENGINE-46).
  A step that needs a fact that the cluster does not give is refused before any
  change (`clusters.invalid`).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `clusters.invalid` | refused | CLUSTERS-1, CLUSTERS-2, CLUSTERS-3, CLUSTERS-4, CLUSTERS-30 | Correct the member, the endpoint or the fact that the message names, then run `bootwright validate`. |
| `clusters.not-ready` | blocked | CLUSTERS-5, CLUSTERS-29 | Repair the name, the service or the login that the message names, then run `bootwright apply`. |
| `clusters.wrong-product` | blocked | CLUSTERS-31 | Correct `extension` or the kubeconfig. The message names what the cluster lacks. Without `extension` the cluster counts as one of an unknown product. |

## Kinds

- [KubernetesCluster](../../apis/core/KubernetesCluster.yaml)
- [StorageCluster](../../apis/core/StorageCluster.yaml)
