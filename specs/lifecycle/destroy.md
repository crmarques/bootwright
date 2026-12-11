# Destroy and forget

This file covers how Bootwright removes what it built. `destroy` is the only
command that removes native objects, and it removes only what the operator
selects. `forget` drops the records of something that Bootwright cannot reach,
and removes nothing.

- **Area:** `destroy` (rules `DESTROY-n`, codes `destroy.*`)
- **Owns:** selection, dependents, parts, order, a member leaving its
  cluster, the place of an erase in the removal order, removing an add-on run,
  Git and the Git server at removal, `destroy --all`, `forget`, how to replace
  or reset something
- **Related:** [plan](plan.md), [apply](apply.md), [safety](safety.md),
  [state](state.md), [machines](../base/machines.md),
  [ceph](../base/ceph.md), [openshift](../base/openshift.md),
  [engine](../gitops/engine.md), [git](../gitops/git.md),
  [bindings](../gitops/bindings.md), [output](../cli/output.md),
  [commands](../cli/commands.md), [decisions](../decisions.md)

## Scope

- Ownership proofs, consent and the acceptance id, the classes of sensitive
  effects, holds, claims, power rules and the disk identity check:
  [safety](safety.md).
- The step model, observation answers, records, parallel execution, and what
  a stopped step holds back: [plan](plan.md).
- Failure, timeouts and interrupt of a step: [apply](apply.md).
- How each kind is removed with its vendor tool: the file that owns the kind,
  for example [providers](../base/providers.md), [os](../base/os.md),
  [openshift](../base/openshift.md), [ceph](../base/ceph.md) and
  [ceph-resources](../base/ceph-resources.md).
- Unknown names, attended and unattended commands: [cli](../cli/cli.md).
- Sync back, the copies and `git repo delete`: [git](../gitops/git.md).
- `context delete`: [state](state.md).
- The flags of `destroy` and `forget`: [commands](../cli/commands.md).

## Model

`destroy` is an operation. It follows the same order as `apply`:

1. Sync back every published repository whose server answers. A diverged
   repository refuses the command (`git.diverged`), as for `apply`
   ([git](../gitops/git.md)).
2. Pin the head commits and the Secret versions (`PLAN-1`).
3. Validate the pinned input. An error refuses the command before any change.
4. Observe every step whose record is `unknown` or whose last attempt did not
   end ([plan](plan.md)).
5. Plan the removal: the selection, its parts, the dependents, the order and
   the sensitive effects with their acceptance id.
6. Show the plan and ask. `--dry-run` stops here and changes nothing.
7. Hold every object that the plan changes: the selected objects, their
   parts, and the cluster that a leaving Machine leaves ([safety](safety.md)).
8. Run the `undo` of each step, in parallel wherever no dependency orders
   them. Observe again, then drop the record.
9. Report per object: what was removed and what was left in place.

Almost every `destroy` loses data: a cluster, a pool, the disks of a virtual
machine, an add-on run on a living cluster. So the operator accepts the plan
with its acceptance id ([safety](safety.md)).

What a selected object takes with it (its parts):

| Selected object | Its parts |
| --- | --- |
| Any object | The add-on runs that target it (for a cluster: by `DESTROY-17` only). |
| `OpenShiftCluster` | Its hand-off objects: the root Applications, the projects, the engine's Git credential; its placed Secrets. Its Machines are not parts. |
| `CephCluster` | Its Ceph resources. Its Machines are not parts. |
| `AddonBinding` | Every add-on run of the binding. |
| `Machine` | Its installed system and registration; for a virtual Machine, the virtual machine and its disks; the media that its steps inserted; the erase of each disk that declares one; its claim. |
| `GitOpsBinding` | The root Application and the project of each pair that it wires; the engine's Git credential of a cluster that no other pair on that server uses. Dependents: every add-on run with a `k8s` step through it. |
| `GitRepository` | Nothing on the server or the controller (`DESTROY-27`); `git repo delete` removes the copy. Dependents: each `GitOpsBinding` and `AddonBinding` that names it. |
| `GitServer` | The add-on run that it names (`DESTROY-30`, `DESTROY-31`). Dependents: every `GitRepository` on it. |
| `GitOpsEngine` | The add-on run of its binding. Dependents: each `GitOpsBinding` that names it. |

What counts as a dependent (`DESTROY-1`). An object that is not selected
depends on a selected one when:

| Dependent | Example |
| --- | --- |
| It references the selected object. | A Machine on a selected `Network` or `InfraProvider`. |
| It is a KubeVirt Machine on a selected host cluster. | `hub-east-worker-03` on `ocp-east`. |
| It is an add-on run that binds the selected object as an input object. | The four `data-foundation` add-on runs bind `ceph-stretch`. |
| It is an add-on run that reads an output of a selected add-on run (`inputs.from`), or requires a capability that only the selected add-on run delivers on its target. | `git-server` on `hub-east` reads `blockStorageClass` from `data-foundation`. |
| It is a KubeVirt Machine whose provider requires a capability that a selected add-on run delivers on the host cluster. | The hub Machines need `virtualization` on `ocp-east`. |
| It is a cluster whose engine reads a Git server that a selected object runs. | `ocp-east` reads `gitlab`, which runs on `hub-east`. |
| It is an add-on run with a step that a selected engine applies. | Every add-on run with a `k8s` step on `ocp-east` needs `gitops-engine` there. |
| It is an OpenShift cluster whose control-plane member is selected. | `ocp-west` when `ocp-west-03` is selected. |
| It is a native object of another owner inside or on a selected provider object. | A domain of another owner on an owned libvirt network; an unrecorded VM in the KubeVirt provider namespace ([providers](../base/providers.md)). |

## Rules

### Selection

- **DESTROY-2** Bootwright MUST take the selection of `destroy` from exactly
  one of `--all`, `--kind` with `--name`, or `--undeclared`, and MUST NOT
  accept a label selector.
- **DESTROY-3** When `--all` is given, Bootwright MUST select every object
  that the pinned commit declares or that the context records, Machines of
  every provider and `provided` Machines included, and every add-on run that
  it records.
- **DESTROY-4** When `--undeclared` is given, Bootwright MUST select only the
  objects that the context records and the pinned `foundation` commit does not
  declare, and the add-on runs that no binding selects, narrowed by `--kind`
  and `--name` when they are given.
- **DESTROY-5** When `--undeclared` is given with `--kind` and `--name` of a
  declared object, Bootwright MUST also select the owned parts of that object
  that its declaration no longer names, as the file of the kind lists them.
  Rests on DEC-98.

A name that is neither declared at the pinned commit nor recorded is refused
by the command line ([cli](../cli/cli.md)). The parts of a `CephCluster` that
`DESTROY-5` selects are listed in [ceph](../base/ceph.md). A selection names
its objects. Anyone who can merge into `foundation` can change a label, so a
label never decides what is removed.

### Dependents

- **DESTROY-1** `destroy` MUST remove only the selected objects and their own
  parts, and MUST refuse before any change while an object that is not
  selected depends on one of them (`destroy.in-use`). A member Machine that
  can leave its cluster the vendor's way is not such a dependent: it leaves
  first.
- **DESTROY-6** Bootwright MUST find dependents in the pinned declarations, in
  the records and in what it observes, so that a reference removed from an
  input file does not hide a real user.
- **DESTROY-7** If an observation that could show a dependent gives no
  answer, Bootwright MUST treat that dependent as present.
- **DESTROY-8** When it refuses with `destroy.in-use`, Bootwright MUST name
  every dependent and the selection that would include it.

`destroy` never widens the selection by itself. The operator adds each
dependent, or removes it first.

### A member leaving

- **DESTROY-9** When a selected Machine is a member of a cluster that is not
  selected, Bootwright MUST make its first step a leave step that takes the
  Machine out of its cluster with the vendor's tool (drain and remove).
- **DESTROY-10** If the vendor's own safety check for a leave step does not
  pass, Bootwright MUST refuse the command before any change and name the
  check (`destroy.leave-unsafe`).
- **DESTROY-11** If a selected Machine is a control-plane member of an
  OpenShift cluster that is not selected, Bootwright MUST refuse the command
  (`destroy.in-use`).
- **DESTROY-12** When a leaving Machine cannot be reached and its product has
  an offline path, Bootwright MUST take the Machine out of its cluster with
  that offline path.
- **DESTROY-13** When a leaving Machine cannot be reached, Bootwright MUST
  record the removal steps of the Machine itself as `unknown`.

For Ceph the check before any change is the orchestrator's `ok-to-stop` and
the limits of [ceph](../base/ceph.md); `safe-to-destroy` is awaited after the
drain, before the host is removed. The offline path removes the host as
offline. For an OpenShift worker the offline path deletes the node. A member
that `DESTROY-5` selects leaves by the same leave step, and its Machine
stays. A cluster shrinks only this way; `apply` never removes a member
([apply](apply.md)). The Ceph leave step, its checks and its limits are in
[ceph](../base/ceph.md); the vendor tools of an OpenShift leave and a failed
drain are in [openshift](../base/openshift.md).

### Parts and order

- **DESTROY-14** When Bootwright removes an object, it MUST also remove its
  parts, as the table in [Model](#model) lists them.
- **DESTROY-15** Bootwright MUST remove steps in the reverse of the order in
  which `apply` builds them ([plan](plan.md)), so an add-on run goes before
  its target and its last step goes first.
- **DESTROY-16** Bootwright MUST remove each kind only with the removal path
  that the file of that kind states.
- **DESTROY-17** When Bootwright removes an add-on run, alone or with its
  cluster, it MUST run the `undo` playbook of each `ansible` step that
  declares one.
  Rests on DEC-73.

A removal step that fails, ends `unknown` or waits stops only the steps that
need it, and every other step continues ([plan](plan.md)). A removal step
that fails, times out or is interrupted is reported by the rules of
[apply](apply.md) for every operation.

When a whole cluster is removed, its add-on runs are removed only by
`DESTROY-17`, with no commit (`DESTROY-29`). The Kubernetes content and the
placed Secrets go with the cluster. The `undo` playbooks run because their
effects live outside it, for example the Ceph users of `data-foundation`.

A Ceph cluster has one removal path, which [ceph](../base/ceph.md) owns:
disable the cephadm module while the cluster answers, then run `cephadm
rm-cluster --force --zap-osds --fsid <fsid>` on every host. `--force` is
cephadm's own confirmation of the loss that the operator already accepted.

### Removing an add-on run

This section covers an add-on run that is removed while its cluster stays:
the operator selects its binding, or uses `--undeclared` when no binding
selects it. When the add-on run has a `k8s` step or a placed Secret, the plan
lists the removal as a `data-loss` effect that names the add-on run and the
cluster, because the engine deletes everything that it applied for it
([safety](safety.md)). Each `undo` playbook is a `data-loss` effect of its
own. Steps go in reverse order.

- **DESTROY-18** Bootwright MUST first commit the deletion of the Application
  file of each step that the engine applies: through the Git server once the
  repository is published, and to the copy before that.
  Rests on DEC-73.
- **DESTROY-19** After the hand-off of the cluster and the repository,
  Bootwright MUST then wait until the root Application of that pair has
  synced that commit.
  Rests on DEC-73.
- **DESTROY-20** Bootwright MUST then put Argo CD's resources finalizer on
  the step's Application and delete the Application, so that the engine
  deletes the Kubernetes resources that it applied.
  Rests on DEC-73.
- **DESTROY-21** Before the hand-off of the cluster and the repository,
  Bootwright MUST NOT wait for a root sync between `DESTROY-18` and
  `DESTROY-20`.
  Rests on DEC-73.
- **DESTROY-22** For a step that Bootwright applied itself and that no
  Application tracks, Bootwright MUST build its content as the record names
  it and delete exactly those resources.
  Rests on DEC-73.
- **DESTROY-23** When Bootwright deletes the resources of a step itself, it
  MUST leave in place every resource that carries Argo CD's sync option
  `Delete=false`, as the engine does.
  Rests on DEC-73.
- **DESTROY-24** Bootwright MUST delete the Secrets that each `placeSecrets`
  step of the add-on run placed.
  Rests on DEC-73.
- **DESTROY-25** While the Git server does not answer or is lost, Bootwright
  MUST mark as `waiting` only the steps that need it
  (`apply.waiting-for-git`), and MUST continue every other step.

When the server is lost, the `next` names `bootwright apply`, which builds it
again. The deletion of the Application file before the hand-off keeps a later
root Application from applying the removed add-on run again. `DESTROY-22`
covers a step of the bootstrap set before its Application exists, built from
the step folder at the recorded commit. It also covers the engine's own
package, which is never in Git: its content comes from the recorded package
version ([engine](../gitops/engine.md)). An Application file that a person
already deleted counts as deleted. The secret outputs of the add-on run, kept
in the keyring as produced values, go with its records
([secrets](../trust/secrets.md)). A step without an `undo` leaves its effects
in place, and the report says so. The package's `README.md` says what a
removal leaves behind, for example CRDs and data. A template marks a resource
that must stay, such as an object that the cluster itself owns, with
`Delete=false`: the release folder does so for `ClusterVersion`
([versions](../gitops/versions.md)).

### Disks

- **DESTROY-26** Bootwright MUST start the erase of a disk only after the
  leave step of its Machine is done and, when the Machine's cluster is
  selected too, after the removal of that cluster is done.

Which disks are erased, how, in which order inside the Machine's removal, and
when an erase counts as done: [machines](../base/machines.md). A disk without
an erase is left as it is, and the report lists it. To skip a declared erase,
the operator commits a change of `onRemoval`. There is no flag for it.

### Git and the Git server

- **DESTROY-27** `destroy` MUST NOT delete a repository, on the Git server or
  on the controller.
- **DESTROY-28** `destroy` MUST NOT delete a step folder or a `metadata.yaml`
  in Git.
- **DESTROY-29** When Bootwright removes a whole cluster, it MUST NOT commit
  to any Git repository for it.
- **DESTROY-30** Before it removes the add-on run of a managed Git server,
  alone or with its cluster, Bootwright MUST sync back every repository on
  that server.
- **DESTROY-31** If that sync back fails for a repository, Bootwright MUST
  list the removal as a `data-loss` effect that names the repository and its
  last synced commit (`destroy.last-sync-failed`).

So a rebuild finds the same content in Git. A rebuilt server gets back the
commits of the copies. Commits made after the last sync back, users, tokens,
merge requests and branches that were not merged are lost
([git](../gitops/git.md)). `git repo delete` removes a copy that is not
declared.

### Records and the report

- **DESTROY-32** Bootwright MUST drop the record of a step only after its
  observation answers `absent`.
- **DESTROY-33** When a `destroy` ends, Bootwright MUST list per object what
  it left in place (`destroy.left-in-place`): disks without an erase, step
  folders in Git, effects of a step without `undo`, and a registration that it
  could not remove.
- **DESTROY-34** `destroy --all` MUST NOT delete the context, its copies, its
  keyring, the catalog or `foundation`.

A record that stays `unknown` keeps its object, and the next `destroy`
observes it first. When it can never be observed again, `forget` is the way
out. After `destroy --all`, `apply` builds the environment again from the same
repositories.

### Forget

`forget` is for a thing that Bootwright cannot reach, for example a machine
whose BMC burned. It takes `--kind` and `--name`. `forget` is attended only;
an unattended `forget` is refused by [cli](../cli/cli.md).

- **DESTROY-35** `forget` MUST NOT act on any native object.
- **DESTROY-36** `forget` MUST drop Bootwright's records of the selected
  objects and of their parts.
- **DESTROY-37** `forget` MUST list what may still exist of each forgotten
  object.
- **DESTROY-38** Bootwright MUST list every `forget` as a `data-loss` effect,
  with its own line for each disk with a declared erase that will not be
  erased, for each Ceph data host, and for each produced value that the
  `forget` removes from the keyring, naming `secret show --of <Kind>/<name>`
  to save it first.
- **DESTROY-39** If a selected Machine has not left a cluster that this
  context still records, Bootwright MUST refuse the `forget` and name
  `destroy` (`destroy.still-member`).
- **DESTROY-40** Bootwright MUST accept `forget` for an object whether
  `foundation` declares it or not.

The next `apply` builds a forgotten object again when `foundation` still
declares it. A thing that comes back with this context's owner mark is offered
to be taken back ([safety](safety.md)).

### Replace or reset

There are no reset flags and no replace tokens. Each job uses the commands
above:

| Job | Commands |
| --- | --- |
| Replace a failed machine | Remove it from `foundation`; `destroy --undeclared --kind Machine --name <m>`; `forget` when its removal stays `unknown`; add the new Machine; `apply`. |
| Shrink a cluster | Remove the member's entry (`spec.nodes` or `spec.hosts`) and its Machine from `foundation` in one commit; `destroy --undeclared --kind Machine --name <m>`. |
| Reset a Ceph cluster that never completed | `destroy --kind CephCluster --name <c>`; `apply`. Its Machines stay. |
| Change an `immutable` field | `destroy` the object and its dependents; `apply`. |
| Remove an add-on run from one cluster | Take the cluster out of the binding's selection; `destroy --undeclared --kind AddonBinding --name <b>`. |
| Rebuild a lost object | `apply` alone. It finds by positive proof what is `absent` ([apply](apply.md)). |
| Retire the environment | `destroy --all`. |

An object that is removed but still declared comes back at the next `apply`.
To remove something for good, take it out of `foundation` first.

## Scenarios

### DESTROY-S1 Retire the whole environment

Proves: DESTROY-3, DESTROY-15, DESTROY-17, DESTROY-29, DESTROY-30,
DESTROY-34.

- Given the example environment, built and handed off
- When the operator runs `bootwright destroy --all --dry-run`, and then
  `bootwright destroy --all --accept <id>` with the id it printed
- Then Bootwright syncs back the six repositories from `gitlab`
- And it runs the `undo` of `data-foundation` on each cluster, then removes
  the hubs, their KubeVirt Machines, `ocp-east`, `ocp-west`, the resources of
  `ceph-stretch`, the Ceph cluster and its Machines, in reverse build order
- And nothing changes in Git
- And the context, the copies, the keyring, the catalog and `foundation`
  remain, and `apply` can build the environment again

### DESTROY-S2 A shared cluster is refused

Proves: DESTROY-1, DESTROY-8.

- Given the example environment
- When the operator runs `bootwright destroy --kind CephCluster --name
  ceph-stretch`
- Then Bootwright refuses with `destroy.in-use` before any change
- And the message names the four `data-foundation` add-on runs that bind
  `ceph-stretch`, and the selection that would include them

### DESTROY-S3 Remove an add-on from a living cluster

Proves: DESTROY-4, DESTROY-18, DESTROY-19, DESTROY-20, DESTROY-28.

- Given `load-balancer` on `ocp-east` and `ocp-west`, handed off, and nothing
  requires `loadBalancer`
- When the operator deletes `addon-bindings/load-balancer.yaml`, commits it,
  and runs `bootwright destroy --undeclared --kind AddonBinding --name
  load-balancer` with the acceptance id
- Then for `pool`, `instance` and `operator`, in this order, Bootwright
  commits the deletion of each Application file in `infra-basic`, waits for
  the root Application to sync, and deletes the Application with the
  resources finalizer
- And the step folders stay in `infra-basic`, and the report lists them

### DESTROY-S4 A worker leaves a hub

Proves: DESTROY-9, DESTROY-14.

- Given `hub-east-worker-03` and its node entry in `hub-east` are removed
  from `foundation` in one commit
- When the operator runs `bootwright destroy --undeclared --kind Machine
  --name hub-east-worker-03` with the acceptance id
- Then the first step drains the node and removes it from `hub-east`
- And then Bootwright deletes the virtual machine and its disks on `ocp-east`
- And `hub-east` keeps running with two workers

### DESTROY-S5 A Ceph host that is not safe to remove

Proves: DESTROY-10.

- Given stopping `ceph-dc1-03` would leave data without enough copies
- When the operator runs `bootwright destroy --kind Machine --name
  ceph-dc1-03`
- Then the orchestrator's `ok-to-stop` check fails
- And Bootwright refuses with `destroy.leave-unsafe` before any change, and
  names the check

### DESTROY-S6 The Git server does not answer

Proves: DESTROY-25.

- Given `gitlab` does not answer, and the operator committed with `context
  update --local` the removal of `addon-bindings/cluster-management.yaml` and
  of the Machine `hub-west-worker-03` with its node entry
- When the operator runs `bootwright destroy --undeclared` with the
  acceptance id
- Then the steps that commit to Git are `waiting`
  (`apply.waiting-for-git`)
- And `hub-west-worker-03` leaves `hub-west` and is removed
- And the command ends with exit code 4, and the same command finishes the
  rest later

### DESTROY-S7 A Ceph host that burned

Proves: DESTROY-12, DESTROY-13, DESTROY-36, DESTROY-37, DESTROY-38.

- Given the BMC and the system of `ceph-dc1-03` are gone, and the Machine and
  its entry in `spec.hosts` are removed from `foundation`
- When the operator runs `bootwright destroy --undeclared --kind Machine
  --name ceph-dc1-03`
- Then the leave step removes the host from `ceph-stretch` as offline, and
  the removal steps of the Machine stay `unknown`
- When the operator runs `bootwright forget --kind Machine --name
  ceph-dc1-03` at a terminal and types the acceptance id
- Then the plan shows one `data-loss` line for the Ceph data host and one
  for each of its two disks with `metadataClear`
- And Bootwright drops the records and lists what may still exist: the
  disks, not erased, and the registration at Red Hat

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `destroy.in-use` | refused | DESTROY-1, DESTROY-7, DESTROY-11; a delete, uninstall or `context delete` would remove something that a named object, binding, context or declaration still uses. | Add each named dependent to the selection, or remove it first (`destroy`, `forget`, a change of the input files, or `context delete`). For a control-plane member, destroy its cluster. Then run the same command again. |
| `destroy.leave-unsafe` | refused | DESTROY-10, and the leave limits of [ceph](../base/ceph.md): the vendor's leave check fails, or the leave would remove the tiebreaker or go below the minimum of hosts. | Repair the cluster, wait until the vendor check passes, or add a host first; then run the same command again. |
| `destroy.still-member` | refused | DESTROY-39 | Run `destroy` for the Machine, so that it leaves its cluster first. |
| `destroy.last-sync-failed` | note | DESTROY-31 | Read the named commits. Accept the loss, or repair the Git server and run the same command. |
| `destroy.left-in-place` | note | DESTROY-33, and a registration that [os](../base/os.md) leaves in place: one of another consumer, or one of a system that does not answer at `destroy`. | Read the list. Remove each thing with its vendor tool when it must go. |
