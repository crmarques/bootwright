# Apply

- **Area:** `apply` (rules `APPLY-n`, codes `apply.*`)
- **Owns:** Explicit provisioning, ordered execution, interruption, retry and rebuild
- **Related:** [plan](plan.md), [safety](safety.md), [destroy](destroy.md),
  [compatibility](../gitops/compatibility.md)

## Model

Choose the operation before fetching new work. A repeat of an unfinished
apply continues with its pins. A new apply uses current intent. An explicit
[disaster recovery](state.md) uses a recovery point.

| Phase | Action |
| --- | --- |
| Resolve | Select the inputs under [plan](plan.md) and validate them. Observe unfinished attempts and verify ownership. |
| Plan | Compute each step, scope, release decisions, compatibility and sensitive effects. |
| Ask | Show the plan and ask for [consent](safety.md). A preview stops here without writes. |
| Execute | Acquire holds, recheck identities and record the accepted plan. Run independent steps in dependency order. |
| Report | Show results and the next command for unfinished work. |

The rules of Failure, Timeouts and Interrupt hold for `destroy` and `forget`
too.

After the [hand-off](../gitops/engine.md), Git owns transferred content.

## Rules

### Preserving managed resources

- **APPLY-1** Bootwright MUST NOT retire workloads, infrastructure or
  add-on runs during `apply`. Only two replacements may remove obsolete
  access or routing. [Credential rotation](../trust/secrets.md) retires
  superseded access after verifying consumers. An approved
  [fleet move](../gitops/fleet.md) may withdraw verified old Application
  entries and delete their routing objects without cascading to workloads.
  A changed selector alone authorizes neither action.

- **APPLY-2** When the plan finds an owned thing that the pinned `blueprint`
  commit does not declare, or an add-on run that no binding selects,
  Bootwright MUST list `apply.undeclared-owned` with the exact affected
  targets and available [retirement choices](destroy.md)
  until each has a recorded decision.

Ownership, content and target checks still apply to every operation
([safety](safety.md), [Git](../gitops/git.md), [engine](../gitops/engine.md)).
Only [destroy](destroy.md) retires managed workloads and infrastructure.

### Completion

- **APPLY-24** After controller setup, input preparation, discovery and
  consent, Bootwright MUST run the approved plan through each requested
  readiness check in one invocation while its prerequisites remain proved.
  A failed or changed precondition stops the affected chain. Preserve
  completed work. Report what is missing and the exact continuation.
- **APPLY-25** A local-only deployment MUST finish on verified native
  outcomes. For GitOps distinguish an empty path ready for a first commit
  from delivered content. Verify requested objects and native readiness
  before reporting initial workloads delivered. Direct packages require
  observation and readiness even without an engine.

### Continuation and replanning

- **APPLY-3** Bootwright MUST complete validation, observation of unresolved
  attempts and planning before the first effect. An in-scope OpenShift
  release mismatch on a new installation requires an explicit [release choice](../gitops/versions.md)
  before installation. Reuse a choice only for that exact pinned
  continuation. Choosing a route never schedules an installation.
- **APPLY-4** When a started `apply` or `destroy` ends unfinished, the same
  command and scope MUST continue its recorded plan. Show the original
  operation id, the pins, any newer inputs and the work left. Recheck
  [consent](safety.md) for remaining effects. Record each invocation
  with a new id. `continuedFrom` names the operation that pinned this
  plan, including across repeated interruptions.
- **APPLY-5** Before the first effect, Bootwright MUST refuse
  (`apply.replan-required`) a request whose resolved scope overlaps the
  steps or objects of an unfinished operation and that is not its
  continuation or an explicit removal that supersedes it ([destroy](destroy.md),
  `DESTROY-55`), an ambiguous continuation, and a continuation whose pins
  are missing. A continuation is ambiguous when more than one unfinished
  operation matches the command and scope. A request whose resolved scope
  is disjoint from every unfinished operation MUST start as an independent
  operation under the holds of [safety](safety.md). Concurrent operations
  publish their records by records publication ([state](state.md)) and
  never wait on each other.
- **APPLY-6** With `operation replan --id <operation>`, Bootwright MUST compare a fresh
  plan for the same command and scope against that unfinished operation.
  Show changed inputs, dependencies, targets and effects. Recheck completed
  dependencies. Supersede the old plan only after the replacement has
  passed validation and is durably accepted. Preserve prior ownership and
  unresolved attempts across replacement. Record as `replannedFrom` the
  operation id that pinned the replaced plan, also when the given id is a
  later continuation of it. The accepted replacement's operation id becomes
  the `continuedFrom` of its later continuations. `continuedFrom` and
  `replannedFrom` hold operation ids.
- **APPLY-7** Replanning MUST NOT change a partial step's request or its
  prerequisites, retry an unknown effect, revoke a transfer, or reuse
  consent for changed sensitive effects. Block that chain until resolved
  ([plan](plan.md)). An explicit [removal](destroy.md)
  can retire incomplete work once its outcome and ownership are proved,
  and then supersedes the unfinished operation (`DESTROY-55`).
- **APPLY-26** When the keyring holds a newer version of a Secret that a
  continuation pinned, the continuation MUST keep the pinned version
  unless the Secret is an [access login](../trust/secrets.md) (SECRETS-71)
  of every step of the plan that needs it. For an access login, the
  continuation MUST show a `trust` effect that names the Secret, the
  pinned and the current version, the steps that present it and the
  operation it continues. It MUST present the current version only under
  `--accept` and MUST record the rebind in the operation before the first
  effect. A later continuation keeps the recorded rebind. A rebind never
  changes a step's request, the plan or an ownership proof, and a newer
  version after the review stops the continuation before any effect.

A changed publication base blocks that step until explicit replanning.
A plan that has not started carries no authority. Explicit retirement and
recovery keep their own evidence rules ([destroy](destroy.md), [state](state.md)).

### Failure

- **APPLY-8** When a step of an operation fails, Bootwright MUST report
  `apply.step-failed` with the object, the step and the message of the vendor
  tool.
- **APPLY-9** When an object does not start because a step that it needs is
  `failed` or `unknown`, or is decided `blocked` ([plan](plan.md)),
  Bootwright MUST report `apply.dependency-not-done` for that object.

A failure stops only what needs it. Every other branch of the plan goes on,
and the command then ends with exit code 1. No flag stops everything at the
first failure. Before retrying, Bootwright observes the target and follows the
[pinned request](plan.md) and its retry policy.

### Timeouts

- **APPLY-10** Bootwright MUST bound every step by a time limit.
- **APPLY-11** When the time limit of a step of an operation passes,
  Bootwright MUST stop its own process for that step.
- **APPLY-12** When the time limit of a step of an operation passes,
  Bootwright MUST record the step as `unknown` with `safety.unknown-state`,
  naming the time limit, unless it proves the result and termination of the attempt.

A verified success is complete. A proved failure is `failed` with
`apply.step-failed`. Each domain names the required proof, such as the provider task id,
the remote process or the installer's state. Nothing that needs an `unknown`
step acts, and the next command observes it first ([plan](plan.md)). [Packages](../gitops/packages.md)
declare their step limits. Built-in limits are internal.

### Interrupt

- **APPLY-13** When the operator interrupts an operation, Bootwright MUST NOT
  start another step.
- **APPLY-14** When the operator interrupts an operation, Bootwright MUST tell
  every running step to stop.
- **APPLY-15** After an interrupt, Bootwright MUST record as `unknown` every
  started step whose end it cannot prove.

An interrupted command ends with exit code 130 ([output](../cli/output.md)).
The next operation observes each `unknown` step before it decides it.

- **APPLY-27** While an operation is unfinished, `preflight` MUST refuse
  with `apply.pending-object` before any observation, name that operation
  with its command and start, and give as its next command
  `bootwright operation resume --context <context> --id <operation> --dry-run`,
  which observes the pinned plan without an effect.

A preflight plans from the current head, and the unfinished operation keeps
its own pins (`PLAN-1`), so its readiness would describe a plan that the
next `apply` does not run.

### Rebuild

- **APPLY-16** For a rebuild (a `done` step observed `absent`), Bootwright
  MUST plan from current validated intent. Recreate only positively absent
  resources, observing surviving dependencies and consumers. `unknown` never permits creation.
  Recovering a lost Git authority follows [disaster recovery](state.md).
- **APPLY-17** Before a rebuild, Bootwright MUST check the complete selected
  set at [compatibility level 3](../gitops/compatibility.md). Include retained
  runs, package bytes, release routes and required service dependencies.
  A failure prevents the first effect.
- **APPLY-18** On a replaced cluster, Bootwright MUST prove its new identity,
  then follow the [engine bootstrap and transfer](../gitops/engine.md)
  for its selected runs. Observe external playbook effects and credentials
  independently. Preserve surviving ones and rebind only through authorized
  provider operations.

### Waiting for the Git server

- **APPLY-19** When the server is unreachable, Bootwright MUST NOT start
  work that needs a fresh published input, a push or a remote read, or a
  consumer of that work, and MUST decide each `waiting` with
  `apply.waiting-for-git` ([plan](plan.md#states)). A local edit to a
  published copy cannot authorize a new installation, upgrade or removal.
- **APPLY-20** During an outage, Bootwright MUST continue observations and
  already authorized independent steps with valid pins. First publication
  of a new repository needs no previous fetch.
- **APPLY-21** When steps wait and no step is `failed`, `unknown` or blocked,
  Bootwright MUST end the command with exit code 4.
- **APPLY-22** When a Git server is [lost](../gitops/git.md#git-server-loss), Bootwright MUST
  require a [recovery point](state.md) before replacement.
  Planned teardown with a successful final sync and a preserved local
  authority follows [destroy](destroy.md).

A network partition alone gives no proof of loss. A diverged history follows
[Git](../gitops/git.md).

### Report

- **APPLY-23** When an operation ends, Bootwright MUST report the outcome of
  every object in its plan, with the next command for each object that is not
  done.

The outcomes and exit codes are in [output](../cli/output.md). [State](state.md) defines how an operation affects applied marks.

## Scenarios

### APPLY-S1 The first apply of the example platform

Proves: APPLY-3, APPLY-23.

- Given a new context whose `blueprint` declares `cloud-platform`, and no
  record
- When the operator runs `bootwright apply` and types the acceptance id
- Then Bootwright validates and plans everything before the first effect
- And it builds `ceph-stretch` and its six data Machines, and at the same
  time `ocp-east` and `ocp-west`
- And it applies the bootstrap set on `ocp-east` and `hub-east`
- And once `git-server` is done, it publishes the six repositories
- And the steps that the engine applies follow, then the hand-off of each
  cluster and repository
- And the command reports every object as done and ends with exit code 0

### APPLY-S2 A failure in one branch

Proves: APPLY-8, APPLY-9.

- Given an `apply` where the `data-foundation` add-on run on `hub-east` fails
  its `ready` check
- Then Bootwright reports `apply.step-failed` for that add-on run
- And `git-server` on `hub-east` is blocked with `apply.dependency-not-done`
- And completed prerequisites remain done, and independent authorized
  work on `ocp-west` can continue
- And the command ends with exit code 1
- When the operator fixes the cause and runs `bootwright apply` again
- Then the failed step is observed against its pinned request, and a
  verified completed effect is skipped

### APPLY-S3 The Git server does not answer

Proves: APPLY-19, APPLY-20, APPLY-21.

- Given a published `blueprint`, an unreachable Git server and a local
  proposal for a Ceph upgrade
- When the operator runs a fresh `bootwright apply`
- Then no upgrade starts, the plan reports `apply.waiting-for-git` and exits 4
- And a separate authorized operation may finish its pinned independent
  work, but its Git publication waits

### APPLY-S4 An interrupt during an install

Proves: APPLY-13, APPLY-14, APPLY-15.

- Given an `apply` that is installing `hub-west`
- When the operator interrupts the command
- Then Bootwright starts no other step and tells the running steps to stop
- And it records the install of `hub-west` as `unknown`, and the command ends
  with exit code 130
- When the operator runs `bootwright apply` again
- Then Bootwright observes the install first
- And if the cluster answers that its install completed, the step is
  recorded `done` and the steps that need it are planned

### APPLY-S5 An install passes its time limit

Proves: APPLY-11, APPLY-12.

- Given an `apply` whose install of `ocp-west` passes its time limit
- And the installer's state does not prove that the install stopped
- Then Bootwright stops its own process for that step
- And it records the install as `unknown` with `safety.unknown-state`, which
  names the time limit
- And no step that needs `ocp-west` starts, while `ocp-east` and
  `ceph-stretch` go on
- When the operator runs `bootwright apply` again
- Then Bootwright observes the install of `ocp-west` before it decides it

### APPLY-S6 A lost hub

Proves: APPLY-22.

- Given the observations of `hub-east` and of its six KubeVirt Machines
  answer `absent`, and their records say `done`
- And the old Git service is fenced and a verified point is available
- When the operator runs `bootwright recovery activate --point <point-id>`
- Then Bootwright plans to build the Machines, `hub-east`, its engine, and
  `data-foundation`, `cert-manager` and `git-server` on it again
- And after verifying the replacement it restores the selected repositories,
  verifies surviving engines and checks each transfer before branch tracking

### APPLY-S7 A binding is removed

Proves: APPLY-1, APPLY-2.

- Given the `fleet-policies` add-on run on `hub-east` is done
- When a commit removes the binding `fleet-policies` from `blueprint`, and
  the operator runs `bootwright apply`
- Then the plan lists the add-on run with `apply.undeclared-owned` and the
  retain, detach and remove options
- And Bootwright removes nothing, and the engine goes on applying the folder
- And when a commit also removes the `NTPServer` `time` that `apply` created,
  the same plan and `bootwright diff` list `apply.undeclared-owned` for it
  with `bootwright destroy --undeclared --kind NTPServer --name time --dry-run`
  as the next command, and the exit code stays 0

### APPLY-S8 A later commit changes an interrupted operation

Proves: APPLY-4, APPLY-5, APPLY-6, APPLY-7.

- Given an interrupted `op-41` that exported credentials but lost its result
- And a new commit changes a dependent step
- When the operator repeats `bootwright apply`
- Then Bootwright checks the existing export and shows the new commit as pending
- And a different overlapping selection is refused with `apply.replan-required`
- When the operator runs `bootwright operation replan --id op-41 --dry-run`
- Then the plan shows the changed dependency and preserves the unresolved
  export without retrying it or superseding `op-41`

### APPLY-S9 One service, then an edit

Proves: APPLY-3, APPLY-23, APPLY-24, APPLY-25.

- Given a local blueprint declaring just one managed time service on the controller
- When an approved apply succeeds and the operator repeats it
- Then the second run verifies the same unit without any writes or publication
- And changing an upstream source updates just the service

### APPLY-S10 Two disjoint applies in one context

Proves: APPLY-5.

- Given an `apply --kind OpenShiftCluster --name ocp-east` that is installing
  `ocp-east`
- When the operator runs `bootwright apply --kind CephCluster --name
  ceph-stretch` in the same context, and the resolved scopes share no step
  and no object
- Then the second apply starts as its own operation with its own id and runs
  while the first goes on
- And each publishes its records without waiting for the other
- When the operator then runs `bootwright apply --kind Machine --name
  ocp-east-01`, whose scope overlaps the unfinished install
- Then Bootwright refuses it with `apply.replan-required` before any effect

### APPLY-S11 A rebuild whose retained run fails compatibility

Proves: APPLY-16, APPLY-17.

- Given every step of `hub-west` is `done`, its six KubeVirt Machines observe
  as `absent`, and the observation of its engine answers `unknown`
- And the retained package bytes of `cert-manager` on `hub-west` fail
  [compatibility level 3](../gitops/compatibility.md)
- When the operator runs `bootwright apply`
- Then the plan holds a rebuild of the six Machines from current intent and
  no creation of the engine
- And the compatibility failure is reported before the first effect, and no
  Machine is created

### APPLY-S12 A BMC password rotated during an interrupted install

Proves: APPLY-4, APPLY-26.

- Given an interrupted `op-51` that pinned version `v1` of the
  `usernamePassword` Secret `bmc-r1` of BareMetalHost `r1-host`, with
  `Machine/r1-01` recorded `unknown`
- And the operator changed the password at the BMC and stored it with
  `bootwright secret set --name bmc-r1`, which made `v2` current and left
  `op-51` pinned to `v1`
- When the operator repeats `bootwright apply --dry-run`
- Then the plan shows a `trust` effect that rebinds `Secret/bmc-r1` from
  `v1` to `v2` for the step `Machine/r1-01`, continuing `op-51`, and an
  acceptance id
- And `bootwright apply --yes` refuses without any effect
- When the operator runs `bootwright apply --accept <id>`
- Then the operation record holds the rebind before the first effect, and
  every step reads `v2`
- And a token used by an `Entitlement` that changed in the same way keeps
  its pinned version and shows no rebind

### APPLY-S13 A preflight during an unfinished operation

Proves: APPLY-27.

- Given an `apply` with operation id `op-7c1e` whose command died, so the
  operation is unfinished
- When the operator runs `bootwright preflight --observe --context lab`
- Then Bootwright refuses with `apply.pending-object` before any
  observation, and the message names `op-7c1e`, its command and its start
- And the next command is
  `bootwright operation resume --context lab --id op-7c1e --dry-run`

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `apply.interrupted` | failed | APPLY-13, APPLY-14, APPLY-15: the operator interrupted the operation. Exit 130 takes precedence over ordinary failure. | Inspect the recorded outcomes and resume the same operation to observe uncertain steps. |
| `apply.replan-required` | refused | APPLY-5; also a removal that supersedes an unfinished operation but does not select each of its records that is not `done` (DESTROY-55). | Review the suggested dry run, which adds the named records to the removal selection with kind-qualified names (DESTROY-58). Otherwise inspect the named operation with `bootwright operation show --id <id>`. Restore missing pins and repeat the original command, or preview that command with `operation replan --id <operation> --dry-run`. |
| `apply.superseded` | refused | DESTROY-55: the named operation was closed by a `destroy` or `forget` that superseded it. | Review the superseding operation with `bootwright operation show --id <id>`. Resume that one if it is unfinished, or run a fresh `bootwright apply`. |
| `apply.immutable-field-changed` | blocked | PLAN-27: an `immutable` field of a `present` thing changed. | Restore the value in `blueprint` and run `bootwright apply`. Or run the `destroy` command that the message names, which removes the object and the data it holds, then `bootwright apply`. |
| `apply.update-unsupported` | blocked | PLAN-70: a `live` field changed on a kind whose update path this build lacks. | Restore the value in `blueprint` and run `bootwright apply`, or keep the change pending until a build adds the update support that the message names. The object and its data stay as they are. |
| `apply.pending-object` | blocked | PLAN-26, PLAN-30, MAINTENANCE-6, APPLY-27: changed partial request, moved Git base, interrupted manual-retry effect, unresolved disposition, incomplete credential migration, a pending maintenance freeze ([maintenance](maintenance.md)) or a `preflight` during an unfinished operation. | For a `preflight`, preview the unfinished operation with the `operation resume --dry-run` command that the message names. Resolve the named effect or disposition. For a moved Git base, preview `operation replan --id <operation> --dry-run`. Finish a partial request with its original command or retire it explicitly. |
| `apply.step-failed` | failed | APPLY-8; APPLY-12 with proof that nothing of the attempt still works; also a firmware setting that does not read back ([machines](../base/machines.md)), a Ceph resource whose read-back differs ([ceph-resources](../base/ceph-resources.md)), a release origin that cannot be read ([services](../base/services.md)), a push that the server refuses ([git](../gitops/git.md)), a host package that the repositories cannot supply ([controller](../base/controller.md)), and a host validation or install that the installer reports as failed ([openshift](../base/openshift.md)). | Read the message and `bootwright logs --operation <id>`, fix the cause, and run the same command again. |
| `apply.dependency-not-done` | blocked | APPLY-9 | Handle the diagnostic of the step that the message names, then run `bootwright apply` again. |
| `apply.waiting-for-git` | waiting | APPLY-19; also a step of `destroy` that needs the Git server ([destroy](destroy.md)). | Run the same command again when the Git server answers. For confirmed loss, follow [recovery](state.md). |
| `apply.undeclared-owned` | note | APPLY-2; also a member that a Ceph resource no longer lists and that stays on the cluster ([ceph-resources](../base/ceph-resources.md)). | Review the listed targets. Choose the indicated disposition for each add-on run or the named `destroy` command for an owned object. The note never changes the exit code ([output](../cli/output.md)). |
| `apply.initial-field-changed` | note | PLAN-29: an `initial` field of a `present` thing changed. | Nothing. The new value is used when the thing is next created. For a value that Git owns, change it in Git. |
