# Cluster groups

- **Area:** `groups` (rules `GROUPS-n`, codes `groups.*`)
- **Owns:** `ClusterGroup`: clusters that can stand in for each other, and what runs on
  only one of them at a time
- **Related:** [bindings](bindings.md), [add-ons](addons.md), [engine](engine.md),
  [build](../lifecycle/build.md), [destroy](../lifecycle/destroy.md)

## Model

A **cluster group** says that its members can stand in for each other: what runs on one
of them can also run on another one. The group only says so. Add-ons make it true, for
example with storage that every member reaches, or with a network that joins them.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: ClusterGroup
metadata:
  name: production

spec:
  clusterRefs:
    - east
    - west

  primaryRef: east
```

| Word | Meaning |
| --- | --- |
| member of a group | A cluster of `clusterRefs` |
| primary | The member of `primaryRef`. It has what the group has only once. |
| workload | An add-on whose target is the group. It runs on one member at a time. |
| root of the group | The [root](engine.md#model) that applies the engine files of the workloads |
| placed group | A group whose root an add-on places: see [below](#a-root-that-something-else-places) |

### How a binding uses a group

| The binding | Gets |
| --- | --- |
| Selects the members by name or label, like other clusters | One run per member, for what each of them needs: an operator, a namespace, a limit |
| Names the group in `targets` | One run for the whole group: a workload |
| Names the group in `inputs.objects` | The group and its members, for a program that joins them |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: git-server

spec:
  addon: demo-git

  targets:
    kind: ClusterGroup
    names:
      - production

  gitOps:
    repositoryRef: apps
```

### The life of a workload

```
 build:      secrets ─► every member        content, programs ─► the primary
 hand-over:  content ─► Git ─► the engine of the primary
 later:      a person moves it to another member, with the tools of the vendor
```

The root of the group is on one member at a time, and the workloads are where it is. They
move together with it. Whoever moves them first takes the root and its applications away
from the old member, or cuts this member off: its engine would bring the content back, a
second time on the same data. Bootwright never moves anything, and no field asks for a move.

### A pair of which one is active

Some products run on several clusters, but only one of them works, such as a hub that
manages other clusters. Its clusters are a group too, and `primaryRef` names the active
one. What the hub has to do is a workload of this group. When the active one is lost, a
person makes the other one active as the vendor says, which also brings the root, and then
changes `primaryRef`. The next `apply` connects to the new one what named the group. A
group without a workload has no root, so nothing can prove its `primaryRef`.

### A root that something else places

Some products move applications between clusters themselves, together with their volumes,
such as a hub with a function for disaster recovery. An add-on on this hub can then place
the root of a group: one of its steps says so with
[`placesRootOf`](addons.md#what-a-step-places). The run of this add-on is the **placing
run**, and Bootwright does not write this root any more.

```
 build:   workloads ─► the placing run ─► the hub brings the root ─► the engines take over
 later:   a person tells the hub ─► it brings root, content and data to another member
```

While the hub moves the group, or cleans up after a loss, nobody helps it: what a person
deletes on a member can be deleted on the other one too. So Bootwright only says what it
sees, and waits.

## Rules

### Input

- **GROUPS-1** `validate` MUST refuse a group (`groups.invalid`) that has the name of a
  cluster, whose `primaryRef` is no member, or that has a member of another group.
- **GROUPS-3** `validate` MUST refuse a workload (`groups.invalid`) when one of these does
  not hold:

  | Part | Must hold |
  | --- | --- |
  | Group | It has `primaryRef`. |
  | Add-on | It has a step that goes to Git, and no `k8s` step takes a fact of the target: Git holds one content for all members. |
  | `gitOps` | The binding has it, every member gets a `GitOpsEngine`, and all of these have the same `repositoryRef`. |

- **GROUPS-13** A group is *placed* as long as the input or a record has a placing run of
  it. Bootwright MUST NOT write its root then. The placing run waits for every workload of
  the group, and the engine of each member waits for the placing run. A new workload
  connects it again (BUILD-21). `validate` MUST refuse (`groups.invalid`) a second placing
  run of a group, one of a group without a workload, one that stands on a member of it, and
  one whose repository has no `access.admin`: its content can start applications.

### What a group stands for

- **GROUPS-2** A rule about two things on one cluster, such as BINDINGS-5, GIT-37, ENGINE-6
  or NETWORKS-47, MUST count a workload on every member. An `extension` that an add-on
  names is that of every member.
- **GROUPS-4** Where a run has a group as its target or in its inputs, the group MUST
  stand for each of its members: the run waits for all of them and gets the login of each.
  A capability that the add-on requires there is delivered on every member, or by another
  workload of the group. A run that is only connected again needs the primary alone, when
  there is one, and leaves out each other member that is not `done`: it can be lost. It is
  connected again until this member is `done`. A `done` member that does not answer makes it
  fail.
- **GROUPS-5** `from` and `dependsOn` of a workload MUST name another workload of the group,
  or a binding that selects every member. Then the run waits for the runs on all of them,
  and it fails when an output that it takes is not the same on each (`groups.differs`).
  Any other binding is refused as in BINDINGS-12 and BINDINGS-37.
- **GROUPS-6** `primaryRef` MUST be a part of the input (BUILD-7) of a workload that was not
  handed over yet. When its last try did not end well, its removal on the old primary comes
  first (BUILD-15). For everything else, the members and the primary are no part of the
  input. When they change, the next `apply` connects again each finished run that names the
  group, and the engine of each member (BUILD-21). It moves nothing. What a workload has on
  a cluster that left the group stays there and in the record, until the workload starts
  again or is destroyed.

### A workload

- **GROUPS-7** A `secrets` step of a workload MUST write to every member, with the same
  values. Every other step, `capture`, and a `GitServer` that the workload installs, work
  on the primary.
- **GROUPS-8** In `gitops-repos/` and in the repositories, the name of the group MUST stand
  in place of that of the cluster: `<add-on>/clusters/<group>/<step>/` and
  `clusters/<group>/<application>.yaml`.
- **GROUPS-9** At the hand-over, the engine of every member MUST wait for the workload and
  get the limits and the read login of its repositories, and of each one that a file in the
  folder of the group names: after a loss it may be too late. The engine of the primary also
  gets the root of the group; that of a placed group waits for it, and it must be the same
  one. It handles the folder of the group like that of its cluster
  (ENGINE-78), and it alone hands the workload over. An application MUST NOT be in the
  folder of the group and in that of any member (`engine.invalid`).
- **GROUPS-10** A workload stands in the primary until its hand-over, and then in all members
  together. Git owns it until the workload itself is destroyed or forgotten, also when an
  engine, a repository or a whole member goes. So `forget` of the lost primary MUST keep its
  record: its data can still be there, and nobody builds a second one beside it. `forget`
  names it, for the case that it is lost too. The question of `forget` also says that a
  member which can still run has to be switched off first, because the next `apply` can
  start the workload on another one, and that a workload which still runs anywhere gets a
  second one beside it when its own record goes. `destroy` MUST first look where the root is,
  unless the workload goes together with its members (DESTROY-83): it stays only when the
  root is on a member that stays.
  When nobody has the root, the workload stands in the primary of its record. `destroy` of a
  workload is refused when its root is on another member than this one (`groups.primary`),
  or when nobody has it and a member does not answer (`safety.unknown`). That of a placed
  group is also refused when nobody has it. It looks again after its question was answered,
  as `apply` does (GROUPS-11).
- **GROUPS-11** Before the first effect, `plan` and `apply` MUST look for the root of each
  group with a workload and for the applications of its folder, when something that names
  the group has work. `capture` looks always, with `--name` only for the groups that these
  units name. They look once for each group, on each member that is `done`, also on one that
  has left the group since. A root without our mark counts as no answer, but not that of a
  placed group. `apply` looks again after its question was answered: when the result is
  another one, it ends, and nothing has changed yet.

  | They are on | Then the group |
  | --- | --- |
  | the primary alone | goes on. A member that does not answer is named. |
  | another member, or several | stops, and they are named (`groups.primary`). |
  | a member that is deleting one of them | stops (`groups.primary`). |
  | none, and one does not answer | stops (`safety.unknown`). |
  | none, and all answered | of a placed group stops (`groups.primary`), when the placing run is `done` or its own removal has begun: then only the hub knows where the group is. Another one goes on when the primary has each object that the folders of the workloads in `gitops-repos/` give, and no other member has one of them. There, these do not count: what a `secrets` step wrote, what the record of another unit names, and an `existing` object. The engine of the primary then gets the root as at the hand-over. Else it stops (`groups.primary`). |

  As long as Git owns no workload of the group, and no placing run of it is `done` or in its
  removal, only the second and the third row count. So the group also waits for the hub when
  the record of its workload got lost.
  When a placed group stops because the hub works on it, the text MUST tell to wait, and to
  delete nothing. When each member is new or was forgotten, it MUST say that no forgotten one
  may still run, that the hub brings the root by itself, that the workloads begin without
  their old data, and what to do when nothing comes.

  When a group stops, the runs that name it and the engines of its members do not start:
  also a silent primary holds up the engine of another member. `capture` names the group and
  compares none of them. Everything else goes on.
- **GROUPS-12** The content of a workload that Git owns MUST count as the same one on the
  primary of now: its objects there, with their UIDs, take the place of those in the record.
  The engine with the root applies them, so they are ours. `destroy` removes only what has
  the UID of the record (SAFETY-1). When the primary has one that `destroy` would
  remove with another UID, `destroy` is refused (`groups.primary`), and the next `apply`
  connects the workload again (BUILD-21).
- **GROUPS-14** `destroy` MUST refuse (`groups.placed`) a workload of a placed group that
  Git can have, and the engine of a member, when the placing run does not go with the same
  command: the hub would bring them back, or their data would be lost. The placing run goes
  before them. It is removed by itself (DESTROY-83), also when its cluster goes, as long as a
  member of the group stays, such as one that others run: else what it placed would vanish
  from there some time later. The question of `forget` MUST say that what the placing run
  made still places the group, and can start a workload whose record goes.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `groups.invalid` | GROUPS-1, GROUPS-3 | Correct the named field. |
| `groups.differs` | GROUPS-5 | Give the named members the same value, or give the input a value of its own. |
| `groups.placed` | GROUPS-14 | Name the placing run too. |
| `groups.primary` | GROUPS-10, GROUPS-11, GROUPS-12 | Name in `primaryRef` the member that has the root. When the text says that something else moves the group, wait for it and delete nothing: the data would go too. When it says that each member is new or forgotten, first make sure that no forgotten one still runs, then wait until the hub has brought the root to one. When it brings nothing, `destroy` the placing run together with the engine of its cluster: the next `apply` makes them again. The old data can still be in its storage. Of a group without a placing run, when several have the root, delete it and its applications on the wrong one. When the text says that the primary does not have everything, finish the change to it with the tools of the vendor. Only when no member runs a workload any more, and its data is lost too, run `bootwright forget --name <unit>`: the next `apply` builds it on the primary. When `destroy` finds content that is not the one of the record, run `apply` first. When something makes that content anew all the time, take it out of Git before `destroy`. |

## Kinds

- [ClusterGroup](../../apis/core/ClusterGroup.yaml)
