# metro-dr-placement

Lets the hub place all workloads of a [cluster group](../../specs/gitops/groups.md) on one of
its two members. When a person asks for it on the hub, they move to the other member together
with their volumes. These are the same images in Ceph, so nothing is lost. The products of the
vendor do the work: Advanced Cluster Management (ACM), Argo CD, and Metro-DR of Data
Foundation. Bind it to the group of the hubs.

It never moves a group by itself, and never cuts a cluster off.

| Step | Does |
| --- | --- |
| `placement` | The four objects on the hub, below. They go to Git. They do not say where the group is, and until somebody says it, the hub does nothing with them. |
| `protect` | [Refuses](../../specs/addons/metro-dr.md#a-group-that-the-hub-places) what a move would lose. Gives each volume the policy `Retain`. Says once on which member the group is already. Then it waits until the hub, both members and both object stores say that a move loses nothing. |

| Object on the hub, in `openshift-gitops` | For |
| --- | --- |
| `ApplicationSet` `<group>` | Gives the root of the group to the member that the `Placement` names. The root brings the applications of the group, and these bring the content. |
| `AppProject` `root-<group>` | What the root may do. The hub brings it to the member together with the root. |
| `Placement` `<group>` | Its answer is the member with the group. Only the operator of Metro-DR writes it. |
| `DRPlacementControl` `<group>` | The protection of the volumes in `namespace`. Here a person asks for a move. |

**Never put `preferredCluster`, `action` or `failoverCluster` of the `DRPlacementControl` into
Git.** They say where the group is, and Git would take a move back halfway.

An application that has to move alone needs no group:
[a page of its own](../../knowledge_base/operations/one-application.md).

## What must exist before

- [metro-dr-pair](../metro-dr-pair/README.md) with the same group, on the same hubs
- A `GitOpsEngine` on the hubs and on both members. The repository of the binding has
  `access.admin: true`: what it holds can start applications.
- At least one workload of the group, with a volume. `apply` makes the workloads first.

And the content of the group must fit. The program finds the first five, and refuses them. It
does not know the last two.

| The content needs | Else a move |
| --- | --- |
| All volumes in the one namespace of the binding | loses the others, and the hub calls it a success. |
| Each volume claim in Git, before the object that uses it. A `StatefulSet` can also have `persistentVolumeClaimRetentionPolicy` with `whenDeleted: Delete`. | waits for ever for the claims. |
| `argocd.argoproj.io/sync-options: Delete=false` at each `Namespace` | deletes the namespace with all that is in it. |
| No operator and no CRD: bind them to each member by themselves | takes them away before the objects that need them. |
| In each file of `clusters/<group>/` in the engine repository, [a finalizer](../../extensions/argocd/README.md#a-group-that-a-hub-places). Bootwright writes it into new files. For older ones, the message has a command. | never ends. |
| [The same user](../../knowledge_base/operations/metro-dr.md#traps) for the files of a volume on both members | starts programs that cannot read their files. |
| The same Secrets on both members. One that an operator makes up by itself is another one after a move. | starts programs that cannot open their data. |

## Move the group

**Delete nothing of the group on a member**, neither an application nor its content, and no
volume claim. The operator there takes it for the end of the protection, and deletes its
records of the volume in **both** object stores. The next move ends without the volume, and the
hub calls it a success.

When a member is lost, go to [One site is
lost](../../knowledge_base/operations/metro-dr.md#one-site-is-lost). A planned move, on the
active hub:

1. `bootwright capture --check` proves the protection again. All conditions must be `True`:

   ```sh
   oc get drplacementcontrol <group> -n openshift-gitops \
     -o jsonpath='{range .status.conditions[*]}{.type}={.status}{"\n"}{end}'
   ```

2. Ask for the move. Without `PeerReady=True` it would stop halfway.

   ```sh
   oc patch drplacementcontrol <group> -n openshift-gitops --type merge \
     -p '{"spec":{"preferredCluster":"<new member>","action":"Relocate"}}'
   ```

3. When the group has the Git server, [start this one by
   hand](../gitlab/README.md#when-a-hub-moves-it): its engine reads Git too.
4. Wait until `status` says `Relocated` and `Completed`, **and until the pods run on the new
   member**. The hub can say `Completed` minutes before it starts them there. In between,
   nobody runs the group, for one or two minutes most of the time.
5. Name the new member in `primaryRef` of the group. Then run `bootwright capture` and
   `bootwright apply`: they follow, and move nothing.
6. Wait until one more backup of the hub has ended. An older one has the old place.

## The copies are gone

The operator puts a record of each volume, and one of the protection itself, into both object
stores. It never looks again, so it says `Protected` also when somebody deleted them, or when a
store was built again. `bootwright capture --check` looks, and names what has no copy. **Do not
move the group then.** This makes the operator write them again, on the member with the group:

```sh
oc annotate pv <volume> volumereplicationgroups.ramendr.openshift.io/vr-archived-
oc annotate volumereplicationgroup <group> -n <namespace> --overwrite "look=$(date +%s)"
```

The first line alone does nothing: the operator looks again only after the second one.

After a move without the records, the new member has no volumes. **Keep the content away, or it
starts with empty ones.** Look for the old volume on both members with `oc get pv`. It had the
policy `Retain`, so it is `Released` where the group ran before. Take `claimRef.uid` and
`claimRef.resourceVersion` off it, make its claim with `volumeName`, and only then start the
content.

## End only the protection

The workloads go on where they are, and only Git and the member manage them:

1. Take the finalizer out of the files in `clusters/<group>/` of the engine repository
   ([command](../../extensions/argocd/README.md#a-group-that-a-hub-places)), and push it. From
   now on, do not move the group.
2. Run `bootwright destroy` with the names of this binding and of the `GitOpsEngine` of the
   hub: the engine would put back from Git what goes. `apply` brings it back later.
3. Take the binding out of the input files, and run `bootwright apply`.

When step 2 was cut, run it again. When it then says `cli.unknown`, the engine is gone already:
run the command that it prints, with only the binding. Or take the commit of step 1 back and run
`bootwright apply` with the binding: the group is protected again.

## Without Bootwright

| Task | How |
| --- | --- |
| Look | `oc get drplacementcontrol <group> -n openshift-gitops -o yaml` on the active hub. All conditions `True` is **not** enough: nothing there says that a copy is gone, or that a volume is in another namespace. `bootwright capture --check` looks. |
| A new workload, or a new volume | Bind it to the group, and run `bootwright apply`: it proves the protection again. What somebody adds only in Git is found by `bootwright capture --check`. |
| Move, or a loss | [Above](#move-the-group) |
| Upgrade | It belongs to `metro-dr-operator`. |
| Restore | The objects come back with the backup of the hub, and with Git. [Where a group is](../../knowledge_base/operations/metro-dr.md#where-a-group-is) says what a person has to look at, **within one day**. |
| Another hub took over | Name it in `primaryRef` of the group of the hubs, then `bootwright capture` and `bootwright apply`. |
| A lost member was built again | Its object store is empty, and the program says so. Do as in [The copies are gone](#the-copies-are-gone). |
| Both members were built again | `apply` stops with `groups.primary` until the hub has brought the root to one of them. Then run it again. The group **begins with empty volumes**, because the records of the old ones went with both stores. The old volumes are still in Ceph: delete nothing there. |

## Owner mark and removal

The mark is the label `bootwright.io/owner` on the four objects. The record does not name what
the hub makes from them: its application, the `ManifestWork` objects, the
`VolumeReplicationGroup` on each member, the root and its project. When the group leaves a
member, the project stays there.

`destroy` leaves every workload running where it is, with its volumes. It fails, and changes
nothing, while the hub moves the group, while a member is lost, or while an application of the
group still has the finalizer. Then the hub lets go of the root, the protection ends, and the
objects go, with that project on the other member. The volumes keep the policy `Retain`. When
all members of the group go in the same command, nothing of this runs. A member that others run
(`managed: false`) never goes.

**On the first day after another hub took over**, `destroy` waits, and then fails: for this day,
the members keep what the lost hub brought, also the protection. The group runs on. Run it
again after this day. A lab saw that it waits, and that it ends well after the day. It was cut
there after three minutes, so nobody saw it fail by itself.

## Not proved yet

This add-on never ran on OpenShift, with ACM or with Data Foundation. Its tests use a small
fake of the hub, of both members and of the object stores. And it ran in a lab, on small
clusters with the open-source parts: Ramen 4.22, Open Cluster Management 2.11, Argo CD 3.3 and
Ceph 20. The programs of the group wrote a number about five times a second, each into its own
volume. No number was lost:

| What happened | Nobody wrote for |
| --- | --- |
| Planned moves | 1 to 3 minutes |
| A member was lost, and fenced at once | 2 minutes |
| A member lost its way to the hub and went on writing, until a person fenced it | 2 minutes |
| A site with the active hub and a member was lost | 9 minutes |

Also seen there: the return of the lost member, a new workload with a volume that came to the
group later, the end of the protection with many cuts and on the first day after another hub
took over, [the start by hand](../gitlab/README.md#when-a-hub-moves-it), and [the copies that
were gone](#the-copies-are-gone). What a restored hub did with old values is [on a page of its
own](../../knowledge_base/operations/metro-dr.md#restore-a-hub-in-two-steps).

These need the products themselves:

- What the orchestrator makes, and the object stores of the vendor
- What ACM and OpenShift GitOps do with these objects beside bringing the root to a member
- The return of a fenced member whose nodes [restart](../metro-dr-pair/README.md#end-a-fence)
- That the hub brings the root to a member that was built again. This was only read in the
  sources, and ran against the fakes.
- A real GitLab, two real sites, and how long a move takes there
