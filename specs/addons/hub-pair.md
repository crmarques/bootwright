# A pair of hubs

- **Area:** `cluster-addons` (rules `CLUSTER-ADDONS-n`)
- **Owns:** The add-ons `acm`, `acm-backup-storage` and `acm-backup-schedule`: a hub, the
  place of its backups, and who makes them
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

So the other hub has everything that a restore needs, long before somebody needs it. What
the active hub changed after its last backup is lost with it. The workloads and their data
are not in the backup.

A single hub can have the same: then `acm-backup-schedule` is bound to this cluster.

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

## Kinds

- `Addon`: `addon.yaml` in `addons/acm/`, `addons/acm-backup-storage/` and
  `addons/acm-backup-schedule/`, each with its inputs
