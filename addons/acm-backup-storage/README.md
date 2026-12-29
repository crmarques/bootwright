# acm-backup-storage

Connects the backup of an Advanced Cluster Management (ACM) hub to a bucket. Bind it to
**each** hub of a pair, with the same bucket: the passive hub then has everything that a
restore needs, and proves each minute that it can read the place. It delivers
`hubBackupStorage`. What makes the backups is
[`acm-backup-schedule`](../acm-backup-schedule/README.md).

| Step | Does |
| --- | --- |
| `login` | Brings the access key into the form that Velero reads |
| `credentials` | The Secrets `cloud-credentials` and `backup-storage-trust` in `open-cluster-management-backup` |
| `storage` | The `DataProtectionApplication` `hub`. OADP starts Velero from it. The step waits until the `BackupStorageLocation` `default` is `Available`: Velero has listed the bucket. |

## What must exist before

- The add-on `acm` with OADP 1.6.2 or later, and so OpenShift 4.22 or later. Older ones
  cannot take the authority of the storage from a Secret.
- A bucket that nothing else uses, and a user for it alone. Name the `Bucket` in the input
  `bucket` when Bootwright makes it. Without this input, the bucket can be anywhere, on a gateway that
  takes the region `us-east-1`.

## Who can read the bucket

A backup holds the logins with which a hub reaches its clusters, and Velero does not
encrypt it. **Whoever reads the bucket is an administrator of every managed cluster.** So
its owner is a user of its own, and nobody else gets the key. Whoever reads the Secrets of
the namespace `open-cluster-management-backup` on any of the hubs has the same power.

## Where the bucket belongs

It must live on when the site of the active hub is lost. A stretched Ceph does that. When
the whole Ceph is lost, its backups go too: then the hubs are built again from the input
files and Git, and each cluster is joined to them again. A bucket outside of both sites
has neither problem.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep Velero running. |
| Renew the key | Put the new key into the Secret `cloud-credentials` of **each** hub, then `oc rollout restart deployment/velero -n open-cluster-management-backup` |
| Renew the authority | Change the Secret `backup-storage-trust` of each hub. |
| Upgrade | OADP belongs to the add-on `acm`. |
| Backup | It holds no data: only the bucket does. |
| Restore | Not needed: install it again with the same bucket. The backups in it appear by themselves. |

Vendor: [business continuity of
ACM](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/),
[OADP](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/backup_and_restore/oadp-application-backup-and-restore).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. The removal takes Velero and
both Secrets away. The bucket and the backups in it stay.

## Not proved yet

The content ran on two small Kubernetes clusters with OADP 1.6.3 in its public build and
the object gateway of IBM Ceph 9.9.2: both were `Available` after half a minute, and the
removal did what is said here. It never ran on OpenShift, with the operator of Red Hat or
through the whole of Bootwright.
