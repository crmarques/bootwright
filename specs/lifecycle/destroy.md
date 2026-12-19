# Destroy and forget

- **Area:** `destroy` (rules `DESTROY-n`, codes `destroy.*`)
- **Owns:** `destroy` selection, dependency order, disposition of retained effects and
  `forget`
- **Related:** [plan](plan.md), [safety](safety.md), [apply](apply.md),
  [state](state.md)

## Model

Removal starts from recorded effects. Declarations and observations expose
consumers, changes of ownership and current safety constraints.

1. Continue with recorded pins, or sync and select current intent for new
   work. Follow the [replanning rules](apply.md).
2. Resolve uncertain effects and prove ownership. Present the complete
   impact, including data, active Git writers and every consumer.
3. Show the effects and ask. A preview makes no change.
4. Acquire holds, recheck the evidence, stop relevant reconciliation and
   remove consumers before providers. Verify each result.
5. Report what was removed, retained, detached or left unresolved.

Almost every `destroy` loses data: a cluster, a pool, the disks of a virtual
machine, an add-on run on a living cluster. So the operator accepts the plan
with its acceptance id ([safety](safety.md)).

What a selected object takes with it (its parts):

| Selected object | Its parts |
| --- | --- |
| Any object | The add-on runs that target it (for a cluster: by `DESTROY-17` only). |
| `OpenShiftCluster` | Its hand-off objects: the root Applications, the projects, the engine's Git credential; its placed Secrets. Its Machines are not parts. |
| `CephCluster` | Its Ceph resources. Its Machines are not parts. |
| `AddonBinding` | Every recorded add-on run of the binding, limited by `--target` when given. Apply the explicit [disposition](#retiring-an-add-on-run). |
| `Machine` | Its installed system and registration; for a virtual Machine, the virtual machine and its disks, with its allocation record ([machines](../base/machines.md), MACHINES-68); the media that its steps inserted, for a libvirt domain every media file the pool holds for it (MACHINES-75); the erase of each disk that declares one; its claim. |
| `GitOpsBinding` | The root Application and both projects of each pair that it wires, with the engine's Git credential of a cluster that no other pair on that server uses. Dependents: every add-on run with a `k8s` step through it. |
| `GitRepository` | Nothing on the server or the controller (`DESTROY-31`); `git delete` removes the copy. Dependents: each `GitOpsBinding` and `AddonBinding` that names it. |
| `GitServer` | Preserve an external server and its projects. For managed Git, the add-on run that it names (`DESTROY-34`, `DESTROY-35`). Dependents: every `GitRepository` on it. |
| `GitOpsEngine` | The add-on run of its binding. Dependents: each `GitOpsBinding` that names it. |

What counts as a dependent (`DESTROY-1`). An object that is not selected
depends on a selected one when:

| Dependent | Example |
| --- | --- |
| It references the selected object. | A Machine on a selected `Network` or `MachineProvider`. |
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
  one of `--all`, `--kind` with `--name` or `--selector`, `--name` with
  kind-qualified names (`DESTROY-57`), or `--undeclared`.
  A selector for destroy or forget matches declarations at the pinned
  blueprint revision. Apply the same retirement rules to their names.
  Reject selectors with `--undeclared` because removed objects have no
  current labels. Resuming uses the reviewed plan.
- **DESTROY-3** With `--all`, Bootwright MUST select every recorded owned
  effect and each claimed Machine. Exclude pre-install reservations, which
  [context deletion](state.md#deleting-a-context) releases under SAFETY-13.
  If the plan is empty but this context has reservations, report their
  count and show how to preview context deletion. Never release them
  during destroy. If the empty plan leaves installation claims, refuse
  with `destroy.in-use` and name the machines for reconciliation.
  Observe declared targets without records. Do not infer ownership or
  remove a provided host.
- **DESTROY-4** With `--undeclared`, Bootwright MUST select only recorded
  objects absent from the pinned declaration and deselected runs awaiting a
  disposition. Narrow the set by the given kind, names and target.

- **DESTROY-5** When `--undeclared` is given with `--kind` and `--name` of a
  declared object, Bootwright MUST also select the owned parts of that object
  that its declaration no longer names, as the file of the kind lists them.
  See DEC-98.
- **DESTROY-57** Without `--kind`, `destroy` and `forget` MUST read `--name`
  as a comma-separated list of kind-qualified names `<Kind>/<name>`, which
  may name several kinds, alone or with `--undeclared`. The selection is the
  union of what each kind's names select with `--kind`, and dependents are
  checked against that whole selection. Every entry MUST name a kind of
  `blueprint`; a qualified entry with `--kind`, an unqualified entry without
  it, an empty name or another kind is refused with `cli.usage`.

A name that is neither declared at the pinned commit nor recorded is refused
by the command line ([cli](../cli/cli.md)). The parts of a `CephCluster` that
`DESTROY-5` selects are listed in [ceph](../base/ceph.md). A selection names
its objects. Anyone who can merge into `blueprint` can change a label, so a
label never authorizes removal. Show every resolved identity for approval.

### Dependents

- **DESTROY-1** `destroy` MUST remove only the selected objects and their own
  parts, and MUST refuse before any change while an object that is not
  selected depends on one of them (`destroy.in-use`). A member Machine that
  can leave its cluster the vendor's way is not such a dependent: it leaves
  first.
- **DESTROY-6** Bootwright MUST find dependents in the pinned declarations, in
  the records and in what it observes, so that a reference removed from an
  input file does not hide a real user. A declared dependent with no record
  is not in use of a selected step that never finished an attempt, has no
  identity, receipt or earlier attempt and was never retired, because a
  dependent acts only after what it needs is done.
- **DESTROY-7** If an observation that could show a dependent gives no
  answer, Bootwright MUST treat that dependent as present.
- **DESTROY-8** When it refuses with `destroy.in-use`, Bootwright MUST name
  each dependent and its available resolution. Foreign or shared effects
  require their owners to resolve the conflict.

`destroy` never widens the selection by itself. The operator can
include owned dependents or retire them first.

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
- **DESTROY-12** Bootwright MUST use a vendor's offline removal procedure
  only after proving the member's identity, permanent loss and isolation
  independently of a timeout. Require the vendor's safety checks and
  explicit acceptance of the data at risk. Missing proof blocks removal
  with `destroy.leave-unsafe`.
- **DESTROY-13** When a leaving Machine cannot be reached, Bootwright MUST
  record the removal steps of the Machine itself as `unknown`.

[Ceph](../base/ceph.md) checks `ok-to-stop` and cluster limits before
draining a reachable host. Wait for `safe-to-destroy` before removing it.
A member selected by `DESTROY-5` leaves the cluster but keeps its Machine.
For verified loss, follow the offline procedure for the Ceph host or
[OpenShift worker](../base/openshift.md). Removing a node record cannot
prove that the Machine was erased. [Apply](apply.md) never removes a member.

### Parts and order

- **DESTROY-14** When Bootwright removes an object, it MUST include its
  owned parts from [Model](#model) after proving their identity.
- **DESTROY-56** A removal MUST NOT refuse a thing only because its install
  failed or stopped part-way, because it is degraded, or because it was
  upgraded after its install. A leave still passes its safety checks
  (`DESTROY-10`, `DESTROY-12`).
- **DESTROY-59** A removal, `destroy` or `forget`, with or without
  `--dry-run`, MUST rebuild and retire each step only from recorded
  evidence: its record, the request at its recorded commit and the proofs
  that its attempt saved. It runs no step that produces an input, so it MUST
  NOT wait for one, such as a fresh RAM-only Linux inventory
  ([MACHINES-48](../base/machines.md)). A removal step that still asks for
  such an input refuses with `destroy.input-unavailable`, names the input,
  and names the `forget` preview of its object as the next command.
- **DESTROY-15** Bootwright MUST remove consumers before providers using
  the recorded dependency graph and verified live dependencies. Use the
  recorded request and package for each inverse. Schedule independent
  branches under [PLAN-23](plan.md). Fold owned parts into their parent's
  dependency graph and publish their retirement in one journal update.
- **DESTROY-16** Bootwright MUST remove each kind only with its documented
  provider procedure.
- **DESTROY-17** Bootwright MUST run declared `undo` playbooks only for
  observed external effects still owned by the selected run. Prove their
  consumers have released them first.

A removal step that fails, ends `unknown` or waits stops only the steps that
need it, and every other step continues ([plan](plan.md)). A removal step
that fails, times out or is interrupted is reported by the rules of
[apply](apply.md) for every operation.

- **DESTROY-18** Before removing a whole cluster, Bootwright MUST list
  all affected workloads, including transferred, detached and externally
  managed resources. Include their loss in consent. Verify that relevant
  roots, children and native reconcilers can no longer issue writes,
  fence external consumers and recheck shared storage. An unproved
  boundary blocks removal. Preserve Git entries for a future rebuild.
  Remove external effects only under DESTROY-17.

A Ceph cluster has one removal path, which [ceph](../base/ceph.md) owns:
disable the cephadm module while the cluster answers, then run `cephadm
rm-cluster --force --zap-osds --fsid <fsid>` on every host. `--force` is
cephadm's own confirmation of the loss that the operator already accepted.

The supported path requires exclusive hosts and one whole disk per LVM
OSD. Match FSID, daemon names, OSD IDs, disk serials, sizes and declared
WWNs on each host. Record intent before disabling the module and confirm
its state before purging. Resume only against the same approved inventory.
Skip verified absent hosts after confirmed disablement. Stop on partial
or conflicting evidence. Remove the bootstrap host last and retire owned
native child records with the parent only after every host proves absence.
A replication is withdrawn first by its own removal, and `--all` plans that
withdrawal before both purges ([ceph-resources](../base/ceph-resources.md)).
External consumers must be withdrawn separately.

#### Cluster retirement review

- **DESTROY-48** Before it retires a whole cluster that has a recorded
  native identity, Bootwright MUST read the
  protected evidence file
  `/etc/bootwright/retirements/<context-id>/cluster/<step-hash>.json`,
  where `<step-hash>` is the lowercase SHA-256 of the JSON-encoded step ID.
  The file follows the [protected evidence files](safety.md#protected-evidence-files) contract, lives
  at most 30 minutes and has the fields of the table below. A missing,
  expired, changed or mismatched file blocks the cluster
  (`destroy.review-required`). An OpenShift install that never recorded a
  cluster has no recorded native identity and needs no file
  ([OPENSHIFT-45](../base/openshift.md#removing-a-cluster)).

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `step`, `identity`, `request` | The step ID and the recorded native identity and request. |
| `inventory` | The lowercase SHA-256 of the compact recorded receipts, in order. |
| `exclusive`, `consumersStopped`, `writersHeld`, `recoveryVerified` | `true`. |
| `checked`, `expires` | RFC 3339 times at most 30 minutes apart. |

- **DESTROY-49** Bootwright MUST keep the hold of the cluster through the
  final native check, record a stable retirement id separately from the
  provisioning attempt, and refuse an unknown disk, host, incarnation or
  consumer. A cluster retirement MUST NOT authorize a later Machine erase.

### Retiring an add-on run

- **DESTROY-19** Bootwright MUST require `--disposition` when
  `--kind AddonBinding` or `--undeclared` selects runs for retirement.
  With one named binding, `--target <name>` selects one recorded target.
  Without it, show all matching targets. Refuse missing or ambiguous choices
  with `destroy.disposition-required`. Mixed selections of undeclared
  objects and add-on runs permit only `remove`. Reject `--target` without a
  matching single named binding or any disposition on `--all`, which retires
  each recorded run as `DESTROY-60` states. Ordinary teardown, including
  `--all`, removes owned parts without retiring declarations.
- **DESTROY-60** `destroy --all` MUST retire each recorded step of an add-on
  run as ordinary teardown and record no disposition, so that the next
  `apply` builds the run again from the preserved Git entries. A recorded
  `retain` choice is retired the same way, and the preview names each such
  step and what it retires with. A step whose target is an OpenShift
  cluster, a Machine or a Ceph cluster that the same plan removes retires
  with that target: its record leaves with the target's verified absence in
  the same journal update (`DESTROY-15`, `DESTROY-37`), the target's
  removal lists it as a `data-loss` effect, and Bootwright withdraws no
  entry, commits nothing to Git (`DESTROY-33`) and runs no `undo` for it. A
  removal that keeps the host, such as a claimed Machine, does not count as
  removing the target. An `ansible` step without `reverts` may have effects
  outside its target, on what its run needs: the objects the run's first
  step records as needed, followed through the run's earlier steps and
  through the steps of every other run it needs, and the external services
  of those runs. An `undo` writes to nothing of the kinds Secret,
  MachineImage and GitOpsBinding; every other needed object counts, such as
  an identity provider, a DNS server, a load balancer, a Git repository or a
  GitOps engine. When its pinned package declares an `undo`, or the pinned
  blueprint no longer holds its package, the step retires with its target
  only when the plan also removes each of those objects and those runs use
  no external service. A step whose target stays is retired only when it is
  an `ansible` step whose package declares no `undo`: its record is
  released, whatever its attempt finished, once its worker is proved stopped
  (`SAFETY-56`). The effects of an `ansible` step without `undo` on a target
  or a needed object that stays are left in place and listed (`DESTROY-27`,
  `DESTROY-38`). A run step whose worker may still run needs the same stop
  proof before its target is removed; such a step has no driver of its own,
  so only the stop proof admits it. Bootwright MUST refuse every other step
  before any
  change with `destroy.disposition-required`, and name the step, the object
  that stays and the preview of `--disposition remove` for that run, or the
  preview of `forget` where no disposition can retire it. See DEC-153.
- **DESTROY-20** Bootwright MUST persist the accepted choice and completion
  separately for each [run identity](../gitops/bindings.md),
  with the recipe, prior ownership, native ids and Git entries. Apply the
  following disposition on every rebuild. A missing folder or a renewed
  selector match cannot override a recorded choice. Require
  [reviewed reactivation](../gitops/git.md).

| Disposition | Current effects | Rebuild |
| --- | --- | --- |
| `retain` | Keep the add-on run, prerequisites, credentials and active reconciliation. Require a complete recorded recipe. | Use the last effective binding and selected Git content even after deselection. |
| `detach` | Release management after removing only the verified Application entries and tracking objects without cascade. Preserve workloads, credentials and external effects. Record the receiving owner and any remaining shared access. | Exclude the add-on run. Show surviving dependencies and forbid taking them back automatically. |
| `remove` | Stop management and remove only the verified, exclusively owned effects below. | Exclude the retired run. Keep templates and overlays in Git. |

- **DESTROY-21** Before detach or remove, Bootwright MUST verify the target generation
  and live inventory. For engine-tracked content, verify transfer, source,
  revision, project, destination and child UID. Compare the impact to the approved
  set under holds. Refuse a new consumer, unexpected owner, replacement or
  unverifiable inventory (`destroy.in-use`). For detach, verify the next
  owner's access and absence of any cascading finalizer before deleting
  a tracking object. No `undo` or Secret deletion runs on detach.
- **DESTROY-22** For detach or remove, Bootwright MUST withdraw each tracked
  Application entry using the [reviewed branch update](../gitops/git.md).
  Record the intended change before writing. On interruption observe the
  actual branch and root before repeating a write.
- **DESTROY-23** If a root is active, Bootwright MUST prove that pruning
  cannot delete the child during withdrawal, then wait for the root to
  reconcile the entry's removal. Verify no controller can reintroduce the
  child, disable automatic child sync and confirm no sync remains active.
- **DESTROY-24** For `remove`, Bootwright MUST recheck tracked resources
  and ownership before using Argo CD's resources finalizer. Allow cascade
  only if its complete impact is approved. Verify each deletion or recorded
  retention. Refuse cascading removal of node network policies, network attachments,
  user-defined networks, hub management, backup and DR
  resources. Detach and use vendor procedures for decommissioning, or let
  the run's own `undo` revert them: a step that another step of the run
  reverts ([PACKAGES-56](../gitops/packages.md)) is withdrawn without
  cascade and without deleting its resources, and that `undo` runs after it.
  An unexpected change stops the step.
- **DESTROY-25** Before hand-off, Bootwright MUST check for a transfer that
  completed during an interruption. Skip root withdrawal only if the entry
  was never exposed and no controller owns the child.
- **DESTROY-26** For direct resources under `remove`, Bootwright MUST delete
  only the recorded, still matching native objects. A newly rendered
  manifest cannot enlarge the deletion set.
- **DESTROY-27** Bootwright MUST preserve and report resources marked
  `Delete=false`, shared effects and effects without a safe inverse.
- **DESTROY-28** Bootwright MUST delete only placed Secrets proved
  exclusive to a removed run, after their consumers stop. Ending external
  access needs separate [consent](safety.md).
- **DESTROY-29** Bootwright MUST follow the [outage rules](apply.md).
  An unconfirmed Git withdrawal blocks every dependent removal. Bootwright
  MUST also act as `Cluster retirement review` states.

#### Add-on run retirement review

- **DESTROY-50** Before it detaches or removes an add-on run, Bootwright
  MUST read the protected evidence file
  `/etc/bootwright/retirements/<context-id>/addon-run/<step-hash>.json`,
  where `<step-hash>` is the lowercase SHA-256 of the JSON-encoded recorded
  step ID. The file follows the [protected evidence files](safety.md#protected-evidence-files)
  contract, lives at most 15 minutes and has the fields of the table below.
  Bootwright MUST recheck that the file is present and has the same digest
  at every observation of the retirement. A missing, expired, changed or
  mismatched file blocks the run (`destroy.review-required`). Under an
  active root, Bootwright MUST withdraw the run's entries as `Reviewed
  withdrawal` states.

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `step`, `request` | The recorded step ID and request. |
| `clusterID` | The recorded identity of the target cluster. |
| `disposition` | `detach` or `remove`, as accepted. |
| `checked`, `expires` | RFC 3339 times at most 15 minutes apart. |
| `resources` | Each recorded Kubernetes resource key, mapped to its observed `uid` and `resourceVersion`. |
| `receiver`, `accessVerified` | For `detach`: the receiving principal, and `true` after its access was tested. |
| `exclusive`, `consumersStopped` | For `remove`: `true` after other writers were fenced and native consumers checked. |
| `withdrawal`, `writersHeld` | Under an active root: the reviewed withdrawal commit (`DESTROY-52`), and `true` while competing writers are held. |
| `cascadeApproved` | For `remove` with cascade: `true`. |
| `revokeAccess` | For the `undo` of an external Ceph export (`DESTROY-53`): `true`. |

- **DESTROY-51** Bootwright MUST keep the fence of other writers through
  the end of the retirement and require a new review for a changed
  inventory. A retry MAY omit a resource that is gone from the live
  observation only after its durable removal intent. Bootwright MUST NOT
  infer an inverse for a vendor-managed resource.

#### Reviewed withdrawal

- **DESTROY-52** For an active root, Bootwright MUST withdraw a run's
  entries in one commit whose sole change deletes all the selected run's
  child entries and whose only parent is the original branch head. It MUST
  publish that commit only after a review under the [Git publication rules](../gitops/git.md)
  and only when every add-on run retirement review of the withdrawal names
  the same `withdrawal` commit and confirms `writersHeld`. Observe the
  watched branch through both accounts and publish with the original lease.
  Retry at the exact reviewed revision. Require the recorded root to observe
  that revision with pruning disabled before stopping child sync. Detach
  without cascade. For removal require `cascadeApproved` and a complete,
  exclusive live inventory.
- **DESTROY-53** For an external Ceph export, Bootwright MUST keep the
  original attempt and sealed output identities, and MUST invoke the pinned
  package's `undo` only with `revokeAccess` in the review, after the
  connection and Secret are gone. Observe the vendor state again after
  `undo`. Leave access in place on detach, conflicting keys or missing
  evidence.

### Disks

- **DESTROY-30** Bootwright MUST start the erase of a disk only after the
  leave step of its Machine is done and, when the Machine's cluster is
  selected too, after the removal of that cluster is done.

Which disks are erased, how, in which order inside the Machine's removal, and
when an erase counts as done: [machines](../base/machines.md). A disk without
an erase is left as it is, and the report lists it. To skip a declared erase,
the operator commits a change of `onRemoval`. There is no flag for it.

### Git and the Git server

- **DESTROY-31** `destroy` MUST NOT delete a repository, on the Git server or
  on the controller.
- **DESTROY-32** `destroy` MUST NOT delete a step folder or a `metadata.yaml`
  in Git.
- **DESTROY-33** When Bootwright removes a whole cluster, it MUST NOT commit
  to any Git repository for it.
- **DESTROY-34** Before it removes the add-on run of a managed Git server,
  alone or with its cluster, Bootwright MUST freeze Git writes, sync every repository and
  verify the saved Git objects and independent recovery material before
  removing storage. Record final branch heads and policy identities.
  Report the coverage of independent service backups before consent.
- **DESTROY-35** If that sync back fails for a repository, Bootwright MUST
  list the removal as a `data-loss` effect that names the repository and its
  last synced commit (`destroy.last-sync-failed`).

- **DESTROY-36** After successful final sync and verified planned teardown,
  Bootwright MUST mark the preserved copies as current unpublished
  authorities. Ordinary `apply` can rebuild from them. If final sync fails,
  require an independently recoverable point and renewed acceptance of
  known exposure and any unknown interval. Mark copies as stale and
  require [disaster recovery](state.md).

### Records and the report

- **DESTROY-37** Bootwright MUST retire an active removal record only after
  confirmed absence or verified disposition. Keep the evidence needed to
  prevent reseeding or repeated cleanup.
- **DESTROY-38** When a `destroy` ends, Bootwright MUST list per object what
  it left in place (`destroy.left-in-place`): disks without an erase, step
  folders in Git, effects of a step without `undo`, and a registration that it
  could not remove.
- **DESTROY-39** `destroy --all` MUST NOT delete the context, its copies, its
  keyring, the catalog or `blueprint`.

A record that stays `unknown` keeps its object, and the next `destroy`
observes it first. When it can never be observed again, `forget` is the way
out, also during an unfinished operation (`DESTROY-55`). Whole-environment
teardown preserves retirement decisions.

### Over an unfinished operation

- **DESTROY-55** A `destroy` over an unfinished `apply` or machine
  `discover`, an `apply` over an unfinished `discover` (MACHINES-58), and a
  `forget` over an unfinished `apply` or `destroy`, MUST supersede that
  operation when its command or scope differs, instead of being refused. Its
  selection MUST include every record that is not `done`, except an
  inventory boot recorded `failed`, which proved its worker stopped and
  holds no effect, so a removal that selects it releases its record without an
  identity; otherwise Bootwright refuses (`apply.replan-required`)
  and names those records. A started attempt with
  no verified identity is removed only when observed absent with its worker
  stopped, or present with verified ownership; otherwise the removal stops
  with `safety.unknown-state`. `destroy` still needs the stop proof of
  `SAFETY-39` for an `unknown` effect; `forget` needs none (`DESTROY-40`).
  The new operation records `supersedes` with the id of the operation it
  replaces, which its acceptance id covers (`SAFETY-19`). Once the removal is
  durably accepted, the superseded operation is closed: `operation resume` of
  it is refused with `apply.superseded`, and `operation list` shows it
  `superseded`.

- **DESTROY-58** When it refuses a `destroy` or `forget` with
  `apply.replan-required` under `DESTROY-55`, Bootwright MUST name as the
  next command a dry run of the same verb whose `--name` lists, as
  kind-qualified names (`DESTROY-57`) and once each, the object of every
  step of the refused plan and the object of every record it missed, for
  example `Machine/node-1` for the record `Machine/node-1/inventory`. That
  command keeps `--disposition` and drops `--all`, `--undeclared` and
  `--target`, which could not select every missed record. A missed record of
  content that no removal selects (a `Secret` or a `MachineImage`, which
  `destroy` retains) has no such command: Bootwright names it as such and
  names the resume preview of the unfinished operation instead.

A removal that itself ends unfinished continues with its own command and
scope. A superseded operation is never resumed; after the removal, a fresh
`apply` plans from current intent.

### Retirement records

- **DESTROY-54** Bootwright MUST change the state of a retirement record
  only as the table below states, and MUST decide each retirement step with
  one of `remove`, `detach`, `retain`, `release` or `forget`. A terminal
  record leaves the current records, so the step is `none`
  ([plan](plan.md#states)), and stays in the retirement history.

| Record state | Entered by | Left by |
| --- | --- | --- |
| `retiring` | Recorded removal or detachment intent before the first effect of the retirement, with a stable retirement id. The provisioning attempt is kept. | A verified result enters the terminal state. An uncertain or interrupted effect stays `retiring`, and nothing acts until `SAFETY-39` proves that the retirement attempt stopped (`safety.unknown-state`). |
| `removed` | Verified absence after `destroy` or `--disposition remove`, and each part or add-on step retired with its parent or target (`DESTROY-37`, `DESTROY-60`). | Terminal. After an ordinary teardown, the next `apply` may create the thing again. A run retired with `remove` is excluded from rebuilds (`DESTROY-20`). |
| `detached` | Verified `detach` (`DESTROY-21`). | Terminal. Rebuilds exclude the run and never take it back (`DESTROY-20`). |
| `forgotten` | `forget` (`DESTROY-41`). | Terminal. No creation at the target until isolation and absence are proved (`DESTROY-46`, `safety.isolation-required`). |
| `released` | `release` of a record whose thing Bootwright did not create, such as a claim, or of an add-on step without `undo` whose target stays (`DESTROY-60`), with no native effect. | Terminal. |

A `retain` decision changes no record state: the run stays `done` with its
recorded recipe.

### Forget

`forget` is for a thing that Bootwright cannot reach, for example a machine
whose BMC burned. It takes `--kind` with `--name` or `--selector`. `forget` is attended only;
an unattended `forget` is refused by [cli](../cli/cli.md).

- **DESTROY-40** `forget` MUST NOT act on any native object.
- **DESTROY-41** `forget` MUST relinquish management of the selected
  objects and their parts. Preserve their identities and unresolved effects
  in a retirement record.

- **DESTROY-42** `forget` MUST list what may still exist of each forgotten
  object.
- **DESTROY-43** Bootwright MUST list every `forget` as a `data-loss` effect,
  with its own line for each disk with a declared erase that will not be
  erased, for each Ceph data host, and for each produced value that the
  `forget` removes from the keyring, naming `secret reveal --of <Kind>/<name>`
  to save it first.
- **DESTROY-44** If a selected Machine has not left a cluster that this
  context still records, Bootwright MUST refuse the `forget` and name
  `destroy` (`destroy.still-member`).
- **DESTROY-45** Bootwright MUST accept `forget` for an object whether
  `blueprint` declares it or not.

- **DESTROY-46** Bootwright MUST NOT treat `forget` as proof of absence,
  release of external consumers, or authority to recreate. Require confirmed
  isolation of any surviving writer and prove absence at the replacement
  target before another creation.

### Replace or reset

There are no reset flags and no replace tokens. Each job uses the commands
above:

| Job | Commands |
| --- | --- |
| Replace a failed machine | Remove it from `blueprint`; `destroy --undeclared --kind Machine --name <m>`; `forget` when its removal stays `unknown`; add the new Machine; `apply`. |
| Shrink a cluster | Remove the member's entry (`spec.nodes` or `spec.hosts`) and its Machine from `blueprint` in one commit; `destroy --undeclared --kind Machine --name <m>`. |
| Reset a Ceph cluster that never completed | `destroy --kind CephCluster --name <c>`, which supersedes the unfinished `apply` (`DESTROY-55`); `apply`. Its Machines stay. |
| Reset an install that failed in several kinds | Review the dry run that the `apply.replan-required` refusal names, `destroy --name <Kind>/<name>,... --dry-run` (`DESTROY-57`, `DESTROY-58`), and approve it; `apply`. |
| Change an `immutable` field | `destroy` the object and its dependents; `apply`. |
| Remove an add-on run from one cluster | Review `destroy --kind AddonBinding --name <b> --target <cluster> --disposition remove --dry-run` and approve the exact run. |
| Rebuild a lost object | `apply` after positive proof of absence. Git authority loss requires [recovery](state.md). |
| Move a GitOps repository route | No supported sequence yet. The recorded route stays active ([GIT-58](../gitops/git.md)) until an authorized rebuild or replacement proves the new identity, history, grants and hand-off. `destroy` never deletes the repository (`DESTROY-31`). |
| Retire the environment | `destroy --all`. |

An ordinary teardown leaves declarations available for the next `apply`.
Explicit run retirement survives a renewed selector match.

### Direct delivery

- **DESTROY-47** Bootwright MUST retire direct packages by their recorded
  target generation, delivery owner and exact native inventory. Require
  explicit disposition, consumer checks and consent. Never withdraw a Git
  entry for a direct-only run or delete a resource owned by a live engine.
  During a pending transfer, settle ownership first. Preserve external
  services, host clusters and foreign projects regardless of scope.

## Scenarios

### DESTROY-S1 Retire the whole environment

Proves: DESTROY-3, DESTROY-15, DESTROY-33, DESTROY-34, DESTROY-39,
DESTROY-60.

- Given the example environment, built and handed off
- When the operator runs `bootwright destroy --all --dry-run`, and then
  `bootwright destroy --all --accept <id>` with the id it printed
- Then Bootwright syncs back the six repositories from `gitlab`
- And it removes the hubs, their KubeVirt Machines, `ocp-east`, `ocp-west`,
  the resources of `ceph-stretch`, the Ceph cluster and its Machines, in
  reverse build order
- And every add-on run retires with the cluster it runs on. No `undo` runs:
  the Ceph users of `data-foundation` go with `ceph-stretch`
- And nothing changes in Git
- And the context, the copies, the keyring, the catalog and `blueprint`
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

Proves: DESTROY-4, DESTROY-22, DESTROY-23, DESTROY-24, DESTROY-32.

- Given `load-balancer` on `ocp-east` and `ocp-west`, handed off, and nothing
  requires `loadBalancer`
- When the operator deletes `addon-bindings/load-balancer.yaml`, commits it,
  and runs `bootwright destroy --undeclared --kind AddonBinding --name
  load-balancer --disposition remove` with the acceptance id
- Then for `pool`, `instance` and `operator`, in this order, Bootwright
  commits the deletion of each Application file in `infra-basic`, waits for
  the root Application to sync, and deletes the Application with the
  resources finalizer
- And the step folders stay in `infra-basic`, and the report lists them

### DESTROY-S4 A worker leaves a hub

Proves: DESTROY-9, DESTROY-14.

- Given `hub-east-worker-03` and its node entry in `hub-east` are removed
  from `blueprint` in one commit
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

Proves: DESTROY-29.

- Given a local edit deselecting an add-on run while published Git is unreachable
- When the operator runs `bootwright destroy --undeclared --disposition remove`
- Then the command waits for fresh intent with `apply.waiting-for-git`
- And no child, workload or credential is removed

### DESTROY-S7 A Ceph host that burned

Proves: DESTROY-12, DESTROY-13, DESTROY-41, DESTROY-42, DESTROY-43.

- Given the BMC and the system of `ceph-dc1-03` are gone, and the Machine and
  its entry in `spec.hosts` are removed from `blueprint`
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

### DESTROY-S8 Retirement under a running root

Proves: DESTROY-19, DESTROY-20, DESTROY-21, DESTROY-23.

- Given two unselected runs under an existing root
- When the operator retains one and detaches the other
- Then only the detached child's tracking is removed, with no cascade
- And its workloads, credentials and external effects remain
- And a rebuild restores only the retained run
- And a replaced child UID blocks removal even if the name is unchanged

### DESTROY-S9 An interrupted transfer

Proves: DESTROY-47.

- Given a direct run whose hand-off stopped after the child began syncing
- When the operator asks to remove the run
- Then unresolved ownership blocks removal until verification identifies
  the active writer and the native resources covered by consent

### DESTROY-S10 An expired cluster retirement review

Proves: DESTROY-48, DESTROY-49.

- Given a cluster retirement review for `ocp-west` whose `expires` has passed
- When the operator runs `bootwright destroy --kind OpenShiftCluster --name
  ocp-west` with the acceptance id
- Then Bootwright blocks `ocp-west` with `destroy.review-required` and shuts
  down none of its Machines
- When the operator writes a fresh review and runs the same command again
- Then the retirement keeps the same retirement id, and it erases no disk of
  the Machines of `ocp-west`

### DESTROY-S11 A changed inventory during add-on run removal

Proves: DESTROY-50, DESTROY-51.

- Given an accepted `--disposition remove` of `load-balancer` on `ocp-east`,
  with a review whose `resources` list the recorded objects
- When a recorded resource gets a new `uid` before its deletion
- Then Bootwright deletes nothing more and blocks the run with
  `destroy.review-required`
- And the fence of other writers stays in place until a new review is
  written and the command completes

### DESTROY-S12 An apply that never completed

Proves: DESTROY-55.

- Given `apply` `op-41` whose start of the unit of `time` failed, so the
  step is `unknown` and the operation is unfinished
- When the operator runs `bootwright destroy --kind NTPServer --name time`
  without a stop proof for the attempt
- Then Bootwright refuses with `safety.unknown-state` before any change
- And `bootwright forget --kind NTPServer --name time --dry-run` shows a plan
  that supersedes `op-41`
- When the stop proof is written and the operator runs
  `bootwright destroy --all` with the acceptance id
- Then Bootwright observes the unit absent, retires every record and records
  that the operation supersedes `op-41`
- And `bootwright operation resume --id op-41` is refused with
  `apply.superseded`, and `bootwright context delete` succeeds

### DESTROY-S13 Removing a cluster that never finished

Proves: DESTROY-56.

- Given the `CephCluster` `ceph-east` whose bootstrap stopped after the first
  monitor, and the stop proof of that attempt
- When the operator runs `bootwright destroy --kind CephCluster --name
  ceph-east` with the acceptance id
- Then Bootwright proves the recorded FSID on each recorded Ceph host and
  removes what the attempt made
- And it does not refuse because the cluster is incomplete or reports no
  health

### DESTROY-S14 An apply that failed in two kinds

Proves: DESTROY-57, DESTROY-58.

- Given `apply` `op-52` in context `lab` whose OS installs of the Machines
  `node-1` and `node-2` failed, and whose install of the OpenShiftCluster
  `ocp-a` that they form failed too
- When the operator runs `bootwright destroy --kind OpenShiftCluster --name
  ocp-a --dry-run`
- Then Bootwright refuses with `apply.replan-required`, names the records of
  `node-1` and `node-2` and suggests `bootwright destroy --context lab --name
  Machine/node-1,Machine/node-2,OpenShiftCluster/ocp-a --dry-run`
- When the operator runs that command
- Then the preview supersedes `op-52` and plans the removal of the cluster
  and of both Machines, the steps that `--kind Machine` and `--kind
  OpenShiftCluster` would plan for the same names
- And `bootwright destroy --kind Machine --name OpenShiftCluster/ocp-a` and
  `bootwright destroy --name ocp-a` are refused with `cli.usage`

### DESTROY-S15 A removal that would wait for a planned input

Proves: DESTROY-59.

- Given `apply` `op-61` in context `lab` whose install of `ocp-c` failed
  before its first boot, and the RAM-only Linux inventory of the Machines of
  `ocp-c` expired
- When the operator runs `bootwright destroy --context lab --name
  OpenShiftCluster/ocp-c --dry-run`
- Then the preview plans the removal of `ocp-c` from its record and its
  recorded commit, and boots no inventory
- When a removal step of another kind still asks for an input that a planned
  step produces
- Then Bootwright refuses with `destroy.input-unavailable`, names the input
  and the step, and names `bootwright forget --context lab --name <Kind>/<name>
  --dry-run`, never `cli.defect`

### DESTROY-S16 Retiring a context with add-on runs

Proves: DESTROY-17, DESTROY-19, DESTROY-60.

- Given context `lab` with the OpenShiftCluster `ocp-a` and its Machines,
  the add-on run `load-balancer` on `ocp-a`, and the run `host-update` of
  `rhel-update`, which declares no `undo`, on the provided host `bastion`
- When the operator runs `bootwright destroy --all --dry-run`
- Then the plan removes `ocp-a` with the steps of `load-balancer` as its
  `data-loss` effects, plans nothing in Git and releases the record of
  `host-update` on `bastion`, whose effects it lists as left in place
- And after the removal no disposition is recorded, and `apply` builds
  `load-balancer` and `host-update` again
- Given instead the run `data` of `fdf-external-ceph` on `ocp-a`, whose Ceph
  cluster another context provides
- Then `bootwright destroy --all --dry-run` refuses with
  `destroy.disposition-required` before any change, names the step
  `ceph-details` of `data` on `ocp-a` and the Ceph cluster, and names
  `bootwright destroy --context lab --kind AddonBinding --name data --target
  ocp-a --disposition remove --dry-run`
- When the operator accepts that removal with its reviews
- Then the `undo` of `ceph-details` removes the marked Ceph users after the
  connection and Secret of `data` are gone, and `destroy --all` then
  retires the rest
- Given instead a run on a Fleet whose hub `ocp-a` is removed
- Then `--all` refuses that run, because removing a Fleet takes nothing with
  it, and names `bootwright forget --context lab --kind AddonBinding --name
  <binding> --dry-run`, which leaves the run's objects on the hub until the
  hub goes

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `destroy.absence-not-proved` | failed | DESTROY-37: a removal ran, and the observation after it does not prove the thing absent. This code wins over the removal or observation failure that the message also names. | Read the named failure and fix its cause. Then run the same `destroy` again; it observes the object before it acts. |
| `destroy.input-unavailable` | refused | DESTROY-59: a removal step asked for an input that only a planned step produces, and a removal runs none. | The removal of that kind still lacks a path from recorded evidence: report it with the message. To stop managing the object and leave what it made in place, review the named `forget --name <Kind>/<name> --dry-run` (DESTROY-41, DESTROY-42). |
| `destroy.disposition-required` | refused | DESTROY-19, DESTROY-60 | Preview the named binding and target with `--disposition retain`, `--disposition detach` or `--disposition remove`. Separate unrelated objects first. For `--all`, retire each named run with the named preview first, or `forget` it where the message names no disposition, then run `--all` again. |
| `destroy.in-use` | refused | DESTROY-1, DESTROY-7, DESTROY-11; a delete, uninstall or `context delete` would remove something that a named object, binding, context or declaration still uses. | Add each named dependent to the selection, or remove it first (`destroy`, `forget`, a change of the input files, or `context delete`). For a control-plane member, destroy its cluster. For controller uninstall, review the named contexts and shared catalog entries with the suggested dry runs. Then run the same command again. For a context whose records cannot be read, preview `context delete --name <name> --abandon --dry-run` or `controller uninstall --discard-unreadable --dry-run`. |
| `destroy.leave-unsafe` | refused | DESTROY-10, and the leave limits of [ceph](../base/ceph.md): the vendor's leave check fails, or the leave would remove the tiebreaker or go below the minimum of hosts. | Repair the cluster, wait until the vendor check passes, or add a host first; then run the same command again. |
| `destroy.review-required` | blocked | DESTROY-48, DESTROY-50: the retirement review is missing, expired, changed or does not match the record or the live inventory. | Check the named object again, write a fresh review at the path that the message names with the fields of its table, and run the same command again. |
| `destroy.still-member` | refused | DESTROY-44 | Run `destroy` for the Machine, so that it leaves its cluster first. |
| `destroy.last-sync-failed` | note | DESTROY-35 | Read the named commits. Accept the loss, or repair the Git server and run the same command. |
| `destroy.left-in-place` | note | DESTROY-38, and a registration that [os](../base/os.md) leaves in place: one of another consumer (OS-52). A system that does not answer blocks its removal instead (`os.registration-unreachable`). | Read the list. Remove each thing with its vendor tool when it must go. |
