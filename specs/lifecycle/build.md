# Build

- **Area:** `build` (rules `BUILD-n`, codes `build.*`)
- **Owns:** What `plan` and `apply` do: which objects are built, in which order,
  what is locked, how a failed one starts again, what a record holds
- **Related:** [context](context.md), [safety](safety.md),
  [calls](../core/calls.md), [hand-over](handover.md), [destroy](destroy.md)

## Model

`bootwright apply` builds what the input declares and what does not stand yet.
It never changes a thing that it finished.

| State of an object | How it gets there | Its input | What `apply` does |
| --- | --- | --- | --- |
| new | No record. | may change | Builds it. |
| `working` | Its record was written, and the command ended before the result. | may change | Starts it again. |
| `failed` | A call failed or passed its time limit. | may change | Starts it again. |
| `done` | The result was read back and is as declared. | locked | Skips it, or only [connects it again](#connecting-again). |

There is no other state, no change in place and no continuation in the middle.
A finished thing changes in one of three ways: with the vendor's tools or in Git
and then [`capture`](capture.md), or by `destroy` of that object and a new
`apply`.

### What gets built

A **unit** is what one record is about. Units run in parallel, and each one runs
from its start to its end.

| Unit | Name | Its work |
| --- | --- | --- |
| An object that Bootwright builds | `Machine/store-01` | The [flow](../core/calls.md#flows) of its kind. |
| One add-on on one target | `AddonBinding/storage on KubernetesCluster/west` | The steps of the add-on, in order. |
| The engine of one cluster | `GitOpsEngine/engine on KubernetesCluster/west` | It takes the content over ([hand-over](handover.md)). |

`built` in the [definition](../api/definitions.md) of a kind says which of these its
objects are. On the command line the second form is `AddonBinding/storage@west`.

Every other object only describes something, for example a `Network` or a
service that others run.

### Order

A unit waits for the units that it needs. A need comes only from this table.

| Source | The unit waits for |
| --- | --- |
| A field that a [definition](../api/definitions.md) marks with `x-ref` | The object that it names. When that one only describes something, for what it needs itself. |
| A field that names a `Secret` whose value a product gives (`into` in `produces`) | The unit that gives the value. |
| A field with `x-capability-on`, or `requires` of an add-on or of its object input | The add-on that `delivers` the capability on that cluster. |
| `targets`, `inputs.objects`, `inputs.from` and `dependsOn` of a binding | The target, the objects, and the named add-ons on the same target. A [group](../gitops/groups.md) stands for each of its members. |
| The hand-over | A `GitServer` waits for the add-on that installs it. A `GitRepository` waits until every add-on on every cluster has ended, also when one failed. A `GitOpsEngine` on a cluster waits for every add-on on it and for the repositories that these and the engine name, and until every other `GitRepository` has ended ([hand-over](handover.md)). The run that places the root of a [group](../gitops/groups.md) waits for the workloads of the group, and the engine of each member for this run (GROUPS-13). |

## Rules

### Before the first effect

- **BUILD-1** `apply` MUST take its input only from the commit that is checked
  out in the input repository, and MUST refuse uncommitted changes below
  `input-files/`, `gitops-repos/` and `addons/` (`input.uncommitted`).
- **BUILD-2** `apply` MUST validate the whole input, work out all units with
  their needs, check that each needed Secret has a value, and look at each unit
  that is not `done`, before it changes anything. `plan` does the same and then
  stops.
- **BUILD-3** When the needs form a circle, Bootwright MUST refuse and name each
  unit in it (`build.circle`).
- **BUILD-4** `apply` MUST show per unit whether it is built, started again, complete
  and only without its record (BUILD-19), connected again and with which new unit
  (BUILD-21), or skipped, and each disk that it erases, and
  MUST then ask once ([consent](safety.md#consent)). It does not look at a `done` unit
  again. So when nothing is left, `apply`, `plan` and `status` MUST say that they know
  this from the records, and name `capture --check`, which looks at the platform.
- **BUILD-5** With `--only`, `apply` MUST take the named units and what they need,
  and nothing else. All checks stay the same.
- **BUILD-20** A `GitRepository`, and a `GitOpsEngine` on a cluster, MUST run again
  while a finished add-on run is not handed over yet, although they are `done`. They then
  only add what this run needs: the repository gets the push, and no new project or
  login.

### The lock

- **BUILD-6** When the input of a `done` unit differs from the input that its
  record names, `apply` MUST refuse the whole command (`build.locked`) before any
  effect. The message names each field with both values and the three ways on:
  take the value back, change the real thing and run `capture`, or `destroy` the
  object, as a whole command. For a member of a KubernetesCluster whose record is not
  `done`, the ways are to take the value back, or to `destroy` the cluster and all its
  changed members together. For an add-on that an unfinished engine may already have
  (DESTROY-84), the way is to take the value back and to finish the hand-over with `apply`,
  or to `forget` its cluster when that is lost. A `GitRepository` or `GitOpsEngine` stays locked while Git owns a run that
  uses it, also when its last try failed. A [workload](../gitops/groups.md) uses the
  engines of all members.
- **BUILD-7** The input of a unit MUST be its effective `spec` (with defaults and
  resolved overrides), and that of each object that only describes something and
  that it names, directly or through another such object. The name of another
  built object counts, its `spec` does not. A required spread of a role is a part of the
  input of its virtual machines.
- **BUILD-8** An object that is `done` and no longer declared MUST be reported
  with the command that destroys it. `apply` never removes it.

### Running

- **BUILD-9** Bootwright MUST start each unit as soon as all its needs are `done`,
  up to the limit of `--parallel`. It waits for no batch. A unit that fails stops
  only the units that need it.
- **BUILD-10** Two units that name the same value in a field marked `x-exclusive`
  MUST run one after the other.
- **BUILD-11** Before the first effect of a unit, Bootwright MUST write its record
  with the state `working`, the commit, the input and the owner mark. When this
  fails, nothing is called.
- **BUILD-12** Bootwright MUST record `done` only after `read` found the thing
  present, marked as this context's and as declared, and after each value that it
  gave is saved.
- **BUILD-13** When a call fails, passes its time limit or gives no result, the
  record MUST become `failed` with the code, the message and the name of the log.

### Starting again

- **BUILD-14** A unit that is `working` or `failed` MUST start from its beginning
  with the input of today. No earlier result of it is used, except a value that
  its implementation names in `keeps`, such as a generated identity.
- **BUILD-19** Before that, Bootwright MUST `read` the unit. When it is `present`, with
  the same input and with every output saved, it is complete and only gets its record:
  the work went on after the command ended, or a person repaired it. Only a boot medium
  that is still in a member goes out, and `create` of a cluster runs once more, because
  the command could have ended before it. After that, the record has the identity that
  `read` gave. When it uses something that is new by now, the same
  `apply` also connects it (BUILD-21). The look before the question (BUILD-2) finds the
  same as soon as everything that the unit needs is `done`: a complete unit loses
  nothing, and another one that loses something is shown with the reason why it is not
  complete. What changes after the question falls under SAFETY-88.
- **BUILD-15** Else Bootwright MUST make sure that nothing of the earlier try still
  works and that nothing half made is left. It does so in one of two ways:

  - The removal of the [flow](../core/calls.md#flows), with the input of that try. It
    leaves alone what the record does not name. Its notes say that they come from this
    clean-up, and when nothing is to do because the unit is built there again. With the
    same input, what stays on a disk or a registration server is a note only when the
    new try does not end well either.
  - With the same input, when the implementation declares `repeatable: true`, `create`
    alone: it brings any half made thing to the declared result. Nothing gets lost with
    it, unless a removal of the unit has begun.
- **BUILD-16** `create` MUST start work that can outlive its call only in a form
  that `remove` finds and ends: under a name that follows from the object, or on
  a machine that `remove` turns off.
- **BUILD-17** An interrupt MUST end every running call, start nothing more and
  leave the records as they are. The next `apply` starts the interrupted units
  again.

### Connecting again

A finished unit can use one that was lost and built again, for example an add-on that is
registered at another cluster. It still has an address, a login or a key of the lost one,
and the new one does not know it.

- **BUILD-21** When a unit that a `done` add-on run or `GitOpsEngine` needs was built, or
  connected again, after this one ended, `apply` MUST connect this one again as soon as all
  its needs are `done`; of a group, GROUPS-4 says which ones. The same holds when a group
  that it names has other members or another primary (GROUPS-6). Every other `done` unit
  stays as it is. When a member of a `done` cluster was built again, the report says that a person adds it to the cluster with the
  tools of the vendor.
- **BUILD-22** To connect again, an add-on run MUST go through its `program` and `secrets`
  steps in their order, and wait for each `ready`. It applies nothing of a `k8s` step, and
  writes a Secret only when a value in it comes from a step of this run or from a unit that
  is new, because Git or a person may have changed the rest since. For the same reason GIT-89
  holds for it too, and its programs get the values that its folder in `gitops-repos/` has,
  not those of its binding. A value that comes from another run (`from`) is the new one of
  that run. When the folder has another one, a note names both. A member of a group that is
  new to a workload, or was built again, gets every Secret. An engine does what BUILD-20 says
  with every repository that it reads, also when no add-on is new. A run whose engine file
  the new repository lacks, because nobody captured it, is handed over once more.
- **BUILD-23** A unit that is connected again MUST stay `done`, also after a failure or an
  interrupt. So nothing of it is ever removed for that, and the next `apply` connects it
  again. After a failure its record has the error.

### The end

- **BUILD-18** `apply` MUST report every unit that was built, failed or waits,
  each with its reason and next command. It MUST end with exit code 0 only when
  every unit of the command is `done` and connected.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `build.circle` | BUILD-3 | Remove one of the named needs from the input. |
| `build.locked` | BUILD-6 | Choose one of the ways that the message names. |
| `build.failed` | BUILD-13 | Read the message and `bootwright logs --name <unit>`, fix the cause, and run `apply` again. |
| `build.waits` | BUILD-9: a unit that it needs is not done. | Handle the named unit first. |
| `build.undeclared` | BUILD-8 | Declare the object again. Run the named `destroy` only when nobody needs it. |
