# Metro-DR: two clusters that stand in for each other

- **Area:** `metro-dr` (rules `METRO-DR-n`)
- **Owns:** The add-ons `metro-dr-operator` and `metro-dr-pair`: a hub knows two clusters as
  a pair whose workloads can move with their volumes, and can cut one of them off from the
  storage
- **Related:** [a pair of hubs](hub-pair.md), [data foundation](data-foundation.md),
  [cluster groups](../gitops/groups.md)
- **Background:** `knowledge_base/operations/metro-dr.md`

## Model

Two clusters use the same volumes of one Ceph cluster that spans both sites. When one is
lost, the hub cuts it off from this storage (the **fence**) and starts its workloads on the
other one. The products of the vendor do this. They say "ready" too early: nothing tells
that a fence has no addresses, or that it would cut off the wrong cluster. So Bootwright
sets the pair up, and then proves it itself.

| Add-on | Bound to | Does |
| --- | --- | --- |
| `metro-dr-operator` | Each hub | Installs the operators of the hub |
| `metro-dr-pair` | The group of the hubs | Makes the two members of another group a pair, and proves it |

| Part of the pair | Where it is |
| --- | --- |
| The two members, how they replicate, the registration for applications, the right of the agent | Git |
| The addresses that a fence blocks | Only on the hub: they are facts of the members |
| Whether a member is fenced | Only on the hub: a person decides it |
| Which authorities the clusters trust | The clusters. Bootwright only looks |

It protects no workload, moves nothing and never fences.

## Rules

### Before a loss

- **METRO-DR-1** `acm` MUST make the agent of every member keep for 24 hours what a lost hub
  brought, before the first cluster joins. The default is one hour.
- **METRO-DR-2** `metro-dr-operator` MUST be on every hub of the group before the pair is
  made: a restored backup needs its kinds.

### The pair

- **METRO-DR-3** Before it writes anything, `metro-dr-pair` MUST refuse `members` that are not
  the two clusters of the group (`input.invalid`). It MUST prove that every hub and both
  members trust the certificate of the object store of each member, and else name the cluster
  and the store (`trust.tls-verification-failed`). It changes no trust: with a new authority,
  the nodes of a cluster are not ready for a short time. So each member needs
  `trustedIngress` ([CLUSTER-ADDONS-65](networks.md)), and `validate` refuses a pair without
  it.
- **METRO-DR-4** The hub's agent MUST get the right to write Argo CD applications and their
  projects on the two members, and on no other cluster.
- **METRO-DR-5** Bootwright MUST add each address from which a member uses the storage to the
  addresses of its fence, and take none away. It MUST refuse (`addons.not-ready`) when the
  fence of one member holds an address of the other one or of a monitor of Ceph.
- **METRO-DR-6** Neither Git nor Bootwright may hold or write whether a member is fenced.

### The proof

- **METRO-DR-7** `metro-dr-pair` MUST be done only when all of this holds at the same time, and
  is not older than the object that says it:

  | Asked | Must hold |
  | --- | --- |
  | The hub | The pair and its registration for applications are ready. The policy is valid, and has a storage class that both members have on the same storage. |
  | The hub, for each member | It reaches the object store. No fence is wanted, and none is left at the storage. The fence would have every address that the member uses. |
  | Each member | Each single node with the storage driver has told its address. The time of METRO-DR-1 is there. The agent may create, change and delete what METRO-DR-4 names. |

- **METRO-DR-8** While a member is lost (GROUPS-4), only the other one MUST be proved, and a
  note says that there is no pair. When the fence of the lost one has no address, the note
  says that nobody can fence it before a person writes them. The next `apply` after its
  return proves both.

### The end

- **METRO-DR-9** The removal MUST fail before it changes anything (`addons.not-ready`) while a
  workload is protected by the pair, or while `clusterFence` of a member has any value, also
  the one for a fence that was lifted. With a value there, the product never finishes the
  removal. The message says in which order the value goes.

## Kinds

- `Addon`: `addon.yaml` in `addons/metro-dr-operator/` and `addons/metro-dr-pair/`, each with
  its inputs
