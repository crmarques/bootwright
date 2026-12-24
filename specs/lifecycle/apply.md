# Apply

- **Area:** `apply` (rules `APPLY-n`, codes `apply.*`)
- **Owns:** Scope, execution, continuation, failure, interrupt, rebuild and
  report
- **Related:** [plan](plan.md), [safety](safety.md), [destroy](destroy.md),
  [compatibility](../gitops/compatibility.md),
  [handover](handover.md)

## Model

`bootwright apply` always means the same: make it as the newest commits say.
After a failure, an interrupt or a wait, the operator runs it again. What is
done stays done, and what is unfinished goes on from where it stopped.

| Command | Which input | When |
| --- | --- | --- |
| `apply` | The newest commits. It shows what changed since the unfinished work. | Always |
| `operation resume --id <id>` | The pins of that operation, nothing newer. | To finish exactly the plan that was accepted, for example in an approved time window. |
| `recovery activate --point <id>` | A recovery point. | After a loss ([recovery](recovery.md)). |

What is unfinished is a property of a step, not of an operation. So no
operation has to be closed, replaced or repaired by its id first.

| Phase | Action |
| --- | --- |
| Resolve | Select the inputs under [plan](plan.md) and [validate](input.md) them. Observe unfinished steps and verify ownership. |
| Plan | Compute each step, scope, release decisions, compatibility and sensitive effects. |
| Ask | Show the plan and ask for [consent](consent.md). A preview stops here without writes. |
| Execute | Take holds, check identities again and record the accepted plan. Run independent steps in dependency order. |
| Report | Show results and the next command for unfinished work. |

The rules of Failure, Timeouts and Interrupt hold for `destroy` and `forget`
too. After the [hand-off](../gitops/engine.md), Git owns transferred content.

## Rules

### Scope

- **PLAN-38** An apply without a scope MUST include the entire blueprint. A
  scoped apply MUST start with the selected objects and include every
  transitive prerequisite.
- **PLAN-66** Selecting a binding MUST select its runs. Bootwright MUST add the
  other runs that target the originally selected objects only with
  `--with-bindings`.
- **PLAN-67** A scoped apply MUST NOT add an optional consumer of an added
  prerequisite. It MUST include mandatory installation prerequisites,
  required capabilities, selected transfers and their authority, also when
  they reach other targets.
- **PLAN-68** An explicit `AddonBinding` selection of the managed Git service
  MUST end when the service is ready, before Git authorization and transfer.
  So the operator can enroll the management account on a blank instance
  ([Git](../gitops/git.md)).
- **PLAN-69** Selecting `GitServer` MUST configure access. A full apply
  includes the transfer. A selection of the managed Git service or of
  `GitServer` MUST NOT reopen a direct writer after transfer.
- **PLAN-39** Where a scope limits an apply, Bootwright MUST decide each step
  of the plan by the same table and the same checks as without a scope.
- **PLAN-46** Bootwright MUST keep the resolved goals, the reasons of
  inclusion and the binding selection with the operation. It tracks owner and
  native identity by target generation and step. The active writer changes
  only after a verified transfer, and a disconnected engine never authorizes a
  direct write. Bootwright checks the granted scope again when target labels
  or rights change.

A scope is resolved against the pinned commit ([cli](../cli/cli.md)). It never
skips a dependency or a check: a `done` step that a selected step needs is
observed and skipped like any other. It also narrows `--release-rebuild`
([versions](../gitops/versions.md)). The command line refuses a selection that
matches nothing.

### Preserving managed resources

- **APPLY-1** Bootwright MUST NOT retire workloads, infrastructure or add-on
  runs during `apply`. Only two replacements may remove something obsolete:
  - [Rotation](../trust/rotation.md) retires superseded access after it
    verified the consumers.
  - An approved [fleet move](../gitops/fleet.md) may withdraw verified old
    engine entries and delete their routing objects, without a cascade to
    workloads.

  A changed selector alone authorizes neither.
- **APPLY-2** When the plan finds an owned thing that the pinned `blueprint`
  commit does not declare, or an add-on run that no binding selects,
  Bootwright MUST list `apply.undeclared-owned` with the exact affected
  targets and the available [retirement choices](destroy.md), until each has a
  recorded decision.

### Completion

- **APPLY-24** After controller setup, input preparation, discovery and
  consent, Bootwright MUST run the approved plan through each requested
  readiness check in one invocation, while its prerequisites stay proved. A
  failed or changed precondition stops the affected chain and preserves
  completed work. The report names what is missing and the exact continuation.
- **APPLY-25** A local-only deployment MUST finish on verified native
  outcomes. For GitOps, the report separates an empty path that is ready for a
  first commit from delivered content. Bootwright verifies the requested
  objects and native readiness before it reports initial workloads as
  delivered. Direct packages need observation and readiness also without an
  engine.
- **PLAN-62** A completed full verification MUST keep a recovery selection
  that later scoped operations do not change. Mixed or stale evidence is never
  certified. External backups and secret recovery are checked separately
  ([recovery](recovery.md)).

### Continuing unfinished work

A step is **unfinished** when its record is `failed` or `unknown`.

- **PLAN-3** For new work, Bootwright MUST sync the published branches that
  the operation needs before it pins them, except under APPLY-19. It uses the
  recorded active route until a verified migration or recreation. A local
  blueprint without published dependencies needs no remote contact. A preview
  compares remote refs read-only and advances no local ref.
  [Recovery](recovery.md) selects a checked point with an explicit commit per
  target.
- **PLAN-5** Each `apply` and each `destroy` MUST pin current input again, also
  after a failure, an interrupt or a wait. Only `operation resume --id
  <operation>` MUST use the pins of that operation, and changes none of them.
- **APPLY-3** Bootwright MUST complete validation, observation of unfinished
  steps and planning before the first effect. When the input release of a new
  installation in scope differs from the release in Git (VERSIONS-2), the
  operator MUST make a [release choice](../gitops/versions.md) before the
  installation. A recorded choice stays valid while both releases are the ones
  for which it was made. Choosing a route never schedules an installation.
- **APPLY-4** A plan MUST continue every unfinished step in its scope, from
  whichever operation. Each command gets a new operation id. `continuedFrom`
  lists the operations whose steps it continues. An unfinished step outside
  the scope keeps its state, and Bootwright names it with a note.
- **APPLY-6** When a plan continues unfinished steps, Bootwright MUST show
  before it asks: the earlier operations, the commits that are newer than
  their pins, and for each such step "as before" or the fields that changed.
- **APPLY-7** For each unfinished step, Bootwright MUST do what this table
  says, after its last attempt has stopped (SAFETY-39):

  | Observed | Request | The plan |
  | --- | --- | --- |
  | `absent` | equal or changed | Starts it with the new request. |
  | `partial` | equal | Continues it (APPLY-28). |
  | `partial`, and its continuation starts from the beginning (`retry` of OS-70, or one that an implementation lists in `restarts`) | changed | Starts it again with the new request, with each `data-loss` effect shown again. |
  | `partial` | changed only in `live` or `initial` fields, and the step converges (APPLY-32) | Acts with the new request. |
  | `partial`, and it is a hop that the updater rejected (VERSIONS-14) | changed only in the files with the signatures of its target | Acts with the new request. |
  | `partial` | changed in another way | Blocks the object (`apply.pending-object`). The message names the changed fields and the two ways on: `operation resume --id` finishes it as it was begun, `destroy` removes it. |
  | `present` | equal or changed | Decides it like a `done` step (PLAN-26). |
  | `foreign`, `unknown` | any | Blocks the object. |

- **APPLY-32** A step **converges** when its `act` brings a partly made thing
  to any valid request, not only to the one that began it. Only these do: a
  `k8s` step that Bootwright applies, an `ansible` step whose package declares
  `converges: true`, and a step of an implementation that declares
  `converges: true`.
- **APPLY-33** A plan that continues a step MUST NOT revoke a transfer, retry
  an `unknown` effect or reuse an earlier acceptance. Each sensitive effect
  and each confirmation that is left is shown and accepted again
  ([consent](consent.md)).
- **APPLY-5** `operation resume` MUST take each step of the operation that is
  not `done`, also one that never started, unless a later operation started an
  attempt of it, found it `done` or retired it. A later decision `blocked` or
  `waiting` takes nothing over. It MUST refuse (`apply.not-resumable`) an
  operation whose pins are missing or that has no such step left. The message
  names the operations that took them over and `bootwright apply`.
- **APPLY-34** While another operation runs, a command whose scope shares an
  object with it is stopped by the holds of [safety](safety.md). Any other one
  MUST start as an independent operation. Concurrent operations publish their
  records by records publication ([state](state.md)) and never wait on each
  other.
- **APPLY-28** To continue a [flow](../core/interfaces.md#flows), Bootwright
  MUST observe the step, prove that the last attempt stopped (SAFETY-39) and
  start at the first operation that did not complete, unless a rule names
  another continuation for what was observed (OS-70, CLUSTERS-12). It passes
  the recorded outputs on. When a remaining operation needs an output that
  existed only for the ended attempt, such as a private file or a private path
  (ARCHITECTURE-6), Bootwright makes it again with the same inputs, by the
  operation that gives it. No other completed operation runs again.
- **APPLY-30** A medium that nobody may make again stayed (ARCHITECTURE-14).
  When it is gone, the implementation MUST restore the same one from a value
  that it `produces`, or the step stays blocked (`safety.unknown-state`).
- **APPLY-31** When a `done` step that installs a machine or a cluster needs an
  act again, and the thing still exists (PLAN-26, DATAFLOW-6), only the `act`
  operations of its flow MUST run, with the recorded outputs. No machine starts
  from a medium. A rebuild (APPLY-16) runs the whole flow.
- **APPLY-26** When the keyring holds a newer version of a Secret that
  `operation resume` finds pinned, Bootwright MUST keep the pinned version.
  The one exception is a Secret that is an access login (SECRETS-71) of every
  step of the plan that needs it. For it Bootwright MUST:
  1. show a `trust` effect that names the Secret, the pinned and the current
     version, the steps that present it and the operation it continues;
  2. present the current version only under `--accept`;
  3. record the rebind in the operation before the first effect.

  A later resume keeps the rebind. A rebind never changes a step's request,
  the plan or an ownership proof. A newer version after the review stops the
  resume before any effect.
- **APPLY-27** While steps are unfinished, `preflight` MUST plan as the next
  `apply` does, and list each of these steps with its operation.

A plan that has not started carries no authority. When the base of a
publication moved, the running operation blocks that step, and the next
`apply` prepares it again on the new base ([Git](../gitops/git.md)).

### Failure

- **APPLY-8** When a step of an operation fails, Bootwright MUST report
  `apply.step-failed` with the object, the step and the message of the vendor
  tool. For a flow it also names the operation.
- **APPLY-9** When an object does not start because a step that it needs is
  `failed` or `unknown`, or is decided `blocked`, Bootwright MUST report
  `apply.dependency-not-done` for that object.

A failure stops only what needs it. The command then ends with exit code 1. No
flag stops everything at the first failure.

### Timeouts

- **APPLY-10** Bootwright MUST bound every step by a time limit. An
  implementation or a package gives it, else it is 30 minutes. In a flow each
  operation has its own.
- **APPLY-11** When the time limit of a step of an operation passes, Bootwright
  MUST stop its own process for that step (PROTOCOL-5).
- **APPLY-12** When the time limit of a step of an operation passes, Bootwright
  MUST decide the step as PLAN-73 says, but record it `done` when the
  observation proves the result and the end of the attempt. The message names
  the time limit.

A proved success is complete. A proved failure is `failed` with
`apply.step-failed`. The implementation gives the proof, such as the id of a
vendor task or the state of a remote process. Nothing that needs an `unknown`
step acts, and the next command observes it first.

### Interrupt

- **APPLY-13** When the operator interrupts an operation, Bootwright MUST NOT
  start another step, or another operation of a running flow.
- **APPLY-14** When the operator interrupts an operation, Bootwright MUST tell
  every running step to stop.
- **APPLY-15** After an interrupt, Bootwright MUST record as `unknown` every
  started step whose end it cannot prove.

An interrupted command ends with exit code 130 ([output](../cli/output.md)).

### Rebuild

- **APPLY-16** For a rebuild (a `done` step observed `absent`), Bootwright MUST
  plan from current validated intent. It creates again only what is positively
  absent, and observes surviving dependencies and consumers. `unknown` never
  permits creation. A lost Git authority follows [recovery](recovery.md).
- **APPLY-17** Before a rebuild, Bootwright MUST check the complete selected
  set at [compatibility level 3](../gitops/compatibility.md), including
  retained runs, package bytes, release routes and required services. A
  failure prevents the first effect.
- **APPLY-18** On a replaced cluster, Bootwright MUST prove its new identity,
  then follow the [engine bootstrap and transfer](../gitops/engine.md) for its
  selected runs. It observes effects of external playbooks and credentials
  independently, preserves surviving ones and rebinds only through authorized
  operations of the implementation.

### Waiting for the Git server

- **APPLY-19** When the server is unreachable, Bootwright MUST NOT start work
  that needs a fresh published input, a push or a remote read, or a consumer
  of that work, and MUST decide each `waiting` with `apply.waiting-for-git`. A
  local edit to a published copy cannot authorize a new installation, upgrade
  or removal. Two commands do not wait: `forget`, and a `destroy` that selects
  the run of that same server, its cluster or a Machine of that cluster. They
  pin the last synced commits, and the plan names them with the time of that
  sync.
- **APPLY-20** During an outage, Bootwright MUST continue observations and
  already authorized independent steps with valid pins. The first publication
  of a new repository needs no previous fetch.
- **APPLY-21** When steps wait and no step is `failed`, `unknown` or blocked,
  Bootwright MUST end the command with exit code 4.
- **APPLY-22** When a Git server is lost ([Git](../gitops/git.md)), Bootwright
  MUST require a [recovery point](recovery.md) before replacement. A planned
  teardown with a successful final sync and a preserved local authority
  follows [destroy](destroy.md).

A network partition alone is no proof of loss.

### Report

- **APPLY-23** When an operation ends, Bootwright MUST report the outcome of
  every object in its plan, with the next command for each object that is not
  done ([output](../cli/output.md)).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `apply.interrupted` | failed | APPLY-13, APPLY-14, APPLY-15: the operator interrupted the operation. Exit 130 takes precedence over ordinary failure. | Run the same command again. It observes the uncertain steps first. |
| `apply.not-resumable` | refused | APPLY-5: the operation has no pins, or a later one took over every step that was left. | Run `bootwright apply`: it continues what is unfinished. `bootwright operation show --id <id>` shows the named operation. |
| `apply.immutable-field-changed` | blocked | PLAN-27: an `immutable` field of a `present` thing changed. | Restore the value in `blueprint` and run `bootwright apply`. Or run the `destroy` command that the message names, which removes the object and the data it holds, then `bootwright apply`. |
| `apply.update-unsupported` | blocked | PLAN-70: a `live` field changed and the selected implementation cannot make that change. | Restore the value in `blueprint` and run `bootwright apply`, or keep the change pending until a version of the extension adds the support that the message names. The object and its data stay as they are. |
| `apply.pending-object` | blocked | PLAN-26, PLAN-30, APPLY-7, MAINTENANCE-6: a partly made thing whose changed request the step cannot take, a moved Git base, an interrupted manual-retry effect, an unresolved disposition, an incomplete credential migration, or a pending maintenance freeze ([maintenance](maintenance.md)). | For a changed request, choose one of the two commands that the message names, or restore the fields in `blueprint` and run `bootwright apply`. For a moved Git base, run `bootwright apply` again. Resolve any other named effect or disposition first. |
| `apply.step-failed` | failed | APPLY-8; APPLY-12 with proof that nothing of the attempt still works; DATAFLOW-2; INTERFACES-4; also a setting that does not read back, a release origin that cannot be read, a push that the server refuses, a host package that the repositories cannot supply, and a failure that the vendor's installer reports. | Read the message and `bootwright logs --operation <id>`, fix the cause, and run the same command again. |
| `apply.dependency-not-done` | blocked | APPLY-9 | Handle the diagnostic of the step that the message names, then run `bootwright apply` again. |
| `apply.waiting-for-git` | waiting | APPLY-19; also a step of `destroy` that needs the Git server ([destroy](destroy.md)). | Run the same command again when the Git server answers. For confirmed loss, follow [recovery](recovery.md). |
| `apply.undeclared-owned` | note | APPLY-2; also a member that an object no longer lists and that stays on its cluster. | Review the listed targets. Choose the indicated disposition for each add-on run or the named `destroy` command for an owned object. The note never changes the exit code ([output](../cli/output.md)). |
| `apply.initial-field-changed` | note | PLAN-29: an `initial` field of a `present` thing changed. | Nothing. The new value is used when the thing is next created. For a value that Git owns, change it in Git. |
