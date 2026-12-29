# Security of several clusters

- **Area:** `cluster-addons` (rules `CLUSTER-ADDONS-n`)
- **Owns:** The add-ons `acs`, `acs-central` and `acs-member`: the operator of Advanced
  Cluster Security, its central part, and the clusters that it watches
- **Related:** [cluster groups](../gitops/groups.md), [a pair of hubs](hub-pair.md),
  [load balancer](load-balancer.md), [add-ons](../gitops/addons.md)
- **Background:** `knowledge_base/openshift/acs.md`

## Model

The central part has the rules, the findings and the pages for people. Sensors on each
cluster send it what they see, and ask it nothing to go on: a cluster stays protected while
the central part is away.

```
 group hubs                                    each cluster
 hub-east, the primary    hub-west             (the hubs too)
 acs                      acs                  acs
 acs-central ──copy of the authority──►        acs-member ──► name of the central part
```

| Add-on | Bound to | Does |
| --- | --- | --- |
| `acs` | Each cluster | Installs the operator, in one version |
| `acs-central` | The group of the hubs, or one cluster | Builds the central part, only on the primary |
| `acs-member` | Each cluster | Registers it, and installs the sensors |

The central part has a name of its own, which leads to the primary, for example through the
[global load balancer](load-balancer.md). So the sensors need no change when it moves.

After the loss of a hub, the group moves as its [rules](../gitops/groups.md) say, and the
central part starts on the other hub with an empty database. A person can restore a backup
there with the tools of the vendor, before `apply` looks at the clusters. Then each sensor connects by itself, because the other hub has the same certificate
authority. Else `apply` registers each cluster again. Rules that are in Git come back in both
cases, findings only with the backup.

## Rules

- **CLUSTER-ADDONS-50** `acs` MUST pin its operator to one version with an approval. From
  before the operator runs until it is gone, a policy MUST let only somebody with rights on
  the whole cluster write its objects.
- **CLUSTER-ADDONS-51** `acs-central` MUST be done only when the central part answers at its
  own name with a certificate that the declared authorities signed, and takes the declared
  login.
- **CLUSTER-ADDONS-52** On a group, it MUST be done only when every other hub has the
  certificate authority and the signing key of the central part. They MUST go straight from
  one API to the other: never into a file, a message, a record or Git. It MUST refuse a hub
  that has another authority (`safety.foreign`), and change nothing there. Before the build,
  a primary without them MUST take them from another hub that has them, but not from the
  central part of somebody else. A hub on which a central part runs keeps what it has.
- **CLUSTER-ADDONS-53** `acs-member` MUST register its target with a secret that is good for
  one cluster and at most one hour. It MUST go straight from one API to the other, as above.
- **CLUSTER-ADDONS-54** Before it changes anything, it MUST refuse a target whose name stands
  for another cluster in the central part, and one whose sensors somebody else installed
  (`safety.foreign`).
- **CLUSTER-ADDONS-55** It MUST be done only when the central part says that the sensor of
  exactly this cluster is healthy, and has heard it since the step began.
- **CLUSTER-ADDONS-56** When the central part does not know a cluster that has sensors, the
  add-on MUST register it again. A cluster that it knows keeps its registration, when the
  certificate of its sensor belongs to it. Else the registration replaces the entry.
- **CLUSTER-ADDONS-57** Its removal MUST take the cluster out of the central part, and the
  registration secret from the cluster. When the central part does not answer, it MUST fail
  before it changes anything.

## Kinds

- `Addon`: `addon.yaml` in `addons/acs/`, `addons/acs-central/` and `addons/acs-member/`,
  each with its inputs
