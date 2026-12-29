# A pair of hubs and its clusters

- **Area:** `cluster-addons` (rules `CLUSTER-ADDONS-n`)
- **Owns:** The add-ons `acm`, `acm-backup-storage`, `acm-backup-schedule` and
  `acm-member`: a hub, the place of its backups, who makes them, and the clusters that it
  manages
- **Related:** [cluster groups](../gitops/groups.md), [add-ons](../gitops/addons.md),
  [Argo CD](../extensions/argocd/argocd.md)
- **Background:** `knowledge_base/openshift/acm-hub.md`,
  `knowledge_base/operations/metro-dr.md`

## Model

A hub manages other clusters. Two hubs are a [group](../gitops/groups.md), and only the
primary works. It makes a backup at fixed times. When it is lost, a person restores the
last backup on the other hub with the tools of the vendor.

```
 hub-east, the primary                     hub-west
 acm, acm-backup-storage                   acm, acm-backup-storage
 acm-backup-schedule ──► bucket ◄── reads ─┘
```

| Add-on | Bound to | Does |
| --- | --- | --- |
| `acm` | Each hub | Installs the hub, and the component that makes and restores backups |
| `acm-backup-storage` | Each hub | Connects this component to one bucket |
| `acm-backup-schedule` | The group | Makes the backups, and only on the primary |
| `acm-member` | Each other cluster | Joins it to the primary of the group |

So the other hub has everything that a restore needs, long before somebody needs it. What
the active hub changed after its last backup is lost with it. The workloads and their data
are not in the backup.

A single hub can have the same: then `acm-backup-schedule` is bound to this cluster. Other
clusters join it through a group of one.

A cluster joins from its own side. The hub makes the content of an agent, the add-on
brings it to the cluster, and the agent asks the hub to join.

## Rules

- **CLUSTER-ADDONS-40** `acm` MUST turn on the component `cluster-backup`, and MUST pin its
  operator to one version with an approval, like the two others.
- **CLUSTER-ADDONS-41** `acm-backup-storage` MUST be done only when the hub itself reaches the
  bucket, with the login and the authorities that a restore will use.
- **CLUSTER-ADDONS-42** `acm-backup-schedule` MUST be done only when the last backup of
  each part ended well, the next one is not overdue, and every other hub of the group lists
  these backups. It fails when the last backup failed and no newer one is at work, when
  somebody paused the schedule, or when another hub makes backups too.
- **CLUSTER-ADDONS-43** The backup MUST hold what the other hub needs to reach the managed
  clusters without a person (`useManagedServiceAccount`).
- **CLUSTER-ADDONS-44** No add-on may restore a backup. The login of the bucket and its
  content MUST count as the login of an administrator of every managed cluster, and the
  README says so.
- **CLUSTER-ADDONS-45** `acm-member` MUST join its target to the primary of the group, with
  the policies and applications of ACM turned on. No hub may get a login of the target. The
  content of the hub holds a login and a pull secret of the hub, so it MUST go straight from
  one API to the other: never into a file, a message, a record or Git.
- **CLUSTER-ADDONS-46** Before it changes anything, it MUST refuse a target that is a hub of
  the group (`input.invalid`), one whose agent works for a hub outside the group, under
  another name or in another namespace, and one that the hub has from somebody else
  (`safety.foreign`).
- **CLUSTER-ADDONS-47** It MUST be done only when the primary says that the cluster is
  accepted, joined and available, and the agent there works for this primary.
- **CLUSTER-ADDONS-48** Its removal MUST detach the cluster on the hub, in the order of the
  vendor, and end only when the agent is gone from the cluster. When the hub does not know
  the cluster any more, it takes only the agent away. The hub then deletes all that it
  brought to the cluster, so while it has other work there than the agent, its add-ons and
  its backup, the removal MUST fail before it changes anything (`addons.not-ready`). The same
  holds while the cluster still works for another hub than the primary.
- **CLUSTER-ADDONS-49** Some time after a cluster came to another hub, its agent deletes what
  the old hub brought and the new one does not have. So the add-on MUST NOT move a cluster
  to the primary while another hub of the group brings such work to it (`addons.not-ready`).

## Kinds

- `Addon`: `addon.yaml` in `addons/acm/`, `addons/acm-backup-storage/`,
  `addons/acm-backup-schedule/` and `addons/acm-member/`, each with its inputs
