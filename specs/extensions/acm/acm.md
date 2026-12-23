# Advanced Cluster Management

- **Extension:** `acm` (rules `ACM-n`)
- **Implements:** `Gate`
- **Add-ons:** `acm`, `acm-ceph-backup-storage`, `acm-backup-storage`,
  `acm-backup-schedule`, `acm-passive-sync`, `acm-gitops-registration`
- **Owns:** The fleet hub: its add-ons, the proof of each member, hub backup
  and what a cascade keeps
- **Related:** `gitops/fleet.md`,
  `gitops/bindings.md`, `gitops/packages.md`,
  `lifecycle/retirement.md`,
  `gitops/compatibility.md`
- **Background:** `knowledge_base/openshift/acm-hub.md`,
  `knowledge_base/openshift/operators-and-olm.md`

## Model

Red Hat Advanced Cluster Management for Kubernetes manages member clusters
from a hub.

| Word | Meaning |
| --- | --- |
| hub | A cluster where the `acm` add-on installed `MultiClusterHub`. It delivers `fleetHub`. |
| `ManagedCluster` | The entry of one member on the hub. |
| `Placement` | The resource with which the hub places content on members by label, from content that people keep in Git. |

A person fails over to a passive hub with the vendor's own procedure.

The `hub` step of `acm` has two gates: one with `extension: openshift`, which
approves the multicluster engine, and one with `extension: acm`, which proves
the members of a Fleet.

| Add-on | Target | Requires | Delivers | Purpose |
| --- | --- | --- | --- | --- |
| `acm` | KubernetesCluster (openshift) | | `fleetHub` | Install the hub and approve its initial multicluster engine installation. |
| `acm-ceph-backup-storage` | KubernetesCluster (openshift) | `fleetHub` | `hubBackupStorage` | Store ACM management backups in a dedicated object bucket through OADP. |
| `acm-backup-storage` | KubernetesCluster (openshift) | `fleetHub` | `hubBackupStorage` | Connect ACM hub backups to an independent S3-compatible store through OADP. |
| `acm-backup-schedule` | KubernetesCluster (openshift) | `hubBackupStorage` | `hubBackupSchedule` | Schedule management state backups on the active ACM hub. |
| `acm-passive-sync` | KubernetesCluster (openshift) | `hubBackupStorage` | | Restore passive management state without activating managed clusters. |
| `acm-gitops-registration` | Fleet | `fleetHub` and `gitOpsEngine` on the active hub, `gitOpsEngine` on each member | `fleetGitOps` | Register Fleet members with the existing GitOps instance on the active hub. |

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Install the hub | OLM `Subscription` of `advanced-cluster-management`, an approved `InstallPlan`, then `MultiClusterHub` | [Installing ACM](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.13/html/install/installing) |
| Read the members (ACM-1) | `ManagedCluster` and its `id.openshift.io` claim | [ManagedCluster](https://open-cluster-management.io/docs/concepts/cluster-inventory/managedcluster/) |
| Connect the backup storage | OADP `DataProtectionApplication` with its credentials `Secret`; the `BackupStorageLocation` is observed | [Business continuity](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html-single/business_continuity/index) |
| Schedule backups | `BackupSchedule` | [Business continuity](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html-single/business_continuity/index) |
| Restore passive state | `Restore` | [Business continuity](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html-single/business_continuity/index) |
| Register the members with GitOps | `Placement` and `GitOpsCluster` | [ACM GitOps overview](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/gitops/gitops-overview) |
| Remove the hub | The vendor's uninstall of the hub, run by a person: no cascade deletes it (ACM-7) | [Installing ACM](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.13/html/install/installing) |

## Rules

### Proof of members

- **ACM-1** Before each delivery to a Fleet (FLEET-22), the `check` of the
  gate of `acm` MUST pass only when each member has a `ManagedCluster` on the
  active hub that is accepted and available, whose `id.openshift.io` claim
  equals the recorded cluster ID, and whose import is under the native owner
  that `Fleet.spec.importOwner` names. Anything else blocks the
  delivery (`safety.unknown-state`).
- **ACM-2** The gate of `acm` MUST have no `approve`: it only reads. When the
  core calls it without members, in an ordinary run of the `hub` step, `check`
  passes with no effect.

### Hub backup

- **ACM-3** `acm-ceph-backup-storage` MUST use a dedicated RGW bucket and the
  same prefix on the participating hubs, and place the gateway CA with the OADP
  credentials on each hub.
- **ACM-4** Backups MUST NOT be scheduled before a storage location is
  available.
- **ACM-5** Passive sync MUST be a separate opt-in, only after a complete
  backup and a standby with no active writer are verified. It restores
  management state and does not activate managed clusters.
- **ACM-6** The packages MUST reject an active schedule on a passive hub, and a
  passive restore on a declared active hub. A declared role never proves live
  ownership (FLEET-17).

A bucket on the protected storage system shares its failure domain: the loss of
that system takes the backups too.

### Removal

- **ACM-7** The extension MUST list the kinds of this table in
  `protectedResources`, so that no cascade deletes hub management, backup or
  disaster recovery resources (DESTROY-64).

  | Group | Kinds |
  | --- | --- |
  | `operator.open-cluster-management.io` | `MultiClusterHub` |
  | `apps.open-cluster-management.io` | `GitOpsCluster` |
  | `cluster.open-cluster-management.io` | `Placement`, `BackupSchedule`, `Restore` |
  | `oadp.openshift.io` | `DataProtectionApplication` |
  | `multicluster.odf.openshift.io` | `MirrorPeer` |
  | `ramendr.openshift.io` | `DRPolicy`, `DRCluster`, `DRPlacementControl` |

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| The hub (`MultiClusterHub`) and its imported members | The operators keep it running | Nothing to renew | The channel in Git, then `InstallPlan.spec.approved: true` | A passive hub and a `Restore` from the backups, by the vendor's procedure |
| Backups (`DataProtectionApplication`, `BackupSchedule`) | `BackupSchedule.spec.paused` | A new key of the bucket, and a new gateway CA, in the OADP `Secret` | With the hub | The same resources from Git, with the `Secret` |
| Passive sync (`Restore`) | Apply or delete the `Restore` in Git | As for backups | With the hub | From Git |
| The GitOps registration (`Placement`, `GitOpsCluster`) | Apply or delete them in Git | Nothing to renew | With the hub | From Git |

Vendor document: [Administrator tasks for
Operators](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/operators/administrator-tasks#olm-upgrading-operators).

## Kinds

- `Gate/implementation.yaml`: the gate implementation.
- `Fleet`: the hubs and the member clusters.
