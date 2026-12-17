# Plan

- **Area:** `plan` (rules `PLAN-n`, codes `plan.*`)
- **Owns:** Pinned inputs, step requests, records, observations, dependencies, selection
  and `diff`
- **Related:** [input](input.md), [safety](safety.md), [apply](apply.md),
  [destroy](destroy.md), [maintenance](maintenance.md)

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

A step **record** preserves its request, ownership and effect history.
A fresh observation establishes what exists ([state](state.md)).

Outcomes of a step:

| Outcome | Meaning |
| --- | --- |
| `done` | The step reached its verified result, including absence for removal. |
| `failed` | The attempt failed and all its workers stopped. Partial effects may remain. |
| `unknown` | Bootwright cannot tell whether the effect happened or is still going on. |

A step decided `blocked` or `waiting` does not start and gets no new outcome;
its record keeps its state (`PLAN-65`).

Observation answers:

| Answer | Meaning | What Bootwright may do |
| --- | --- | --- |
| `present` | The thing exists and its ownership proof holds. | Skip it, or change it in place. |
| `absent` | Positive proof that the thing does not exist. | Create it. |
| `partial` | The thing is this context's but incomplete. An intent record or the ownership proof shows that it is this context's. | Continue or repair. |
| `foreign` | A thing with the expected name exists, and its ownership proof does not hold. | Nothing. Report it. |
| `unknown` | No answer: unreachable, timeout, permission, ambiguous. | Nothing. Report it. |

A **plan** is the ordered steps of one operation, with the decision for each
one. Continuing an interrupted operation preserves its authorized inputs and
rechecks the remaining work. A new plan requires its own authorization.

Dependency sources are object references, [binding requirements](../gitops/bindings.md),
[upgrade chains](../gitops/versions.md) and [GitOps wiring](../gitops/engine.md).

| Consumer | Required evidence |
| --- | --- |
| Machine or cluster | Provider, network, required capabilities on the hosting cluster and the cluster's Machines with prerequisite add-ons. |
| Machine inventory | The `MachineImage` and `ArtifactServer` that serve the RAM-only inventory image and the Machine's own inputs. The installation step of an `overwrite` bare-metal Machine needs it ([MACHINES-33](../base/machines.md)). |
| Ceph resource or consumer | Core cluster ready and applicable upgrade hops complete. Prepare gateway pools, shared root once per FSID, realm and zone before activating the bound RGW, ingress and TLS. Verify the endpoint before consumers. |
| Add-on | `requires` on the target or `onInput`, declared objects, `inputs.from` and `dependsOn.sameTargetRefs` on the same target, explicit `dependsOn.allTargetRefs` for all targets. |
| Publication | Verified external Git or the complete managed Git prerequisites across targets. Each external service needs a supplier, reachable endpoint, readiness proof and recovery procedure. |
| Engine-applied step | Published revision, engine, verified project and credential for this cluster and repository. |

For example, installing `hub-east` requires its KubeVirt Machines, whose
provider needs `virtualization`, `dataFoundation` and `secondaryNetworks`
on `ocp-east`. That edge places these capabilities in the bootstrap set.

## Rules

### Pinned input

- **PLAN-1** Before the first effect, Bootwright MUST durably pin the
  command, resolved scope, ordered dependency graph, requests, package and
  artifact identities, Secret versions, release choice and repository commits.
  An uncreated repository starts with a recorded empty base. Pin a
  generation request for each new Secret until its version is available.
- **PLAN-2** Bootwright MUST use only those inputs and the outputs it
  records for this plan. A Git write requires the expected base and the
  planned change. Use protected temporary refs for staged work, then
  compare the expected base before activating or withdrawing approved
  entries. Record each resulting commit before its consumers start
  ([Git](../gitops/git.md)).
- **PLAN-3** For new work, Bootwright MUST select current intent by syncing
  the published branches required by the operation before pinning. Use the
  recorded active route until a verified migration or recreation. A local
  blueprint with no published dependencies needs no remote contact. The [outage rules](apply.md)
  govern unavailable sources. [Disaster recovery](state.md)
  selects a checked point with explicit per-target revisions. For previews
  compare remote refs read-only without advancing local refs.
- **PLAN-4** Bootwright MUST keep each pinned Secret version and each
  referenced commit and package reachable while an operation can continue.
  A revoked or unusable credential blocks its step. The isolated
  [access repair](../trust/secrets.md#rotation) reads recorded authority
  before sync and grants no authority to start lifecycle work.
- **PLAN-5** Repeating a started, unfinished operation MUST reuse its pins,
  including on failure, interruption or waiting. Observe effects and
  recheck safety before continuing. Only an [explicit replan](apply.md)
  may replace its inputs.

New commits can be fetched for comparison. They cannot silently change the
requests or authorize new work. An operation that never started an effect
has no continuation to preserve.

- **PLAN-47** Before accepting pinned content, Bootwright MUST verify
  that each selected delivery route, publication and layer consumer has
  a repository pin. An explicit empty pin can describe an unseeded layer.
  A missing pin fails with `git.invalid`. Failure leaves all step requests
  unchanged. Resolve repositories in name order for repeatable diagnostics.

### Steps and requests

- **PLAN-63** Every executable step MUST match a registered lifecycle
  contract for its kind and action. Refuse unsupported transitions before
  the first effect. The [generated matrix](../../LIFECYCLE.md) describes
  the available paths. A supported path still requires the driver, ownership,
  version, dependency, consent and live evidence checks for that operation.

- **PLAN-6** Bootwright MUST do each effect of an operation only as the `act`
  or the `undo` of a step in the plan of that operation.
- **PLAN-7** Bootwright MUST plan, run, record and undo a step of a built-in
  kind and a step of an add-on run by the same rules.
- **PLAN-8** The request of a step MUST hold exactly the declared values that
  the step reads, the identity of the objects that it is bound to, the
  version of each Secret that it reads and, for an add-on step, the package's
  name, version and content identity. Include resolved artifact identities
  and the rendered inputs that affect the native result.
- **PLAN-9** When only the Bootwright build changes, Bootwright MUST NOT treat
  the request of any step as changed, and MUST check that it can read and
  execute the recorded contract before continuing.
- **PLAN-10** When an operation pins a new version of a Secret, Bootwright
  MUST treat it as a change of the field that names the Secret, with that
  field's change class.

Ignore incidental paths and timestamps. A renewed Secret affects `live`
consumers. An `initial` field such as an install pull secret gets a note.

### Records

- **PLAN-11** Before every effect, Bootwright MUST durably record its
  operation, attempt, request, approval pin, target identities, input
  revisions, intended change and ownership evidence. After invocation, save
  provider task ids, resulting native ids, observed outcome and ownership
  changes. Failure to save the intent prevents invocation. An unfinished
  intent is `unknown`.
- **PLAN-12** Bootwright MUST observe and undo by recorded identities,
  including the target generation. Recompute no locator from a newer
  declaration. A missing record follows [ownership proof](safety.md).

A crash after a provider accepts work can leave no task id. Recover by
observing the recorded target and request. Uncertainty blocks duplication.

### Outcomes

- **PLAN-13** Bootwright MUST record a step as `done` only when the
  observation proves its requested result and ownership, or proves absence
  after removal. Persist required outputs before publishing completion.
- **PLAN-14** When a step produces access material, such as an administrator
  kubeconfig, a Ceph admin keyring or generated host keys, Bootwright MUST
  store it in the keyring before it records the step as `done`
  ([secrets](../trust/secrets.md)).
- **PLAN-15** Bootwright MUST record a step as `failed` only when the attempt
  failed, its effects are known and none of its workers is running.
- **PLAN-73** When an attempt fails and every process that it started on the
  controller has ended, Bootwright MUST observe the step at once. It MUST
  record the step `failed` when that observation answers `absent` and
  proves that nothing of the attempt still works (`PLAN-15`, `SAFETY-39`),
  and `unknown` otherwise, also for a stopped `partial` answer (DEC-141).
- **PLAN-16** If Bootwright cannot tell whether the effect of a step happened
  or is still going on, Bootwright MUST record the step as `unknown`. An
  attempt **ends cleanly** only when its outcome is recorded as `done` or
  `failed`, or when its retirement record enters a terminal state
  ([destroy](destroy.md#retirement-records)).
- **PLAN-17** When a step is `failed` or `unknown`, or is decided `blocked`
  or `waiting`, Bootwright MUST NOT start any step that needs it, and MUST
  still decide and run every independently authorized step whose checks pass.
- **PLAN-18** When a command meets a step whose record is `unknown`, or whose
  last attempt did not end cleanly, Bootwright MUST observe that step before
  it decides to act on it. A step that still lacks the stop proof of
  `SAFETY-56` is decided `blocked` without an observation.

A step that started remote work and then reached its time limit or was
interrupted remains `unknown` until its outcome and termination are proved ([apply](apply.md)). The file
of each kind states how its steps prove that nothing of an attempt still
works; [safety](safety.md) states when that proof is needed.

### States

- **PLAN-65** Bootwright MUST change the state of a step record only by the
  entries of the record state table below, and MUST decide each step of a plan
  with exactly one of the decision values below. Bootwright MUST NOT record
  `blocked` or `waiting`: each is a decision of the current plan, and the
  record keeps its state.

A step is **recorded** when its context holds a current record for it, in
any state but `none`.

| Record state | Entered by | Left by |
| --- | --- | --- |
| `none` | No current record: the step never recorded intent, or its record was retired or forgotten ([destroy](destroy.md#retirement-records)). | Recorded intent before the first effect (`PLAN-11`), which counts as `unknown` until an outcome is recorded; an accepted take-back (`SAFETY-11`). |
| `done` | A verified result (`PLAN-13`); an equal `present` observation (`PLAN-26`). | Intent of a new attempt: an in-place change, a rebuild or a removal (`PLAN-11`). |
| `failed` | A known failure with no running worker (`PLAN-15`). | Intent of a new attempt or of a removal (`PLAN-11`); an equal `present` observation (`PLAN-26`). |
| `unknown` | Unfinished intent (`PLAN-11`), an uncertain effect (`PLAN-16`), a passed time limit (`APPLY-12`), an interrupt (`APPLY-15`). | An observation under `PLAN-18` and `SAFETY-39` that proves `done` or `failed`; then intent of a new attempt; `forget`. |

A removal or detachment moves a record through `retiring` to a terminal
retirement state ([destroy](destroy.md#retirement-records)).

| Decision | Meaning |
| --- | --- |
| `create` | Run `act` to create the thing: a first creation, a rebuild, a retry or the continuation of a `partial` step. |
| `update` | Run `act` to change the thing in place (`PLAN-28`). |
| `record` | Record a verified result or a taken-back identity without an effect. |
| `unchanged` | Skip: the verified result equals the request. |
| `prepare` | Wait in this plan for an output of a step that it needs. |
| `blocked` | Do not act. The decision names its diagnostic code. |
| `waiting` | Do not act: the step needs the Git server, which does not answer (`APPLY-19`). |
| `observe`, `review` | In a preview without observation only: the step is observed first, or its changed request is decided at execution. |

Removal decisions (`remove`, `detach`, `retain`, `release`, `forget`) are in
[destroy](destroy.md#retirement-records).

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
- **PLAN-23** Bootwright MUST start eligible independent work when its
  prerequisites are done and its [holds](safety.md)
  and authorization are valid. Apply this to previews, execution, reverse
  dependencies during retirement and independent command targets. Fill
  available slots as tasks finish, without waiting for a whole batch.
  A failed step withholds its dependents. Cancellation or a failed journal
  write stops admission across the command and tells every running step to
  stop. Join started tasks before releasing holds. Serialize shared resources
  and durable updates.
  The [command limit](../cli/commands.md#parallelism) changes neither
  plan identity nor acceptance. Preserve plan or selection order in results.
- **PLAN-24** If the needs of the steps form a cycle, Bootwright MUST refuse
  the command before any change and name each step and edge of the cycle
  (`plan.cycle`).
- **PLAN-25** When Bootwright executes a step, it MUST observe, prove the
  effect safe, record intent, invoke the provider, observe again and record
  the outcome, in that order.

There is no global install lock and no stage. So the machines, the Ceph
cluster and both bare-metal OpenShift clusters of the example build at the
same time. A hold of another command blocks one object, not the operation
([safety](safety.md)).

### Decision per step

- **PLAN-26** For each step of the plan, Bootwright MUST decide what the step
  does from its record, its observation in the same operation, and the
  comparison of its request with the recorded one, under the following rules.
  The table applies only to Bootwright-owned work after verifying target
  identity, applicable [dispositions](destroy.md) and
  the retry contract. A skip requires a verified result. Upgrade steps
  use the [release transition proofs](../gitops/versions.md) before this
  table. A current release alone cannot establish completed history.

`SAFETY-39` applies to every row: a record whose last attempt did not end
cleanly decides nothing until an observation proves that the attempt stopped.

| Record | Observation | Request | Decision |
| --- | --- | --- | --- |
| none | `absent` | | Create. |
| none | marked, no record: the thing carries this context's owner mark | | Take back under `SAFETY-9`, `SAFETY-10` and `SAFETY-11`: verify identity and provenance, obtain consent, record the identity and check the requested result. Block if proof is missing. The observation still gives one of the five answers (`PLAN-20`). |
| any | `foreign` | | Block the object (`safety.foreign`). |
| `done`, `failed` or `unknown` | `present` | equal | Skip. The record becomes `done`. |
| `done`, `failed` or `unknown` | `present` | differs | By the change class of each changed field (`PLAN-27`, `PLAN-28`, `PLAN-29`, `PLAN-70`). |
| `done` | `absent` | | Create again: a rebuild (`PLAN-31`, `APPLY-16`, `APPLY-17`). A lost Git authority follows `APPLY-22` instead. |
| `failed` or `unknown` | `absent` | | Retry only when the pinned request permits it and `SAFETY-39` proves that any previous attempt has stopped. |
| none | `partial` | | Preserve the effect and block until the exact request is recovered. |
| recorded | `partial` | equal to the recorded one | Continue at the declared safe boundary. |
| recorded | `partial` | differs from the recorded one | Block the object (`apply.pending-object`). |
| any | `unknown` | | Do not act. Block the object (`safety.unknown-state`). |

- **PLAN-27** If a changed field of a `present` thing has the class
  `immutable`, Bootwright MUST block the object
  (`apply.immutable-field-changed`).
- **PLAN-28** When the changed fields of a `present` thing include a `live`
  field and no `immutable` field, Bootwright MUST change the thing in place,
  except under `PLAN-70`.
- **PLAN-70** When a `live` field of a `present` thing changed and the
  [lifecycle contract](../../LIFECYCLE.md) of its kind has no update path in
  this build, Bootwright MUST block the object (`apply.update-unsupported`)
  and MUST NOT change or remove it. The diagnostic names the missing update
  support.
- **PLAN-29** When an `initial` field of a `present` thing changed,
  Bootwright MUST give the note `apply.initial-field-changed` and MUST NOT
  act because of that field.
- **PLAN-30** Bootwright MUST continue a `partial` step only with the request
  that its record holds. A manual retry policy blocks repetition
  (`apply.pending-object`) until operator repair and fresh evidence
  establish a safe boundary.
- **PLAN-31** When Bootwright creates a `done` step again, Bootwright MUST plan
  a fresh observation of each dependent. Rebuild missing dependents in
  order and reconcile changed references only where authorized. Preserve
  surviving effects, even when an earlier step of the chain was lost.
- **PLAN-32** After the verified transfer of an individual step, Bootwright
  MUST NOT decide a `k8s` step that the engine applies by the table of
  `PLAN-26` ([engine](../gitops/engine.md)).

An `absent` answer after an attempt that did not end cleanly counts only when
it also proves that nothing of that attempt still works ([safety](safety.md)). Unresolved work retains its
original request through a replan. [Apply](apply.md)
lists the `apply.*` codes and [safety](safety.md) the `safety.*` codes. [Engine](../gitops/engine.md) governs transfer and recovery of owned resources.

### What a plan shows

- **PLAN-33** Before any change, Bootwright MUST show the plan: actions by object,
  added and lost targets per binding, notes, blocked objects with reasons,
  compatibility results and sensitive effects. Every plan that changes
  something MUST show its acceptance id ([safety](safety.md)).
  For each consumer show the effective source and override, current and
  intended writer, change class, expected action and exact field or layer
  path to edit. Show a changed creation-only route beside the active route.
  Separate ordinary prerequisites from optional targeting bindings and
  explain each cross-target dependency. Mark checks that require future
  identities or a live service.
- **PLAN-34** A command with `--dry-run` MUST reach the same decisions as the
  same command without it.
- **PLAN-71** When the request, the `immutable` part or the `initial` part of
  a step differs from its record, the plan MUST name each object whose input
  to that step changed since the commit that the record holds, with each
  changed field path and its class for that step. It compares the step's
  object, its direct prerequisites and the declarations that its request
  reads. Text shows at most five objects with three paths each and says how
  many it left out; the document lists them all. The notes
  `apply.immutable-field-changed` and `apply.initial-field-changed` name the
  field paths of their class. A Secret shows only "version changed", never a
  field or a value. When that commit can no longer be read, the plan says
  `previous input unavailable` and still decides every step.

An owned thing that is not declared carries the note `apply.undeclared-owned`
of [apply](apply.md); `diff` lists it every time (`PLAN-41`). The order and the
form of the text are in [output](../cli/output.md).

### Notes

- **PLAN-35** A plan MUST show a note about a difference between the desired
  state and what exists only when its cause is new (in the first plan that
  meets it, or in the first plan after a new commit touched the object or the
  file that causes it), except `apply.undeclared-owned`, which every plan
  shows until the operator records a disposition or removes the object.
- **PLAN-36** A plan MUST show a note about a condition of the operation
  itself each time the condition occurs, such as a Git server that does not
  answer, content with other bytes, or a value that the plan reads and that
  expires within 30 days ([secrets](../trust/secrets.md)).
- **PLAN-37** A note MUST NOT block or start a step.

`diff` lists every standing difference, also the ones that a plan no longer
shows as notes.

### Scope

- **PLAN-38** An unscoped apply MUST include the entire blueprint. A scoped
  apply MUST start with the selected objects and include every transitive
  prerequisite.
- **PLAN-66** Selecting a binding MUST select its runs. Bootwright MUST add
  the other runs that target the originally selected objects only with
  `--with-bindings`.
- **PLAN-67** A scoped apply MUST NOT add an optional consumer of an added
  prerequisite. It MUST include mandatory installation prerequisites,
  required capabilities, selected transfers and their authority even when
  they reach other targets.
- **PLAN-68** An explicit `AddonBinding` selection of the managed Git
  service MUST end at service readiness, before Git authorization and
  transfer. This lets the operator enroll the [management account](../gitops/git.md#managed-server-contract)
  on a blank instance.
- **PLAN-69** Selecting `GitServer` MUST configure access. A full apply
  includes transfer. A selection of the managed Git service or of
  `GitServer` MUST NOT reopen a direct writer after transfer.
- **PLAN-39** Where a scope limits an apply, Bootwright MUST decide each step
  of the plan by the same table and the same checks as an apply without a
  scope.

- **PLAN-46** Bootwright MUST keep the resolved goals, inclusion reasons and
  binding selection with the operation. Track owner and native identity by
  target generation and step. A transfer changes the active writer only
  after verified transfer. A disconnected engine never authorizes a direct
  write. Recheck the granted scope whenever target labels or rights change.

A scope is resolved against the applicable pinned commit ([cli](../cli/cli.md)). A scope
never skips a dependency or a check. A `done` step that a selected
step needs is observed and skipped like any other. A scope also narrows
`--release-rebuild` ([versions](../gitops/versions.md)). A selection that
matches nothing is refused by the command line ([cli](../cli/cli.md)).

### Effective changes and recovery

- **PLAN-61** After a transfer, a consumer MUST hash effective folder
  content and its contract separately from the reviewed commit. Changing
  only unused seed values MUST NOT trigger work. Keep exact commit pins
  for publishing, proof, retry and recovery.
- **PLAN-62** A completed full verification MUST retain a recovery selection
  independently of later scoped operations. Never certify mixed or stale
  receipts. Check external backups and secret recovery separately.

### diff

- **PLAN-40** Without `--observe`, `diff` MUST show what the next `apply`
  would do, object by object, from the records, pins for unfinished
  work and available head commits for new work. Show pending changes
  separately. Do not observe. An unfinished apply determines the scope
  of `diff`, including with `--observe`. Never preview an unfinished
  retirement as an apply.
- **PLAN-41** `diff` MUST show the steps that would act, the objects that a
  changed `immutable` field would block, the changed `initial` fields, the
  folders that the next apply would add to Git, each seed value that
  differs from its owning Git file including its path, targets added and
  lost by each binding, undeclared effects and their dispositions, and
  steps needing observation first. Show each in-scope cluster with differing
  Git and input releases and whether an install is planned.
- **PLAN-42** `diff` MUST change nothing: it syncs no copy, holds no object
  and records nothing.
- **PLAN-43** `diff` MUST say when each copy was last synced.
- **PLAN-44** Where `--observe` is given, `diff` MUST also observe each step,
  show its answer, and show where a running version differs from the version
  that Git names.
- **PLAN-45** Where `--exit-code` is given, `diff` MUST exit with code 1 when
  it shows at least one difference, and with code 0 when it shows none.
- **PLAN-72** Where `--output-dir <dir>` is given, `diff` MUST write, for each
  object of `PLAN-71` except a Secret, the document at the record's commit to
  `applied/<kind>/<name>.yaml` and the current one to
  `desired/<kind>/<name>.yaml`. It refuses a directory that exists and is not
  empty, creates directories readable only by the owner and files with mode
  `0600`, and writes the YAML of [YAML](../api/yaml.md).

Without `--observe`, `diff` estimates from cached evidence. A step whose record is `unknown` is shown as one that the next
apply observes first.

## Scenarios

### PLAN-S23 Independent work with a limit

Proves: PLAN-23, PLAN-25.

- Given two independent tasks, one slow, and a consumer of the faster task
- When the operator runs `apply --parallelism 2`
- Then the consumer can start while the slow task is running
- And destroy waits for the consumer before removing its provider
- And a retry with `--parallelism 1` uses the same reviewed plan

### PLAN-S1 A commit arrives while an operation works

Proves: PLAN-1, PLAN-3, PLAN-5.

- Given an `apply` that pinned commit `7f3a2c1` of `blueprint`
- When a person pushes a commit that adds a label to `ocp-west` while the
  operation still works
- Then the operation uses only `7f3a2c1`, and the binding selections do not
  change
- And the next `apply` syncs back, pins the new head and plans again

### PLAN-S2 A renewed token

Proves: PLAN-8, PLAN-10.

- Given every step of `hub-east` and of the add-on run `git-server` on it is
  `done`
- When the operator replaces the GitLab Owner credential and applies
- Then the request of the managed GitServer changes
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

Proves: PLAN-5, PLAN-11, PLAN-26, PLAN-30.

- Given an interrupted install in `op-40` and a later commit changing its disk
- When the operator repeats `bootwright apply --dry-run`
- Then the plan shows the original disk and the pending change separately
- When the operator instead tries `bootwright operation replan --id op-40`
- Then a `partial` install blocks the changed request with `apply.pending-object`
- And Bootwright writes to neither disk

### PLAN-S5 A lost cluster is built again

Proves: PLAN-26, PLAN-31.

- Given every step of `hub-west` is `done`, and its six KubeVirt Machines were
  deleted on `ocp-west`
- When the operator runs `bootwright apply`
- Then each Machine of `hub-west` observes as `absent` and is created again
- And the install of `hub-west`, its engine and its add-on runs are planned to
  run after it if absent, with fresh identity checks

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
- When a commit changes an install-only field on `ocp-east` with no
  release mismatch, and the operator runs `bootwright apply` twice
- Then the first plan shows `apply.initial-field-changed` for `ocp-east`, and
  the second plan does not show it
- And `bootwright diff` lists the changed `initial` field every time

### PLAN-S24 A changed field is named

Proves: PLAN-71, PLAN-72.

- Given `NTPServer/time` is `done` at one commit of `blueprint`
- When a later commit adds an upstream source, and the operator runs
  `bootwright diff --output-dir review`
- Then the plan names `NTPServer/time` with `spec.managed.upstreamSources`
- And `review/applied/NTPServer/time.yaml` and
  `review/desired/NTPServer/time.yaml` hold the two documents
- When the earlier commit can no longer be read
- Then the plan says `previous input unavailable` for `NTPServer/time` and
  still shows its decision

### PLAN-S8 A scoped apply

Proves: PLAN-38, PLAN-39, PLAN-66, PLAN-67.

- Given every object is `done`, and a commit sets the profile input of the
  binding `ceph-tuning` to `latency-performance`
- When the operator runs `bootwright apply --kind Machine -l role=ceph --with-bindings`
- Then the selector is resolved against the pinned commit, and the plan holds
  the seven Ceph Machines, the `ceph-tuning` add-on runs on them, and the
  steps that they need
- And only the `profile` steps act, every other step in the plan is observed
  and skipped, and no step of `ceph-stretch` or of an OpenShift cluster is in
  the plan

### PLAN-S9 Provision one cluster

Proves: PLAN-38, PLAN-39, PLAN-46, PLAN-66, PLAN-67.

- Given the full platform, select only `OpenShiftCluster/ocp-east`
- Then the plan includes its physical machines and install prerequisites
  but no `platform-apps`, publication or hub merely because of its labels
- With `--with-bindings`, show the path from `platform-apps` through its
  repository to GitLab, the hosting cluster and its required capabilities
- And an unchanged retry retains that exact selection

### PLAN-S10 A missing publication pin

Proves: PLAN-47.

Pin a publication and omit the repository of a subsequent route.
The plan fails without partially updating requests. Restoring that pin
and retrying produces the same requests as a fresh plan.

### PLAN-S11 Preview an interrupted operation

Proves: PLAN-40, PLAN-44, APPLY-5.

Interrupt a scoped apply. Refuse an apply for a conflicting selection
before contacting a driver. Both `diff` and `diff --observe` show
the original pinned scope without changing the operation record.

### PLAN-S21 A marked thing without a record

Proves: PLAN-26, PLAN-65, SAFETY-10.

- Given a restored context with no record for `hub-east-worker-03`, and
  the virtual machine `hub-east-worker-03` carries this context's owner mark
- When the operator runs `bootwright apply --dry-run`
- Then the plan shows a `trust` effect to take `hub-east-worker-03` back,
  with an acceptance id
- And when the operator runs `bootwright apply --yes`, Bootwright neither
  changes nor removes `hub-east-worker-03`, and its record stays `none`

### PLAN-S22 A live change that this build cannot make

Proves: PLAN-65, PLAN-70.

- Given `CephPool/rbd` is `done`, and its kind has no update path in this
  build
- When a commit changes a `live` field of `rbd`, and the operator runs
  `bootwright apply`
- Then `rbd` is blocked with `apply.update-unsupported`, which names the
  missing update support and no `destroy` command
- And the record of `rbd` stays `done`, and the pool and its data are
  untouched

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `plan.cycle` | refused | PLAN-24 | Remove one need of the named cycle from `blueprint`, for example a `dependsOn.sameTargetRefs` entry or an input, with `bootwright git update`, and run the command again. |
