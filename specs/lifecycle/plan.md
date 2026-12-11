# Plan

This file covers how Bootwright turns the desired state into steps and decides
what each step does. It describes the step model, the request and the record
of a step, the observation answers, where order comes from, the decision for
each step, what a plan shows, parallel execution, scope and `diff`.

- **Area:** `plan` (rules `PLAN-n`, codes `plan.*`)
- **Owns:** what a step is; what the request and the record of a step hold;
  the outcomes of a step; the observation answers; where the order of steps
  comes from; the decision for each step; what a plan shows; notes; parallel
  execution; the scope of an apply; `diff`. `PLAN-1`.
- **Related:** [apply](apply.md), [destroy](destroy.md),
  [safety](safety.md), [state](state.md), [input](input.md),
  [objects](../api/objects.md), [bindings](../gitops/bindings.md),
  [engine](../gitops/engine.md), [secrets](../trust/secrets.md),
  [output](../cli/output.md)

## Scope

- The order of one `apply`, failure, interrupt, timeouts and waiting for the
  Git server: [apply](apply.md).
- Removal, `undo` and `forget`: [destroy](destroy.md).
- Ownership proof, `foreign`, taking back, holds, the acceptance id and the
  classes of sensitive effects: [safety](safety.md).
- Validation of the input: [input](input.md).
- Records as a cache, operations, `status`, `logs`, `get`: [state](state.md).
- Change classes, selectors and target sets: [objects](../api/objects.md).
- `--release-rebuild`: [versions](../gitops/versions.md).
- The steps of each kind: the domain files, for example
  [machines](../base/machines.md), and [packages](../gitops/packages.md) for
  add-on steps.
- The text and JSON form of a plan, exit codes: [output](../cli/output.md).

## Model

Everything that Bootwright does in an operation is a **step**. A built-in
kind, for example `Machine`, and the `flow` of an add-on both produce steps.

| Part | Meaning |
| --- | --- |
| `observe` | A read-only look at the thing that the step creates. It gives one observation answer. |
| `act` | Creates the thing, or changes it in place, with the vendor tool. |
| `undo` | Removes the thing with the vendor tool. A step may have none. Only [destroy](destroy.md) runs it. |
| request | The inputs that decide whether a `done` step must act again. |
| needs | The steps that must be `done` before this one starts. |
| effects | What the step does to the world, each with its class ([safety](safety.md)). |

A step is named by its object and its step name, for example the install of
`OpenShiftCluster/hub-east`. A step of an add-on run is named by the add-on,
the target and the step name. For a `repeatable` add-on the binding's name is
part of the name too ([bindings](../gitops/bindings.md)).

The **record** of a step keeps what Bootwright did. It is a cache: the
observation, not the record, says what exists ([state](state.md)).

Outcomes of a step:

| Outcome | Meaning |
| --- | --- |
| `done` | The thing exists as the request asks. |
| `failed` | The vendor tool reported a failure, and nothing of that attempt still works. |
| `unknown` | Bootwright cannot tell whether the effect happened or is still going on. |
| `waiting` | The step is healthy but waits for the Git server ([apply](apply.md)). |

Observation answers:

| Answer | Meaning | What Bootwright may do |
| --- | --- | --- |
| `present` | The thing exists and its ownership proof holds. | Skip it, or change it in place. |
| `absent` | Positive proof that the thing does not exist. | Create it. |
| `partial` | The thing is this context's but incomplete. An intent record or the ownership proof shows that it is this context's. | Continue or repair. |
| `foreign` | A thing with the expected name exists, and its ownership proof does not hold. | Nothing. Report it. |
| `unknown` | No answer: unreachable, timeout, permission, ambiguous. | Nothing. Report it. |

A **plan** is the ordered steps of one operation, with the decision for each
one. Every operation computes its own plan from the records and from what it
observes. No operation continues the plan of another one.

Order comes from these sources only:

- a reference between objects: a Machine needs its provider and its networks;
  a cluster needs its Machines; a Ceph resource needs its cluster; a KubeVirt
  Machine needs the capabilities that its provider requires on the host
  cluster;
- an add-on: `requires` (a capability delivered on the same target, or with
  `onInput` on the bound object), `inputs.objects` (the bound object is
  ready), `inputs.from` (the other binding's add-on run on the same target is
  `done`), and `afterRefs`; a cluster also needs the add-on runs on its
  Machines ([bindings](../gitops/bindings.md)), and a step that needs a Ceph
  cluster or a Machine with hops needs those hops
  ([versions](../gitops/versions.md));
- GitOps wiring: the publish step of a repository needs the add-on run that
  its `GitServer` names ([git](../gitops/git.md)); a step that the engine
  applies, and every commit pushed to a published repository, need that
  publish step; a step that the engine applies also needs the engine on its
  cluster and the project of that cluster and repository
  ([engine](../gitops/engine.md)).

Some needs of the example platform:

| Step | Needs | Source |
| --- | --- | --- |
| Install of `OpenShiftCluster/hub-east` | The six KubeVirt Machines of `hub-east`. | reference |
| A KubeVirt Machine of `hub-east` | `virtualization`, `dataFoundation` and `secondaryNetworks` delivered on `ocp-east`. | `spec.kubevirt.requires` of `kubevirt-ocp-east` |
| Add-on run `data-foundation` on `hub-east` | `CephCluster/ceph-stretch` is ready. | `inputs.objects` |
| Add-on run `git-server` on `hub-east` | `cert-manager` and `data-foundation` on `hub-east`. | `requires`, `inputs.from` |
| Add-on run `load-balancer` on `ocp-east` | The engine on `ocp-east`, the publish step of `infra-basic`, and its project on `ocp-east`. | GitOps wiring |
| Install of `ocp-east` | Its three Machines. Nothing of `ocp-west`. | reference |

## Rules

### Pinned input

- **PLAN-1** Every operation MUST pin one commit of `foundation` and one
  commit of each GitOps repository, and MUST NOT use any other commit until
  it ends, except a commit that the operation itself writes on top of a
  pinned commit, holding only files that the plan computed and that were
  missing at the pinned commit ([git](../gitops/git.md)).
  Rests on DEC-70.
- **PLAN-2** Bootwright MAY read ancestors of a pinned commit only where
  [versions](../gitops/versions.md) reads the history of a release folder.
- **PLAN-3** When an operation starts, Bootwright MUST pin the head commit of
  each copy, after the sync back that the command does first, and MUST NOT
  reuse the commits of an earlier operation.
  Rests on DEC-70.
- **PLAN-4** Bootwright MUST read each Secret at the version that was current
  when the operation pinned its commits.
- **PLAN-5** Bootwright MUST compute a plan only from the pinned commits and
  the commits that this operation wrote, the pinned Secret versions, the
  packages that the pinned bindings name, the records and the observations of
  the same operation.
  Rests on DEC-70.

The operation reads a folder that it wrote at the commit that wrote it
([git](../gitops/git.md)). A commit or a Secret value that arrives while an
operation works waits for the next operation. So a command that only adds
input never conflicts with a running operation ([safety](safety.md)).

### Steps and requests

- **PLAN-6** Bootwright MUST do each effect of an operation only as the `act`
  or the `undo` of a step in the plan of that operation.
- **PLAN-7** Bootwright MUST plan, run, record and undo a step of a built-in
  kind and a step of an add-on run by the same rules.
- **PLAN-8** The request of a step MUST hold exactly the declared values that
  the step reads, the identity of the objects that it is bound to, the
  version of each Secret that it reads and, for an add-on step, the package's
  name and version.
- **PLAN-9** When only the Bootwright build changes, Bootwright MUST NOT treat
  the request of any step as changed, and MUST NOT refuse a record because
  another build wrote it.
- **PLAN-10** When an operation pins a new version of a Secret, Bootwright
  MUST treat it as a change of the field that names the Secret, with that
  field's change class.

Values that Bootwright derives, such as names and rendered files, are not
part of the request. A renewed Secret makes the steps that read it act again
where its field is `live`. Where its field is `initial`, as the pull secret
of an install, it is only a note.

### Records

- **PLAN-11** When a step acts, Bootwright MUST record its request, its
  outcome, the operation, the native ids of what it created, every value that
  locates the thing, and, for a step built from a step folder, the repository
  and the commit that it was built from.
- **PLAN-12** `observe` and `undo` MUST read the values that locate a thing
  from its record, and MUST NOT derive them again.

### Outcomes

- **PLAN-13** Bootwright MUST record a step as `done` only when the
  observation after its `act` answers `present`.
- **PLAN-14** When a step produces access material, such as an administrator
  kubeconfig, a Ceph admin keyring or generated host keys, Bootwright MUST
  store it in the keyring before it records the step as `done`
  ([secrets](../trust/secrets.md)).
- **PLAN-15** Bootwright MUST record a step as `failed` only when the vendor
  tool reported a failure and nothing of that attempt still works.
- **PLAN-16** If Bootwright cannot tell whether the effect of a step happened
  or is still going on, Bootwright MUST record the step as `unknown`.
- **PLAN-17** When a step is `failed`, `unknown`, `waiting` or blocked,
  Bootwright MUST NOT start any step that needs it, and MUST still decide and
  run every step that does not.
- **PLAN-18** When a command meets a step whose record is `unknown`, or whose
  last attempt did not end, Bootwright MUST observe that step before it
  decides anything about it.

A step that started remote work and then reached its time limit or was
interrupted is `failed` only when Bootwright proves that nothing of the
attempt still works; otherwise it is `unknown` ([apply](apply.md)). The file
of each kind states how its steps prove that nothing of an attempt still
works; [safety](safety.md) states when that proof is needed.

### Observation

- **PLAN-19** An observation MUST NOT change anything.
- **PLAN-20** An observation MUST give exactly one of the answers `present`,
  `absent`, `partial`, `foreign` and `unknown`.
- **PLAN-21** Bootwright MUST answer `partial` only when an intent record or
  the ownership proof shows that the incomplete thing is this context's.

Which thing is `foreign`, and which marked thing without a record is taken
back, is in [safety](safety.md) (`SAFETY-2`). `SAFETY-3` makes no answer
`unknown`, never `absent`. The ownership proof of each native object is in
its domain file.

### Order and parallel execution

- **PLAN-22** Bootwright MUST order two steps only by a need from the sources
  in [Model](#model).
- **PLAN-23** Bootwright MUST start a step as soon as every step that it needs
  is `done`, except that two steps that use the same BMC, disk or virtual
  media slot MUST NOT run at the same time.
- **PLAN-24** If the needs of the steps form a cycle, Bootwright MUST refuse
  the command before any change and name the steps of the cycle
  (`plan.cycle`).
- **PLAN-25** When Bootwright executes a step, it MUST observe it, act,
  observe it again and record the outcome, in this order.

There is no global install lock and no stage. So the machines, the Ceph
cluster and both bare-metal OpenShift clusters of the example build at the
same time. A hold of another command blocks one object, not the operation
([safety](safety.md)).

### Decision per step

- **PLAN-26** For each step of the plan, Bootwright MUST decide what the step
  does from its record, its observation in the same operation, and the
  comparison of its request with the recorded one, by this table:
  Rests on DEC-70.

| Record | Observation | Request | Decision |
| --- | --- | --- | --- |
| none | `absent` | | Create. |
| none | `present` (it carries this context's owner mark) | | Take it back: a `trust` effect that shows the native id ([safety](safety.md)). After the acceptance, Bootwright records it and decides it as a `done` step. |
| any | `foreign` | | Block the object (`safety.foreign`). |
| `done`, `failed`, `unknown` or `waiting` | `present` | equal | Skip. The record becomes `done`. |
| `done`, `failed`, `unknown` or `waiting` | `present` | differs | By the change class of each changed field (`PLAN-27` to `PLAN-29`). |
| `done` | `absent` | | Create again: this is a rebuild (`PLAN-31`). |
| `failed`, `unknown` or `waiting` | `absent` | | Act again, with the current request. |
| any | `partial` | equal to the recorded one | Continue. |
| any | `partial` | differs from the recorded one | Block the object (`apply.pending-object`). |
| any | `unknown` | | Do not act. Block the object (`safety.unknown-state`). |

- **PLAN-27** If a changed field of a `present` thing has the class
  `immutable`, Bootwright MUST block the object
  (`apply.immutable-field-changed`).
- **PLAN-28** When the changed fields of a `present` thing include a `live`
  field and no `immutable` field, Bootwright MUST change the thing in place.
- **PLAN-29** When an `initial` field of a `present` thing changed,
  Bootwright MUST give the note `apply.initial-field-changed` and MUST NOT
  act because of that field.
- **PLAN-30** Bootwright MUST continue a `partial` step only with the request
  that its record holds.
  Rests on DEC-70.
- **PLAN-31** When Bootwright creates a `done` step again, Bootwright MUST plan
  every step that needs it to act again after it.
- **PLAN-32** After the hand-off of its cluster and repository, Bootwright
  MUST NOT decide a `k8s` step that the engine applies by the table of
  `PLAN-26` ([engine](../gitops/engine.md)).

An `absent` answer after an attempt that did not end counts only when it also
proves that nothing of that attempt still works ([safety](safety.md)). So
half-written work never continues under a changed declaration: the operator
restores the declaration, or destroys the object first. [Apply](apply.md)
lists the `apply.*` codes and [safety](safety.md) the `safety.*` codes. A step
that the engine applies after the hand-off is planned again only when its
cluster was built again ([engine](../gitops/engine.md)).

### What a plan shows

- **PLAN-33** Before any change, Bootwright MUST show the plan: the steps that
  act, grouped by object; what each binding selects; the notes, under
  `PLAN-35` and `PLAN-36`; each blocked object with its reason; the result of
  the compatibility check; the sensitive effects and the acceptance id.
- **PLAN-34** A command with `--dry-run` MUST reach the same decisions as the
  same command without it.

An owned thing that is not declared carries the note `apply.undeclared-owned`
of [apply](apply.md); `diff` lists it every time (`PLAN-41`). The order and the
form of the text are in [output](../cli/output.md).

### Notes

- **PLAN-35** A plan MUST show a note about a difference between the desired
  state and what exists only when its cause is new (in the first plan that
  meets it, or in the first plan after a new commit touched the object or the
  file that causes it), except `apply.undeclared-owned`, which every plan
  shows for as long as the thing exists, because it names the only command
  that removes it.
- **PLAN-36** A plan MUST show a note about a condition of the operation
  itself each time the condition occurs, such as a Git server that does not
  answer, content with other bytes, or a value that the plan reads and that
  expires within 30 days ([secrets](../trust/secrets.md)).
- **PLAN-37** A note MUST NOT block or start a step.

`diff` lists every standing difference, also the ones that a plan no longer
shows as notes.

### Scope

- **PLAN-38** Where `--kind`, `--name` or `--selector` limits an apply, the
  plan MUST hold the steps of the selected objects, of the add-on runs that
  target them, and of every step that those need.
- **PLAN-39** Where a scope limits an apply, Bootwright MUST decide each step
  of the plan by the same table and the same checks as an apply without a
  scope.

A scope is resolved against the pinned commit ([cli](../cli/cli.md)). A scope
never skips a dependency or a check. A `done` step that a selected
step needs is observed and skipped like any other. A scope also narrows
`--release-rebuild` ([versions](../gitops/versions.md)). A selection that
matches nothing is refused by the command line ([cli](../cli/cli.md)).

### diff

- **PLAN-40** Without `--observe`, `diff` MUST show what the next `apply`
  would do, object by object, from the head commits of the copies and the
  records, and MUST NOT observe.
- **PLAN-41** `diff` MUST show the steps that would act, the objects that a
  changed `immutable` field would block, the changed `initial` fields, the
  folders that the next apply would add to Git, each place where a binding
  and Git differ, each owned thing that is not declared, each step that the
  next apply would observe first, and each cluster that the next apply would
  install again while its release folder names another version than its
  input file.
- **PLAN-42** `diff` MUST change nothing: it syncs no copy, holds no object
  and records nothing.
- **PLAN-43** `diff` MUST say when each copy was last synced.
- **PLAN-44** Where `--observe` is given, `diff` MUST also observe each step,
  show its answer, and show where a running version differs from the version
  that Git names.
- **PLAN-45** Where `--exit-code` is given, `diff` MUST exit with code 1 when
  it shows at least one difference, and with code 0 when it shows none.

Without `--observe`, `diff` treats each record as the truth, so it cannot see
a lost thing. A step whose record is `unknown` is shown as one that the next
apply observes first.

## Scenarios

### PLAN-S1 A commit arrives while an operation works

Proves: PLAN-1, PLAN-3, PLAN-5.

- Given an `apply` that pinned commit `7f3a2c1` of `foundation`
- When a person pushes a commit that adds a label to `ocp-west` while the
  operation still works
- Then the operation uses only `7f3a2c1`, and the binding selections do not
  change
- And the next `apply` syncs back, pins the new head and plans again

### PLAN-S2 A renewed token

Proves: PLAN-8, PLAN-10.

- Given every step of `hub-east` and of the add-on run `git-server` on it is
  `done`
- When the operator runs
  `bootwright secret generate --name git-read-token --renew` and then
  `bootwright apply`
- Then the request of each step that reads `git-read-token` differs, for
  example the `tokens` step of `git-server` on `hub-east`
- And the install of `hub-east` and every step that does not read that Secret
  keep an equal request and are skipped

### PLAN-S3 An immutable field changes

Proves: PLAN-17, PLAN-26, PLAN-27.

- Given `ocp-east` and `ocp-west` are `done`
- When a commit changes an `immutable` field under `spec.networking` of
  `ocp-east`, and the operator runs `bootwright apply`
- Then `ocp-east` is blocked with `apply.immutable-field-changed`, which names
  the `destroy` command, and no step that needs `ocp-east` acts
- And every step of `ocp-west` and of `ceph-stretch` is decided and run as
  usual, and the command ends with exit code 1

### PLAN-S4 A half-done install with a changed declaration

Proves: PLAN-26, PLAN-30.

- Given the install of Machine `ceph-dc1-03` was interrupted and observes as
  `partial`
- When a commit names another root disk for `ceph-dc1-03`, and the operator
  runs `bootwright apply`
- Then `ceph-dc1-03` is blocked with `apply.pending-object`, and nothing is
  written to either disk
- And when the commit is reverted, the next `apply` continues the install
  with the recorded request

### PLAN-S5 A lost cluster is built again

Proves: PLAN-26, PLAN-31.

- Given every step of `hub-west` is `done`, and its six KubeVirt Machines were
  deleted on `ocp-west`
- When the operator runs `bootwright apply`
- Then each Machine of `hub-west` observes as `absent` and is created again
- And the install of `hub-west`, its engine and its add-on runs are planned to
  act again after it, with no flag

### PLAN-S6 A cluster that does not answer

Proves: PLAN-17, PLAN-26.

- Given `ocp-west` is `done` and its API does not answer
- When the operator runs `bootwright apply`
- Then the steps of `ocp-west` observe as `unknown`, and `ocp-west` and the
  steps that need it are blocked with `safety.unknown-state`
- And `ocp-east`, `ceph-stretch` and `hub-east` continue, and nothing of
  `ocp-west` is created again

### PLAN-S7 A note shows once, and `diff` keeps it

Proves: PLAN-29, PLAN-35, PLAN-41.

- Given `ocp-east` is `done` with release `4.22.22`
- When a commit sets `spec.release.version` of `ocp-east` to another version,
  and the operator runs `bootwright apply` twice
- Then the first plan shows `apply.initial-field-changed` for `ocp-east`, and
  the second plan does not show it
- And `bootwright diff` lists the changed `initial` field every time

### PLAN-S8 A scoped apply

Proves: PLAN-38, PLAN-39.

- Given every object is `done`, and a commit sets the profile input of the
  binding `ceph-tuning` to `latency-performance`
- When the operator runs `bootwright apply --kind Machine -l role=ceph`
- Then the selector is resolved against the pinned commit, and the plan holds
  the seven Ceph Machines, the `ceph-tuning` add-on runs on them, and the
  steps that they need
- And only the `profile` steps act, every other step in the plan is observed
  and skipped, and no step of `ceph-stretch` or of an OpenShift cluster is in
  the plan

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `plan.cycle` | refused | PLAN-24 | Remove one need of the named cycle from `foundation`, for example an `afterRefs` entry or an input, with `bootwright context update`, and run the command again. |
