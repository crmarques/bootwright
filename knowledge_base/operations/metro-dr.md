# Metro disaster recovery with Data Foundation

Bootwright builds the clusters, the stretched Ceph and the hubs, joins the clusters of a
[group](../../specs/gitops/groups.md), makes and proves [the
pair](../../addons/metro-dr-pair/README.md), and lets the hub [place the
group](../../addons/metro-dr-placement/README.md). Fail-over and recovery stay the work of a
person with the tools of the vendor.

- **Rules:** METRO-DR-1, METRO-DR-5 to METRO-DR-7, METRO-DR-10 to METRO-DR-13
- **Source:** documents and sources of the vendors, read in 2026. Check the releases
  again before you use it.
- **Seen in a lab:** the backup of a hub and its restore with the backup operator of ACM, on
  [two small clusters](../../addons/acm-backup-schedule/README.md#not-proved-yet) without a DR
  operator. And what this page marks as seen: with the open-source DR operator (Ramen 4.22),
  Open Cluster Management 2.11, Argo CD 3.3 and Ceph 20, on three small clusters. There, a
  script took the place of the backup operator. Never with OpenShift, ACM or Data Foundation.

**Read this before you restore a hub. Nothing of Bootwright stops a wrong restore: it runs with
the tools of the vendor.** A backup can have an old fence and an old place of a group. The hub
obeys both, minutes after the members joined it. In a lab, it cut off a member that was well,
and moved the group away from it. Another time it started a group on the other member while the
group still ran, and nobody had fenced anything. So always, in this order:

1. A member that does not answer is **turned off**, or [blocked at the
   storage](#block-a-member-at-the-storage). Without contact, it can still run and write.
2. The backup comes back **without the members**. Then a person takes the fence away from all.
3. Only now the members join. **From then on, nobody restores anything else**: with the
   resources, the old fence and the old place come back once more, and the hub obeys them again.

[Restore a hub in two steps](#restore-a-hub-in-two-steps) has the commands.

## Before you decide

- [Red
  Hat](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.22/html/4.22_release_notes/deprecated_features)
  deprecates an external Red Hat Ceph Storage with ODF in 4.22. The last release that
  supports it is 4.23. Ask IBM about its own plan for Fusion.
- The recovery of a **hub** is only a Technology Preview, in the guides of [Red
  Hat](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.22/html/configuring_openshift_data_foundation_disaster_recovery_for_openshift_workloads/metro-dr-solution)
  and
  [IBM](https://www.ibm.com/docs/en/fusion-software/2.13.0?topic=foundation-requirements-enabling-metro-dr).
  The backup and restore of a hub alone is no preview. The preview is the recovery
  together with workloads that Metro-DR protects.
- Get the combination confirmed in writing: OpenShift, FDF, Ceph, ACM with its engine,
  OADP and OpenShift GitOps. The [support matrix of
  IBM](https://www.ibm.com/support/pages/support-matrix-ibm-fusion-sds-versions) does
  not confirm the topology.
- Less than 10 ms between the data sites, and an arbiter on a third site.
- A Git server inside the group is gone until it was moved. Until then no engine reads
  anything, not even the content of the Git server itself. Keep the controller with its
  copies at the third site.

## Parts and their owners

| Part | Who does it |
| --- | --- |
| Two clusters on two sites, one stretched pool, one export per site | FDF and Ceph. The exporter of the vendor runs once per site: the same `--rbd-data-pool-name`, another `--run-as-user`, the own `--rgw-endpoint`. |
| A bucket for the records of the product, on each of the two clusters | The Orchestrator claims it from the class `openshift-storage.noobaa.io`. So the Multicloud Object Gateway must run there, also when Ceph has a gateway of its own. |
| One hub per site | ACM, OADP, FDF Multicluster Orchestrator. Only **one** hub writes backups, to a place that outlives either site. |
| Pair and policy | The add-ons `metro-dr-operator` and `metro-dr-pair`. From their `MirrorPeer`, the orchestrator makes a `DRCluster` for each member. |
| Protection of a group, with all its workloads | The add-on `metro-dr-placement`. [One application by itself](one-application.md) needs the same four objects. |

## Traps

- Both clusters need the same block pool **from the start**. A volume never changes its
  pool. The product does not notice two pools: it compares only the id of Ceph. The
  volume then does not attach on the other cluster
  ([add-on](../../addons/fdf-external-ceph/README.md#one-pool-or-several)).
- Use the default storage class and the default RADOS namespace for protected volumes. With
  an external Ceph, IBM supports [no other
  ones](https://www.ibm.com/docs/SSFETU_2.14.0/odf/openshift-workloads/unsupported_features_in_metro-dr.html).
- With an external Ceph, IBM protects only applications that ACM placed, and [no discovered
  ones](https://www.ibm.com/docs/SSFETU_2.14.0/odf/openshift-workloads/create_sample_application_for_testing_disaster_recovery_solution_mdr.html).
- **The user of a pod is another one on the other cluster.** OpenShift gives each namespace a
  range of user numbers, a group and an SELinux level, and pods without a number of their own
  take the first of the range. The same namespace has another range on each cluster. After a
  move, the files on the volume belong to a user that the pod is not, and PostgreSQL, for
  example, does not start. This is true for every workload with a volume. Two ways out, both
  before the first start:

  | Way | How |
  | --- | --- |
  | A fixed number in the pod | `runAsUser`, `runAsGroup` and `fsGroup` in the workload. The SCC `restricted-v2` refuses a number outside of the range, so its account needs `nonroot-v2`, from an administrator. The add-on [gitlab](../../addons/gitlab/README.md) does it. |
  | The same range on both clusters | The three annotations `openshift.io/sa.scc.uid-range`, `openshift.io/sa.scc.supplemental-groups` and `openshift.io/sa.scc.mcs` in the namespace, from Git, when it is created. OpenShift then leaves the namespace alone. Give all three: it adds none that is missing. Take a range outside of 1000000000 to 1999999999, which it gives to nobody. |

  Red Hat describes the trap for a restore on another cluster, and says to [make sure of the
  range](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/administer-oadp_cluster_to_cluster_uid_and_gid_ranges).
  With another SELinux level, the first start sets the label of every file again. That works
  by itself, and takes long with many files.
- The product moves a StatefulSet only when its claims go with it:
  `persistentVolumeClaimRetentionPolicy` with `whenDeleted: Delete`. Without it, the move
  waits until a person deletes the claims. But outside of a move, the same deletion loses the
  data, unless the volume has the policy `Retain`. Seen in a lab.
- `spec.cidrs` of both `DRCluster` objects must hold the address of **every** client of
  the storage, also of control plane nodes that run pods. Else the fence misses one. Without
  any address, the hub still calls the `DRCluster` `Validated`. With a net so wide that the
  other member is in it, too, and a fence would cut off both (both seen). `metro-dr-pair`
  finds this when it runs. After a new node, add its address by hand.
- `s3BucketNotFound … send request failed` at a `DRCluster` means most of the time that the
  hub does not trust the certificate of the object store (seen). `caCertificates` in the
  profile of the store does not help ([trust](../../addons/metro-dr-pair/README.md#trust)).
- A policy that was valid can become invalid later, for example `none of the DRClusters are
  validated` (seen). Look before each planned move.
- The `Placement` needs the annotation
  `cluster.open-cluster-management.io/experimental-scheduling-disable: "true"` before
  the protection.
- Never change a pair that works, for example from synchronous to asynchronous.
- **Never put into Git where a workload is, or whether a member is fenced.** The place is in
  three fields of the `DRPlacementControl`: `preferredCluster`, `action` and
  `failoverCluster`. Seen with Argo CD on the hub: with `clusterFence: Unfenced` in Git, the
  fence of a person was gone within 6 seconds. With the place in Git, a move went back halfway,
  and the workload stayed down while the hub said that all is well. Ignoring the difference is
  no way out: a later sync makes Argo CD the owner of these fields. Leave them out of the
  files.
- For everything else in Git, `sync` of its `GitRepository` decides whether Argo CD puts back
  what a person changed. Only for the Git server and what it needs, `selfHeal` and `prune` are
  always off (ENGINE-74). A new commit changes the objects in any case: make none during a
  fail-over.
- The guide of ACM restores a lost hub with one `Restore`, with `latest` for the managed
  clusters, the credentials and the resources
  ([source](https://github.com/stolostron/rhacm-docs/blob/2.17_prod/backup_restore/backup_restore_activation.adoc)).
  **Never do this with a pair**: it needs [two steps](#restore-a-hub-in-two-steps). Nothing has
  to be restored on the passive hub before.
- An imported cluster comes back by itself only when the `BackupSchedule` has
  `useManagedServiceAccount: true`. Else it stays `Pending Import` until somebody
  [joins it by hand](../../addons/acm-member/README.md#join-again-by-hand).
- **One day after a cluster came to another hub, its agent deletes what the old hub
  brought**, except the objects that a `ManifestWork` of the new hub brings too. The
  protection of volumes comes that way. In a lab, a workload that nobody had taken over yet
  went down at this moment. The default is one hour. The add-on `acm` sets a day with
  `appliedManifestWorkEvictionGracePeriod` in the `KlusterletConfig` `global`, and it only
  helps when it is there before the loss. Look on the cluster:
  `oc get appliedmanifestworks -o custom-columns=NAME:.metadata.name,SINCE:.status.evictionStartTime`.
  Each work of the old hub has a time there, and keeps it. It is safe when a second entry
  ends with the same name and has no time.
- A `BackupSchedule` does not start while a `Restore` works, and stops with
  `BackupCollision` when another hub wrote last to the same place. So after an old hub came
  back, both stop, one after the other
  ([repair](../../addons/acm-backup-schedule/README.md#two-hubs-made-backups)).
- A `Restore` does not start while a `BackupSchedule` works on the same hub. It ends at once
  as `FinishedWithErrors` (seen). A new one starts when the schedule is `Paused`.
- The restore of the passive hub also brings Secrets. Before it, make sure that it
  cannot manage the clusters or write a second backup.
- "Enabled" does not say that a backup is new. Look at the time of the last good one.
- The product looks at a fence only from time to time. A fail-over that was asked before the
  phase of the `DRCluster` was `Fenced` waited more than 7 minutes. With the object store of the
  lost site dead too, the fence itself had not begun after 3 minutes, and nothing said so. Any
  new annotation wakes the `DRPlacementControl` at once, and also the `DRCluster`: the second
  one began the fence (all seen).
- **The backup of a hub has the fence as it was**, and the place of each group. The hub that
  gets it obeys as soon as the **other** member has joined it. An old `Fenced` cuts off a member
  that is well, two minutes after it joined or when the hub looks the next time. All that uses
  the storage there stops. With an old fail-over in the backup, the hub then moves the group: it
  was down for three minutes, and no write was lost (seen).
- An old `Unfenced` lifts a fence, and is a trap of its own: while the hub lifts the fence,
  Ramen sets the condition `Fenced` of the member to `True`, and a fail-over asks for nothing
  else. In a lab, the hub said `current home cluster west is not fenced`, and 30 seconds later
  it moved the group all the same, because the backup had an old fail-over. Another time the
  lift was faster than the next look, and the hub waited (both seen, and read in the sources).
  So, for both values:

  - [End each fence](../../addons/metro-dr-pair/README.md#end-a-fence) to its last step, so that
    no value is left. Until then, `bootwright apply` fails.
  - After each fence, each end of one, and each move, wait until one more backup has ended
    before you do anything else on the hubs.
  - Restore [in two steps](#restore-a-hub-in-two-steps).
- **A fence only stops what has a volume.** In a lab, a member lost its way to the hub and went
  on. One second after the command of the fence, nothing could write to a volume there any more,
  and no write was lost. But a workload of the group without a volume ran on both members, until
  the hub reached the lost one again (seen). When two of it do harm, turn the machines off.
- **A hub can cut itself off.** A hub on virtual machines of a member has its disks in the same
  storage. When it fences this member, it stops too, and nobody lifts the fence. So first make
  the hub on the other site active, and then fence.
- While `clusterFence` has any value, also `Unfenced`, the pair cannot be removed: both
  `DRCluster` objects stay `Terminating` (read in the sources).
- Never ask for `Relocate` before `PeerReady` is true. The workload blocks itself. The way out
  was `Failover` again to the member where it runs, and then `Relocate` (seen).
- **`Completed` does not say that the group runs.** The hub brings the root after it, up to
  three minutes later. Wait for the pods before you ask for the next move or stop the hub. A
  group that was moved away again before it started leaves its claims behind, because no
  application there owns them, and the hub says `Cleaning Up` for ever. When this member says
  `secondary` (`oc get volumereplicationgroups -A -o wide`), no pod of the group is there and
  its volumes have the policy `Retain`, delete its claims there (seen).

## One site is lost

Example: site 1 had the active hub and the Git server. In a lab, steps 1 to 4 and 7 ran in this
order, and then the return of the lost member. The Git server was outside of both sites there,
and the hub moved a small stand-in for GitLab: nine minutes without service, and no write was
lost.

| | Do | Why now |
| --- | --- | --- |
| 1 | **Turn the machines of site 1 off** through their hardware controllers, or [block them at the storage](#block-a-member-at-the-storage). Do it before any hub gets a member, also when the site looks dead. | A site that is only cut off from you can still write. The fence of the product needs a hub that works. |
| 2 | Make the hub on site 2 the active one, [in two steps](#restore-a-hub-in-two-steps). When it is the active one already, go to step 3. | Only a hub can move workloads. What changed on the lost hub after the last backup is gone: compare its content with Git. |
| | Wait until this hub reports the member that is left as available, and join it [by hand](../../addons/acm-member/README.md#join-again-by-hand) when it stays `Pending Import`. Then see that it knows [where each group is](#where-a-group-is), **within one day**. | After a day, the member throws away what the old hub brought, also a group that runs there. |
| 3 | Only now, and from the hub that step 2 made active, fence the lost member with the product: `oc patch drcluster <member> --type merge -p '{"spec":{"clusterFence":"Fenced"}}'`. **Wait until its `status.phase` is `Fenced`**. When that takes more than a minute, wake the hub every 30 seconds: `oc annotate drcluster <member> --overwrite "look=$(date +%s)"`. When `spec.cidrs` there is empty, first [write the addresses](#block-a-member-at-the-storage) into it. | Else two members could write one volume, and an earlier fail-over waits for minutes. A hub that runs on the lost member would cut itself off. |
| 4 | Fail each group over that ran on the lost member: `oc patch drplacementcontrol <group> -n openshift-gitops --type merge -p '{"spec":{"preferredCluster":"<lost member>","action":"Failover","failoverCluster":"<member that is left>"}}'`. Without `preferredCluster`, the product ignores it (seen). Begin with the group that has the Git server, and [start this one by hand](../../addons/gitlab/README.md#when-a-hub-moves-it). | The engine there cannot read Git before the Git server runs. Then the other workloads follow by themselves. |
| | What nothing places is started [by hand](../../addons/gitlab/README.md#move-it-to-the-other-member). | No hub knows it. |
| 5 | See that its name leads to the new place. A shared address of a load balancer does this by itself. | A name in DNS can still lead to site 1. |
| 6 | See that the new active hub makes backups. Its schedule comes with the content of the group, when Git is back. | The next loss needs one. |
| 7 | Name the members that took over in `primaryRef` of their groups. Drop with `bootwright forget` what will not come back as it was. For a lost member that is not forgotten, wait until it answers and is cleaned: before that, `apply` stops with `safety.unknown`. Then run `bootwright capture` and `bootwright apply`. | What named the old hub is connected to the new one. What was forgotten can only be built again. |

Keep the fence until the machines of site 1 are off. What was forgotten is built again, and
its machines stay off until then. For what was not forgotten:

- Keep the machines of the old hub **off**. They start by themselves with their host, and
  the old hub believes that it is the active one. Clean it or build it again, then make it
  the passive hub.
- As soon as a lost member answers, **join it to the new hub [by
  hand](../../addons/acm-member/README.md#join-again-by-hand)**. It still asks the lost hub. In
  the lab, nothing else brought it to the new one.
- **Delete nothing of a protected group on the lost member**: no root, no application, no
  content, no volume claim. The operators there must first know that it is the second one. Wait
  until the hub reaches it again, and `oc get volumereplicationgroups -A -o wide` there says
  `secondary` as the wanted state. When the claims went before that, the product deleted its
  records of the volumes in **both** object stores. The hub said that all is well, and the next
  planned move arrived without the volume (seen). The data itself was still in Ceph.
- Then the hub deletes the old root there, and all of the group goes with it. A new hub may
  not know the old root. When it is still there ten minutes after `secondary`, delete it there,
  and nowhere else:
  `oc --kubeconfig <lost member> delete application root-<group>-<lost member> -n openshift-gitops`.
- Of a group that nothing places, delete the root and its applications **before** the member
  reaches the storage or Git: its engine would apply the workloads a second time. When the
  machines were only turned off, [block them](#block-a-member-at-the-storage) before they start.
- Only when no pod of these workloads is left there, [end the
  fence](../../addons/metro-dr-pair/README.md#end-a-fence), to its last step: **each node of the
  member restarts**. For a pod that stays `Terminating`, restart its node first. Do not wait for
  the volume claims and the root: behind the fence, they cannot go (seen). When `PeerReady` is
  true again and one more backup has ended, workloads can move back.

## Block a member at the storage

A fence does the same through a hub. Without one, do it in `cephadm shell` on a host of the
Ceph cluster, for **each** address with which a node of this member reaches the storage, also
those of the control plane. A hub that works has them in `spec.cidrs` of the `DRCluster`. Else
take them from the input files of the machines.

```sh
ceph osd blocklist range add <address>/32 157680000
ceph osd blocklist ls
```

The number is five years in seconds. Without it, the block ends after an hour. The list must
show each address. `ceph osd blocklist range rm <address>/32` takes a block away. **So does the
product**: `Unfenced` at the `DRCluster` lifts the block of each address in its `spec.cidrs`.
Yours looks the same in the list, so expect that it goes too (never tried).

When the hub shall fence a member and its `spec.cidrs` is empty, write all of them at once:

```sh
oc patch drcluster <member> --type merge \
  -p '{"spec":{"cidrs":["<address>/32","<address>/32"]}}'
```

## Restore a hub in two steps

With a pair, this takes the place of steps 4 to 6 of
[acm-backup-schedule](../../addons/acm-backup-schedule/README.md#the-active-hub-is-lost). When
you follow only that page, or restore in one step, **nothing stops you**, and the hub can start
a group twice. Every `oc` here is for the hub that takes over.

1. Turn the lost hub off. **Turn each member that does not answer off too, or [block it at the
   storage](#block-a-member-at-the-storage)**, also when you think that only the hub is lost.
   Then do steps 2 and 3 of the other page: no old `Restore` is left, and the backups are whole.
   When you have to write names in place of `latest`, take those of one set below.
2. **`oc get managedclusters` must not show a member of the pair.** When it shows one, somebody has
   done these steps already: apply nothing here, and go on with step 5. Else bring back
   everything but the members:

   ```sh
   oc apply -f - <<'EOF'
   apiVersion: cluster.open-cluster-management.io/v1beta1
   kind: Restore
   metadata:
     name: takeover
     namespace: open-cluster-management-backup

   spec:
     cleanupBeforeRestore: None
     veleroManagedClustersBackupName: skip
     veleroCredentialsBackupName: latest
     veleroResourcesBackupName: latest
   EOF
   ```

   Wait until it is `Finished`:
   `oc get restore.cluster.open-cluster-management.io -n open-cluster-management-backup`.
   `FinishedWithErrors` is an end too: read `status.lastMessage`, correct the cause, delete the
   object, and do this step again. Leave a finished one there. It never works again (seen).
3. Take the fence away from both members, **whatever its value is**:

   ```sh
   oc patch drcluster <member> <other member> --type merge -p '{"spec":{"clusterFence":null}}'
   ```

   It must say `patched` for both. A member that is cut off stays cut off at the storage (seen).
   Only the hub does not know it any more, and you fence it again after step 5.
4. Now the members join. **From here on, never apply a `Restore` with resources again**, neither
   `takeover` nor the one of the other page: two seconds later, the old fence and the old place
   are back (seen).

   ```sh
   cat > restore-members.yaml <<'EOF'
   apiVersion: cluster.open-cluster-management.io/v1beta1
   kind: Restore
   metadata:
     name: members
     namespace: open-cluster-management-backup

   spec:
     cleanupBeforeRestore: None
     veleroManagedClustersBackupName: latest
     veleroCredentialsBackupName: skip
     veleroResourcesBackupName: skip
   EOF
   left=$(oc get drcluster \
     -o jsonpath='{range .items[*]}{.metadata.name}={.spec.clusterFence}{"\n"}{end}') &&
     echo "$left" &&
     [ "$(grep -c '=$' <<<"$left")" = 2 ] && [ "$(wc -l <<<"$left")" = 2 ] &&
     oc apply -f restore-members.yaml ||
     echo 'STOP: do step 3 again'
   ```

   You must see the names of both members with **nothing behind the `=`**, and then
   `members created`. When a fence is left, when a member is missing, or when the hub gives no
   answer, it says `STOP`, and no member joins. When a name is missing also after step 3, the
   backup was not whole: delete `takeover`, and do step 2 with the names of an older set.

   Wait until `members` is `Finished` too. After `FinishedWithErrors`, correct the cause, delete
   **only `members`**, and do this step again. When its message names a `BackupSchedule` that is
   active, first pause that, as step 5 of the other page says.
5. `oc get managedclusters` must show each living member as available. Join one that stays
   `Pending Import` [by hand](../../addons/acm-member/README.md#join-again-by-hand). Then look
   [where each group is](#where-a-group-is), **within one day**.
6. `oc get applications -n openshift-gitops` must show the root of the group of the hubs,
   `root-<group>-<lost hub>`. With ACM 2.17, it does not come with the members (seen), and then
   nobody makes backups. This brings it, and no fence. When it is there, this changes nothing:

   ```sh
   oc apply -f - <<'EOF'
   apiVersion: velero.io/v1
   kind: Restore
   metadata:
     name: root
     namespace: open-cluster-management-backup

   spec:
     scheduleName: acm-resources-generic-schedule
     labelSelector:
       matchLabels:
         cluster.open-cluster-management.io/backup: cluster-activation
   EOF
   ```

7. Go on with step 7 of the other page. When this hub has made a whole backup of its own, delete
   the three objects, so that none is left for the next time:

   ```sh
   oc delete restore.cluster.open-cluster-management.io/takeover \
     restore.cluster.open-cluster-management.io/members restore.velero.io/root \
     -n open-cluster-management-backup --ignore-not-found
   ```

These blocks ran as they stand here, with the backup operator of ACM in public builds of 2.16
and 2.17, and with an old `Fenced`, an old `Unfenced` and an old place in the backup. No
`ManagedCluster` came back before both fences were gone: not with one left, and not while the
hub gave no answer. The members themselves and the DR operator were not in this lab.

## Where a group is

Read this after the backup of a hub was restored, and when a message sends you here. The hub
knows only from three fields of its `DRPlacementControl` where a group is: `preferredCluster`,
`action` and `failoverCluster`. A backup has old ones, and a new hub has none. While they do not
fit, the hub waits, and the group goes on where it runs, when [no old
fence](#restore-a-hub-in-two-steps) came back with them. **But only for one day** after its
members came to this hub: then they [throw away](#traps) what the old hub brought. The group
stops, and it can lose volumes that were made after its first protection.

1. **Look on both members where the group really runs.** The hub cannot tell you.

   ```sh
   oc --kubeconfig <member> get pods,pvc -n <namespace>
   oc --kubeconfig <member> get volumereplicationgroup <group> -n <namespace> \
     -o jsonpath='{.spec.replicationState} {.spec.action}{"\n"}'
   ```

   | They say | The group is |
   | --- | --- |
   | One member is lost. The other one says `secondary` and has no pod of it. | on the lost one. It is down, or it still runs where you cannot see it. **Here a fence is right**: go to step 3 of [One site is lost](#one-site-is-lost). |
   | Both members are lost. | not known. Fence neither. When one answers, begin here again. When both were built again, [the group begins empty](../../addons/metro-dr-placement/README.md#without-bootwright). |
   | `primary` on one | there. The next word, if any, is the last move. |
   | anything else | [below](#when-the-members-do-not-say-it) |

2. Look what the active hub was told, and what it waits for:

   ```sh
   oc get drplacementcontrol <group> -n openshift-gitops \
     -o jsonpath='{.spec}{"\n"}{.status.phase} {.status.progression}{"\n"}'
   ```

   **When the hub says `current home cluster <member> is not fenced`, and the group runs on this
   member, as you saw in step 1, do NOT fence it.** The hub follows an old request. The fence
   takes the storage from the group and from all else that runs there.

   | The hub was told | Then it | Do |
   | --- | --- | --- |
   | what fits, as in step 3 | takes the group over where it is. Nothing stops. | Step 4 |
   | nothing | waits (`WaitForUser`) | Step 4: when both members answer, `apply` says it. Else step 3. |
   | the other member, alone or with `Relocate` | waits (`WaitForUser`) | Step 3 |
   | `Failover` to the other member | asks for the fence (`WaitForFencing`) | Step 3, and **no fence** |

3. Tell the hub, with the fields of the right row. This moves nothing. `bootwright apply` fails
   with the same command, and with the right names in it.

   | The member with the group says | Fields |
   | --- | --- |
   | `primary Failover` | `"preferredCluster":"<other member>","action":"Failover","failoverCluster":"<this member>"` |
   | `primary Relocate` | `"preferredCluster":"<this member>","action":"Relocate","failoverCluster":null` |
   | `primary` | `"preferredCluster":"<this member>","action":null,"failoverCluster":null` |

   ```sh
   oc patch drplacementcontrol <group> -n openshift-gitops --type merge \
     -p '{"spec":{<fields>}}'
   ```

4. After a restore, first finish its steps 6 and 7: before that, this `apply` waits in vain. Then
   name the hub and the member in `primaryRef` of their groups, and run `bootwright capture` and
   `bootwright apply`. It ends well only when the protection is whole again.

### When the members do not say it

| They say | What it is | Way on |
| --- | --- | --- |
| `primary` on one, and pods of the group on both. Some wait with `rbd image … is still being used`. | The hub moved the group while it still ran, because of an [old fence](#restore-a-hub-in-two-steps). As long as they wait, nothing is lost. | On the member that says `secondary`, delete the root: `oc --kubeconfig <this member> delete application root-<group>-<this member> -n openshift-gitops`. The group stops there, and starts on the other one with all its data (seen). When both already write, stop both, and compare the data before you go on. |
| `primary` on both | A lost member came back, and heard of no hub since. | The fence of the old one stays. The right one is where the group was moved to, most of the time with `Failover`. Look which one has the newer data. Then step 3 for this one: the hub makes the other one the second (seen). |
| `secondary` on both | The hub was lost in the middle of a move. The group runs nowhere. The volumes are in Ceph, and their records in the object stores. | Ask the vendor. The product lets only a `Failover` through, and asks for a fence of the other member, with all that runs there (read, never tried). |
| nothing, and both have volume claims | It was moved by hand before, and an old copy is left. | Find the one with the newer data. **Both can be the same image in Ceph**: give the volumes of the old copy the policy `Retain`, and only then delete its claims. Then run `bootwright apply`. |
| nothing, and no claim is left. The other member says the same, or is lost. | The day is over, or the group was deleted. | **Never set `preferredCluster` alone, and ask for no fail-over**: when an object store has no record of the group, the hub starts it with empty volumes (seen). See that both stores have the [records](../../addons/metro-dr-placement/README.md#the-copies-are-gone), then ask the vendor. |

## Drills

| Drill | See before you go on |
| --- | --- |
| Planned move | Both clusters are healthy. Afterwards the place, the data and the traffic are right. |
| Loss of one site | The other site has quorum, paths and room. The hub on the other site is active **before** the fence, also when the old one still works. The lost one is fenced **before** the fail-over. |
| The active hub is lost too | The old one cannot write any more. Then restore on the passive one [in two steps](#restore-a-hub-in-two-steps), and compare the protected applications with Git. |
| The Git server is lost | Stop the affected syncs. Bring Git back, then check commit, login and rights. |
| The old hub comes back | Take its writers away first, then one backup owner, then a new passive copy. |

Vendor: [business continuity of
ACM](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/pdf/business_continuity/Red_Hat_Advanced_Cluster_Management_for_Kubernetes-2.16-Business_continuity-en-US.pdf),
[sample
application](https://github.com/red-hat-storage/ocm-ramen-samples/tree/main/workloads/deployment/odr-metro-rbd).
