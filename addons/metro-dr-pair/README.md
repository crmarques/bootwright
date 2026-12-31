# metro-dr-pair

Makes two clusters of a hub a pair for Metro-DR of Data Foundation, with a Ceph cluster that
spans both sites. When one is lost, the hub can cut it off from the storage and start its
workloads on the other one, with the same volumes. Bind it to the [group of the
hubs](../../specs/gitops/groups.md). It delivers `metroDrPair`.

It moves nothing, protects no workload and never cuts a cluster off. The add-on
[metro-dr-placement](../metro-dr-placement/README.md) protects the workloads of the group. A
move and a fence are the work of a person, with
[Metro-DR](../../knowledge_base/operations/metro-dr.md) at hand.

**A hub can cut itself off.** When it runs on virtual machines of a member, their disks are in
the same storage. So first make the hub on the **other** site active, and then fence from
there.

| Step | Does |
| --- | --- |
| `check` | Compares `members` with the group. Then it proves that each hub and both members trust the object store of each member. It changes nothing. |
| `pair` | The content of the hub, below. It goes to Git. |
| `prove` | Gives the fence of each member its addresses, then waits until the hub and both members say [all that a move needs](../../specs/addons/metro-dr.md#the-proof). |

| Object on the hub | For |
| --- | --- |
| `MirrorPeer` `metro-dr` | From it, the operator makes a bucket and a login on each member, and a `DRCluster` for each |
| `DRPolicy` `metro-dr` | The pair. A protected workload names it. |
| `ManagedClusterSetBinding` `global`, `Placement` and `GitOpsCluster` `metro-dr`, in `openshift-gitops` | Argo CD on the hub knows both members, without a login of them |
| `ManifestWork` `metro-dr-access`, for each member | Its agent may write `applications` and `appprojects` of Argo CD there |

Two things are not in Git, and must never be:

- The addresses in `spec.cidrs` of each `DRCluster`. The program reads them from the nodes. It
  adds what is missing and takes nothing away.
- `spec.clusterFence`. With `Unfenced` in Git, Argo CD lifts the fence of a person within
  seconds.

## What must exist before

- [metro-dr-operator](../metro-dr-operator/README.md) on each hub,
  [acm-member](../acm-member/README.md) and an Argo CD on both members
- [Data Foundation](../fdf-external-ceph/README.md) on both, with the **same** `rbdPool` and
  with `multiCloudGateway: true`
- [ingress-certificate](../ingress-certificate/README.md) on both members, as follows
- The controller reaches the applications of both members (`*.apps.<cluster>`, port 443).

### Trust

The object store of a member shows the certificate of the default ingress of that member. The
operators on every hub and on both members must trust it, else they only say that a bucket
does not exist. They take the trust of the cluster.

So both members need [ingress-certificate](../ingress-certificate/README.md), and `validate`
refuses a pair without it. The authority of these certificates must be in `trustBundleRefs`
of both members and of every hub **before their installation**. The step `check` proves it
with real connections before anything changes, and names the cluster and the store.

## Without Bootwright

| Task | How |
| --- | --- |
| Look | `oc get mirrorpeer,drcluster,drpolicy -o yaml` on the hub. All conditions `True` is **not** enough: nothing there says that `cidrs` is empty, or that it holds the other cluster. |
| A new node on a member | Its address is not in the fence. `CIDRsValidated` of the `DRCluster` becomes `False` and names it. Add it to `spec.cidrs` with `oc edit drcluster <member>`. |
| A node that went | Take its address out in the same way, before another cluster gets it. |
| Renew | Before the ingress of a member gets a certificate from another authority, bring this one to all four clusters. Nothing else here has an end date that we know of. |
| Upgrade | It belongs to `metro-dr-operator`. |
| After a fence, after [its end](#end-a-fence), and after a move | Wait until one more backup of the hub has ended, before you do anything else on the hubs. The backup has the fence and the place of each group, and a hub that gets old ones obeys them. |
| Restore | The pair comes back with the backup of the hub, and its content with Git. **Before a member joins, take the fence away from both** ([how](../../knowledge_base/operations/metro-dr.md#restore-a-hub-in-two-steps)). Nothing stops you when you forget it. |
| Another hub took over | Name it in `primaryRef` of the group of the hubs, then `bootwright capture` and `bootwright apply`. The two programs run again on this hub. |

While a member is lost, `apply` checks only the other one, and a note says so. When the note
also says that no address of the lost one is known, no fence is possible: first [write the
address of each of its
nodes](../../knowledge_base/operations/metro-dr.md#block-a-member-at-the-storage) into its
`DRCluster`. The first `apply` after its return proves the pair again. It fails as long as the
member is fenced.

`members` never changes: the product refuses another cluster in the same pair.

### End a fence

Only when nothing of the groups runs on the member any more
([order](../../knowledge_base/operations/metro-dr.md#one-site-is-lost)):

1. `oc patch drcluster <member> --type merge -p '{"spec":{"clusterFence":"Unfenced"}}'`
2. Wait until `oc get drcluster <member> -o yaml` shows the phase `Unfenced` and the condition
   `Clean` with `True`. When the field goes earlier, the hub says `Available`, and Ceph still
   blocks the member. In `cephadm shell`, `ceph osd blocklist ls` shows no address of it now.
3. `oc patch drcluster <member> --type merge -p '{"spec":{"clusterFence":null}}'`
4. Restart **each** node that was fenced, one after the other. A node that was blocked while it
   had a volume open never gets this volume back by itself. This `oc` is for the member:

   ```sh
   oc adm drain <node> --ignore-daemonsets --delete-emptydir-data --timeout=10m
   oc debug node/<node> -- chroot /host systemctl reboot
   ```

   When it was away and is `Ready` again: `oc adm uncordon <node>`. When the drain does not end,
   restart the node all the same.
5. Look on the member. All nodes are `Ready`, and the second command shows no pod. Only then
   move a group back:

   ```sh
   oc get nodes
   oc get pods -A --no-headers | grep -Ev 'Running|Completed'
   ```

**Never leave step 3 out.** A hub that gets `Unfenced` back from a backup lifts the fence once
more, and takes the member for fenced during this time. When the backup also has an old
fail-over of a group, the hub can start the group on the other member while it still runs on
this one (seen in a lab). Until the value is gone, `bootwright apply` fails, and `bootwright
capture --check` names it.

IBM asks for steps 4 and 5 [before a group moves
back](https://www.ibm.com/docs/en/fusion-software/2.14.x?topic=ceph-relocating-applicationset-based-application-between-managed-clusters).
In the lab, groups moved back without a restart. This proves nothing for a real node: the
members there were containers on one machine, and the lab itself dropped the volumes that were
open.

## Owner mark and removal

The mark is the label `bootwright.io/owner`, except on what the product makes. The removal
fails while a `DRPlacementControl` uses the pair, or while `clusterFence` of a `DRCluster` has
any value: with one, both `DRCluster` objects would stay `Terminating` for ever. First [end the
fence](#end-a-fence). Then the removal deletes the objects above, and the product takes its
operator and its `DRCluster` objects away. Both members must answer for it. Buckets can stay in
the object stores.

## Not proved yet

This add-on never ran on OpenShift, with ACM or with Data Foundation. Its tests use a small
fake of each cluster. The form of the objects and what they say was seen in a lab with the
open-source parts (Ramen of release 4.22, Open Cluster Management, Argo CD, Ceph), and there
the same checks told a good pair from a bad one. Only read in the sources of the vendor:

- What the orchestrator makes from the `MirrorPeer`, and that it leaves `cidrs` alone
- That every node tells its address, and that the operators take the trust of the cluster
- That a `DRCluster` with any value in `clusterFence` is never deleted
- That the product finds the default storage class of an external Ceph the same on both
- The selection of both members by their names in the `Placement`

And two limits. That the programs of a member reach the store of the other one is not
proved, only that they would trust it: the product has a condition for it, and never sets
it. Of Ceph, only the addresses of the monitors are compared with the fence, because no
cluster knows those of the disks. The addresses of the hubs are not compared either. Keep
both out of a range that you write yourself.
