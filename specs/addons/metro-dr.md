# Metro-DR: two clusters that stand in for each other

- **Area:** `metro-dr` (rules `METRO-DR-n`)
- **Owns:** The add-ons `metro-dr-operator`, `metro-dr-pair` and `metro-dr-placement`: a hub
  knows two clusters as a pair, can cut one of them off from the storage, and places the
  workloads of their group on one of them, together with their volumes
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
| `metro-dr-placement` | The group of the hubs | Lets the hub [place all workloads](../gitops/groups.md#a-root-that-something-else-places) of that group, and proves that it can move them without a loss |

| Part of the pair | Where it is |
| --- | --- |
| The two members, how they replicate, the registration for applications, the right of the agent | Git |
| The addresses that a fence blocks | Only on the hub: they are facts of the members |
| Whether a member is fenced | Only on the hub: a person decides it |
| What places a group: its policy, the namespace of its volumes, the root | Git |
| On which member a group is | Only on the hub: a person moves it |
| Which authorities the clusters trust | The clusters. Bootwright only looks |

Bootwright never moves a workload and never fences. A person does both on the hub.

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
  | The hub, for each member | It reaches the object store. No fence is wanted, and none is left at the storage. `clusterFence` has no value, also not the one for a lifted fence: a hub that gets this back from a backup can start a group twice. The fence would have every address that the member uses. |
  | Each member | Each single node with the storage driver has told its address. The time of METRO-DR-1 is there. The agent may create, change and delete what METRO-DR-4 names. |

- **METRO-DR-8** While a member is lost (GROUPS-4), only the other one MUST be proved, and a
  note says that there is no pair. When the fence of the lost one has no address, the note
  says that nobody can fence it before a person writes them. The next `apply` after its
  return proves both.

### A group that the hub places

- **METRO-DR-10** The program of `metro-dr-placement` MUST refuse (`addons.not-ready`) what a
  move would lose, or what would stop it halfway: before it writes anything, and at every later
  look. Until it says where the group is, the content of the add-on starts and moves nothing.
  The message names each such thing and the way out:

  | Found | A move |
  | --- | --- |
  | The pair does not have the two members of the group | is not possible. |
  | No volume claim in `namespace` | moves no data. The volumes are elsewhere, or they are lost. |
  | A volume claim in another namespace where the group has something. In that of Argo CD, only a claim of the group itself. | loses it, and the hub calls that a success. |
  | A volume claim that neither Git nor an owner takes away | waits for it for ever. |
  | An application of the group without the finalizer that takes its content away | waits for ever, with the content on the old member. |
  | A `Namespace` of the group without `Delete=false` | deletes it with everything in it. |
  | An operator or a CRD of the group | takes it away from its objects. |
  | A kind that the other member does not have | cannot start the group there. |

- **METRO-DR-11** Neither Git nor the chart may say on which member a group is
  (`preferredCluster`, `action`, `failoverCluster`). `metro-dr-placement` MUST write it only
  while it is missing, both members answer, and exactly one of them has the first protection,
  or the volume claims when nothing is protected yet. It writes what the operator needs to
  leave the group where it is, and only after each volume there has the policy `Retain`. In
  every other case a person decides. When the hub waits for that, the program MUST fail with
  the commands for it, and say that the member with the group must not be cut off, whatever
  the hub asks for.
- **METRO-DR-12** `metro-dr-placement` MUST be done only when all of this holds at the same
  time, and is not older than the object that says it. It does not matter which member has the
  group.

  | Asked | Must hold |
  | --- | --- |
  | The hub | It has contact with both members. It moves nothing. It calls the group available, protected and ready for a move, and means the right namespace. It has decided for one member. |
  | This member | It has the first protection, and that knows every volume claim. Each volume has the policy `Retain`. The root is there, and the active hub itself brings it: not a hub that was lost. |
  | The other member | It has the second protection, and nothing else of the group. |
  | Both object stores | They are two. Each has the records of each volume, and that of the protection. Without them, a move ends with empty volumes, and the hub calls that a success. |

  While a member is lost, METRO-DR-8 holds here too.

### The end

- **METRO-DR-13** The removal of `metro-dr-placement` MUST leave the workloads running where
  they are, with their volumes. It MUST fail before it changes anything (`addons.not-ready`)
  while a member is lost, while the hub works on the group, or while an application of the
  group still has the finalizer of METRO-DR-10. The hub lets go of the root first, then the
  protection goes, also what the hub left on the member without the group, and then what places
  the group. Each volume keeps the policy `Retain`. When it is cut, `destroy` goes on, and
  `apply` protects the group again.
- **METRO-DR-9** The removal of `metro-dr-pair` MUST fail before it changes anything
  (`addons.not-ready`) while a workload is protected by the pair, or while `clusterFence` of a
  member has any value, also the one for a fence that was lifted. With a value there, the
  product never finishes the removal. The message says in which order the value goes.

## Kinds

- `Addon`: `addon.yaml` in `addons/metro-dr-operator/`, `addons/metro-dr-pair/` and
  `addons/metro-dr-placement/`, each with its inputs
