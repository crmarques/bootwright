# metro-dr-pair

Makes two clusters of a hub a pair for Metro-DR of Data Foundation, with a Ceph cluster that
spans both sites. When one is lost, the hub can cut it off from the storage and start its
workloads on the other one, with the same volumes. Bind it to the [group of the
hubs](../../specs/gitops/groups.md). It delivers `metroDrPair`.

It moves nothing, protects no workload and never cuts a cluster off. That is the work of a
person, with [Metro-DR](../../knowledge_base/operations/metro-dr.md) at hand.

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
- The controller reaches the applications of both members (`*.apps.<cluster>`, port 443).
- Trust, as follows

### Trust

The object store of a member shows the certificate of the default ingress of that member. The
operators on every hub and on both members must trust it. They take the trust of the cluster:
the authorities of the system, and those that `proxy/cluster` names. Without it, they only
say that a bucket does not exist.

| Way | How |
| --- | --- |
| Before the build, best | The default ingress of each member gets a certificate from an authority of yours, and this authority is in `trustBundleRefs` of all four clusters. |
| After the build | OpenShift made an authority for the ingress of each member at its installation. A person brings both to all four clusters, below. |

The step `check` fails until then, and names the cluster and the store. The rest of `apply`
goes on. Bootwright does not do it by itself, because **the change touches every node** of
these clusters, one after the other, also the hosts of virtual machines.

First take the authorities, one from each member:

```sh
oc get configmap default-ingress-cert -n openshift-config-managed \
  -o jsonpath='{.data.ca-bundle\.crt}' > <member>.crt
```

Then on each hub and each member, one cluster after the other. The first command must print
`user-ca-bundle` or nothing. With another name, use that one below:

```sh
oc get proxy cluster -o jsonpath='{.spec.trustedCA.name}'
oc get configmap user-ca-bundle -n openshift-config --ignore-not-found \
  -o jsonpath='{.data.ca-bundle\.crt}' > now.crt
awk 1 now.crt <first member>.crt <second member>.crt > all.crt
oc create configmap user-ca-bundle -n openshift-config \
  --from-file=ca-bundle.crt=all.crt --dry-run=client -o yaml | oc apply -f -
oc patch proxy cluster --type merge -p '{"spec":{"trustedCA":{"name":"user-ca-bundle"}}}'
oc get machineconfigpools
```

`all.crt` begins with what was there, so nothing is lost. Wait until each pool is `UPDATED`
and no longer `UPDATING` before you go to the next cluster. Then run `bootwright apply` again.

## Without Bootwright

| Task | How |
| --- | --- |
| Look | `oc get mirrorpeer,drcluster,drpolicy -o yaml` on the hub. All conditions `True` is **not** enough: nothing there says that `cidrs` is empty, or that it holds the other cluster. |
| A new node on a member | Its address is not in the fence. `CIDRsValidated` of the `DRCluster` becomes `False` and names it. Add it to `spec.cidrs` with `oc edit drcluster <member>`. |
| A node that went | Take its address out in the same way, before another cluster gets it. |
| Renew | Before the ingress of a member gets a certificate from another authority, bring this one to all four clusters. Nothing else here has an end date that we know of. |
| Upgrade | It belongs to `metro-dr-operator`. |
| Restore | The pair comes back with the backup of the hub, and its content with Git. |
| Another hub took over | Name it in `primaryRef` of the group of the hubs, then `bootwright capture` and `bootwright apply`. The two programs run again on this hub. |

While a member is lost, `apply` checks only the other one, and a note says so. The first
`apply` after its return proves the pair again. It fails as long as the member is fenced.

`members` never changes: the product refuses another cluster in the same pair.

## Owner mark and removal

The mark is the label `bootwright.io/owner`, except on what the product makes. The removal
fails while a `DRPlacementControl` uses the pair, or while a member is fenced: afterwards
nobody could lift this fence with the product. Then it deletes the objects above, and the
product takes its operator and its `DRCluster` objects away. Both members must answer for it.
Buckets can stay in the object stores. The trust stays.

## Not proved yet

This add-on never ran on OpenShift, with ACM or with Data Foundation. Its tests use a small
fake of each cluster. The form of the objects and what they say was seen in a lab with the
open-source parts (Ramen of release 4.22, Open Cluster Management, Argo CD, Ceph), and there
the same checks told a good pair from a bad one. Only read in the sources of the vendor:

- What the orchestrator makes from the `MirrorPeer`, and that it leaves `cidrs` alone
- That every node tells its address, and that the operators take the trust of the cluster
- That the product finds the default storage class of an external Ceph the same on both
- The selection of both members by their names in the `Placement`

And two limits. That the programs of a member reach the store of the other one is not
proved, only that they would trust it: the product has a condition for it, and never sets
it. Of Ceph, only the addresses of the monitors are compared with the fence, because no
cluster knows those of the disks. The addresses of the hubs are not compared either. Keep
both out of a range that you write yourself.
