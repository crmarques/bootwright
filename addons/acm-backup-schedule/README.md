# acm-backup-schedule

Makes the backups of an Advanced Cluster Management (ACM) hub at fixed times. Bind it to
the [group](../../specs/gitops/groups.md) of both hubs: then only the primary makes
backups. A single hub can have it too.

| Step | Does |
| --- | --- |
| `schedule` | The `BackupSchedule` `acm`. The first backup starts at once. |
| `backups` | The program `check-backups.py` waits until this backup ended well and every other hub of the group lists it. It changes nothing. |

What the active hub changes after its last backup is lost with it. The backup holds what
the hub knows: clusters, policies, placements, applications and the logins for them. It
does not hold the workloads or their data. The root of the cluster itself stays out of it,
and that of the group comes with the managed clusters
([more](../../extensions/argocd/README.md)).

## What must exist before

- The add-on `acm-backup-storage` on each hub of the group, with the same bucket
- The same ACM version on each hub

## Without Bootwright

| Task | How |
| --- | --- |
| Start | ACM keeps the schedule. |
| Look | `oc get backupschedule,backups.velero.io -n open-cluster-management-backup`. The policy `backup-restore-enabled` of ACM reports an overdue or failed backup. |
| Renew | Nothing to renew here. ACM renews the logins in the backup. |
| Start a backup now | Make the schedule again: `oc get backupschedule acm -n open-cluster-management-backup -o yaml \| oc replace --force -f -`. A backup starts at once. |
| Pause | Set `paused: true` in Git. This is **not** enough for a drill that restores while the active hub works: both would manage the same clusters. The vendor has [a procedure](https://github.com/stolostron/rhacm-docs/blob/2.17_prod/backup_restore/backup_active_restore_prepare.adoc) for that. |
| Change | `schedule` and `keepFor` in the folder of the group in Git. Backups must start at equal distances, such as each hour or each four hours, else the check calls them overdue. |
| Upgrade | It belongs to the add-on `acm`. |
| Backup | This add-on is the backup. |
| Restore | Below |

### The active hub is lost

**With a [Metro-DR pair](../metro-dr-pair/README.md), never apply the object of step 4.**
[Restore the hub in two
steps](../../knowledge_base/operations/metro-dr.md#restore-a-hub-in-two-steps), with the objects
there. The restore in one step can start a group a second time while the first one still writes,
also when the members have joined long ago. Nothing stops you.

1. **Turn the lost hub off**, so that it cannot come back by itself. Two hubs that work
   take the clusters away from each other, and soon neither makes backups (below).
2. On the other hub, look for a `Restore` that is left from an earlier time, and delete it.
   A finished one never works again, and still says `Finished`:

   ```sh
   oc get restore.cluster.open-cluster-management.io -n open-cluster-management-backup
   ```

3. Look at the backups there:

   ```sh
   oc get backups.velero.io -n open-cluster-management-backup \
     --sort-by .status.startTimestamp \
     -o custom-columns=NAME:.metadata.name,PHASE:.status.phase
   ```

   A hub lists new backups only once a minute, and `latest` takes the newest one of each part
   by itself. So look again after two minutes, else it can mix two sets (seen). `latest` also
   takes one that is `PartiallyFailed`. When the newest one of a part is not `Completed`, write
   in the next step the names of the last whole set instead of `latest`. The names of a set end
   with the same time, or a few seconds apart. The three fields take those that begin with
   `acm-managed-clusters-schedule`, `acm-credentials-schedule` and `acm-resources-schedule`. ACM
   finds the generic one by its time.
4. Apply this object there. **Not with a Metro-DR pair**: follow the page above, and come back
   to step 7.

   ```yaml
   apiVersion: cluster.open-cluster-management.io/v1beta1
   kind: Restore
   metadata:
     name: takeover
     namespace: open-cluster-management-backup

   spec:
     cleanupBeforeRestore: None
     veleroManagedClustersBackupName: latest
     veleroCredentialsBackupName: latest
     veleroResourcesBackupName: latest
   ```

5. Wait until its `status.phase` is `Finished` and `oc get managedclusters` shows each
   living cluster as available. One that stays `Pending Import` needs its content from this
   hub once more: [join it by hand](../acm-member/README.md#join-again-by-hand).
   `FinishedWithErrors` is an end too: read `status.lastMessage`, correct the cause, delete
   the object and apply it again. With a Metro-DR pair whose members have joined, this is only
   for `members`, the second object of the page above. One with resources brings the old fence
   and the old place of each group back.

   ACM refuses that while `oc get backupschedule -n open-cluster-management-backup` shows
   one that works, because the first try can have brought it. Then set `paused: true` in
   Git and wait until it is `Paused`. The newest backup is now one of this hub, so write the
   names of step 3 instead of `latest`. Take `paused` away in step 7.
6. Delete the `Restore`. What it brought stays:
   `oc delete restore.cluster.open-cluster-management.io takeover -n open-cluster-management-backup`
7. The root of the group came with the restore, so Argo CD applies the `BackupSchedule` on
   this hub. See that a new backup ends well.

   When the Git server is lost too, run `bootwright capture` first. It takes the content
   from the copy on the controller, and can end with exit code 1, because the lost things do
   not answer. Then apply the schedule from the folder of the input. Argo CD takes it over
   when Git is back:

   ```sh
   oc apply -k gitops-repos/<repository>/acm-backup-schedule/clusters/<group>/schedule
   ```
8. Drop the records of the lost hub: `bootwright forget --name Machine/<one>,Machine/<other>`,
   with all its machines. Else `apply` waits for its answer and fails. In the `ClusterGroup`,
   name this hub in `primaryRef`. Then run `bootwright capture` and `bootwright apply`. It
   also builds the lost hub again, as the passive one. As long as its machines are gone, only
   that part fails. A hub with `managed: false` is never built: take it out of `clusterRefs`
   until it is back, or what names the group fails with `safety.unknown`.

Never put a `Restore` into Git. The order with a lost site, storage and Git server is in
[Metro-DR](../../knowledge_base/operations/metro-dr.md#one-site-is-lost).

### Two hubs made backups

ACM looks every five minutes who wrote last into the bucket, and stops the schedule of a
hub that was not the last one. When a lost hub comes back, first one of the two stops, and
a few minutes later the other one. Both are then `BackupCollision`, for ever: **nobody
makes backups**.

1. Turn the old hub off again. Clean it or build it again before it becomes the passive one.
2. On the active hub, make the schedule again. A new backup starts at once:

   ```sh
   oc get backupschedule acm -n open-cluster-management-backup -o yaml | oc replace --force -f -
   ```

Vendor: [business continuity of
ACM](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/).

## Owner mark and removal

The mark is the label `bootwright.io/owner`. With the object, ACM deletes its schedules of
Velero. The backups stay in the bucket until they expire.

## Not proved yet

The content and the check ran on two small Kubernetes clusters, with the backup operator
of ACM and OADP 1.6.3 in their public builds, and IBM Ceph 9.9.2 as storage:

- The first backup was whole and visible on the other hub after 90 seconds.
- One hub was turned off, and steps 2 to 6 were followed on the other one. An old `Restore`
  was still there: it said `Finished` and brought nothing. The new one was `Finished` after
  6 seconds and brought a managed cluster, a policy, a placement, a login and the root of
  the group. All of it stayed when the `Restore` was deleted. The root of the lost hub
  itself did not come.
- The schedule was applied by hand on that hub, also with `oc apply -k` from such a folder.
  A new backup was there 10 seconds later. While it worked, ACM refused another `Restore`,
  and took it when the schedule was paused.
- The old hub came back twice, and all of [this](#two-hubs-made-backups) happened, with
  either hub as the first one that stopped.
- The storage was turned off, and the check named the failed backup. It was well again
  with the first backup after the repair.
- The [two steps](../../knowledge_base/operations/metro-dr.md#restore-a-hub-in-two-steps) for a
  Metro-DR pair were followed with the builds of ACM 2.16 and 2.17. A login that ACM keeps for a
  member came with the first step, and with the second one ACM made the import from it.

There was no real ACM in it: no cluster was imported again, and Argo CD did not run. It
never ran on OpenShift.
