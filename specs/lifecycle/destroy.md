# Destroy

- **Area:** `destroy` (rules `DESTROY-n`, codes `destroy.*`)
- **Owns:** How things are removed and how a record is dropped
- **Related:** [build](build.md), [safety](safety.md), [calls](../core/calls.md)

## Model

`bootwright destroy` removes what this context made, in the opposite order of the
build. It works from the records, not from the input, so it also removes what is
no longer declared.

| Command | Removes |
| --- | --- |
| `destroy --all` | Everything that has a record. |
| `destroy --name <unit>,...` | These units, what stands in them, and beside them what cannot be without them. |
| `forget --name <unit>,...` | Only the records of these units and of what stands in them, when the things are gone or cannot be reached any more. |
| `forget --all` | Only the records, of everything. |

What stands in a removed thing goes with it. The add-ons of a cluster that is
destroyed are not removed one by one, and the content of a removed storage cluster
is gone.

| What | Stands in |
| --- | --- |
| An add-on or an engine on a cluster, an add-on on a machine | The cluster or the machine |
| A pool, a bucket or another object of a storage cluster | The storage cluster |
| A virtual machine | The cluster that runs it |
| A cluster | Its members, all together |
| An add-on on a [cluster group](../gitops/groups.md) | Its primary, and after the hand-over what GROUPS-10 says |
| An artifact server | Its machine |
| A `GitRepository` | Its `GitServer` |
| A `GitServer` | The add-on that installs it |

So after the loss of a site, the operator names only the machines that are lost. A
storage cluster with members at other sites stays.

Other units only use a removed one from outside, such as an engine that reads a
repository, or an add-on that reaches another cluster. They stay, although they may not
work without it. When it was built again, `apply` [connects them
again](build.md#connecting-again).

## Rules

- **DESTROY-80** `destroy` MUST show each unit that goes, each thing that is lost
  with it, and each disk that is cleared, and MUST ask for the name of the context
  ([consent](safety.md#consent)). With a disk, it MUST say that only the labels go and
  that the old data can still be read, as after an install (DISKS-3): who gives the disk
  away must know it.
- **DESTROY-81** `destroy --name` and `forget --name` MUST take the named units and what
  stands in them. When a thing goes and what it stands in stays, `destroy` MUST also take
  what stands beside it there and needs it, for example an add-on that builds on a removed
  operator. Nothing else goes. Both commands MUST show why each unit goes, and each unit
  that needs one of them and stays.
- **DESTROY-82** A unit MUST be removed only after every other unit of the command that
  needs it or has an object on it, such as a workload on a cluster that has left its
  group, and only when its ownership proof holds ([safety](safety.md#ownership)).
- **DESTROY-83** When a unit goes together with the thing that holds it, such as
  an add-on with its cluster or a pool with its storage cluster, Bootwright MUST
  drop its record after the removal of that thing, and call nothing for it. It gives the
  note `os.left` for each installed system among them. Only the run that places the root
  of a group goes by itself (GROUPS-14).
- **DESTROY-84** One add-on, and one storage object, can be removed alone while its
  holder stays, when its implementation has `remove`. Else it is
  refused (`destroy.not-removable`). An add-on that Git owns
  (`handedOver`), or that an unfinished engine of its cluster may already have, MUST be
  refused (`destroy.in-git`): it is removed through Git.
- **DESTROY-85** A record MUST go only after `read` proved that the thing is
  absent. For a physical machine it goes when DESTROY-88 holds, and for a
  `GitServer` or `GitRepository` when Bootwright's login is revoked, because group and
  projects stay (GIT-97). When a
  removal fails, the record becomes `failed`, and `destroy` can run again.
- **DESTROY-86** `forget` MUST list what stays on the platform, ask for the name of the
  context, contact nothing, and delete the records with the values that their units
  gave. When the input of the commit in a record cannot be read any more, nobody knows
  what this unit stands in. Then `forget` takes it only when it is named, says so and goes
  on.
- **DESTROY-87** A machine of others, and a service that others run, MUST never be
  changed by its own removal. Only what Bootwright put on it goes.
- **DESTROY-88** After the removal of a physical machine that Bootwright
  installed, the machine MUST be off, without a medium, and its root disk without a
  partition table when its system still answered. The report names each disk that
  was not cleared, also by an earlier removal as long as OS-99 says. The disks of a
  member of a cluster are never cleared. So the report names each such machine
  (`destroy.not-cleared`), and says that it must not start from its disk again.
- **DESTROY-89** The record of a unit MUST say when `destroy` has begun with it, or with
  what it goes together with (DESTROY-83), because `apply` also removes what an earlier try
  left (BUILD-15). After a `destroy` that was cut or failed, `status` MUST show such a unit
  as `removing`, and `capture` MUST name it and compare it only with Git (CAPTURE-10). Both
  name the two ways on: the `destroy` that goes on with it, and `apply`, which builds it
  again. `plan` says only that the removal has begun. A unit that `destroy` had not begun
  with is still `done`.
- **DESTROY-90** `destroy` MUST refuse a machine that is a member of a cluster which stays
  (`destroy.member`): only the tools of the cluster can take a member out without harm.
  `forget` takes it. It MUST also refuse a cluster while it is a member of a group with a
  workload that stays. One that was built anew since the workload was last connected to it,
  and is not `done`, has nothing of the workload, and can go.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `destroy.in-git` | DESTROY-84 | Remove the engine file in Git, then run `bootwright forget --name <unit>`. When the engine is not finished, run `apply` first. |
| `destroy.not-removable` | DESTROY-84: a program of the add-on has no `remove` | Remove the content by hand, then run `bootwright forget --name <unit>`. With its whole cluster, it goes without this. |
| `destroy.member` | DESTROY-90 | A machine: take it out of the cluster with the tools of its vendor, then run `bootwright forget --name <unit>`. Or name the cluster too, when it shall go. A cluster: move the workloads to another member when they are on this one, and name that in `primaryRef`. Then take the cluster out of the group, run `apply`, and repeat `destroy`. |
| `destroy.not-cleared` | DESTROY-88: a note | Clear the named disk before the machine is used elsewhere. |
