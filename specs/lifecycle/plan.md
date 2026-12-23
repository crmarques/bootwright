# Plan

- **Area:** `plan` (rules `PLAN-n`, codes `plan.*`)
- **Owns:** Steps, needs, pins, requests, records, observations and
  decisions. The scope of a command is in [apply](apply.md#scope). What the
  operator sees of it is in [preview](preview.md).
- **Related:** [dataflow](dataflow.md), [interfaces](../core/interfaces.md),
  [input](input.md), [apply](apply.md), [destroy](destroy.md),
  [safety](safety.md)
- **Background:** `knowledge_base/controller/parallel-steps.md`

## Model

Everything that Bootwright does in an operation is a **step**. A **plan** is
the ordered steps of one operation, with the decision for each one.

| Part of a step | Meaning |
| --- | --- |
| `observe` | A read-only look at the thing that the step creates. It gives one observation answer. |
| `act` | Creates the thing, or changes it in place. It is one operation or a [flow](../core/interfaces.md#flows) of operations. |
| `undo` | Removes the thing. A step may have none. Only [destroy](destroy.md) runs it, and a rotation for a former value (SECRETS-99). |
| request | The inputs that decide whether a `done` step must act again. |
| needs | The steps that must be `done` before this one starts. |
| effects | What the step does to the world, each with its class ([safety](safety.md)). |

An object gives one step, or the steps that the operation `plan` of its
implementation returns. An object that only describes something gives none. An
add-on run gives the steps of its `flow`. A step is
named by its object and step name, or by the add-on, the target and the step
name. The one step of an object has the name of the object alone, for example
`DNSServer/names`. For a `repeatable` add-on the binding is part of the name
too ([bindings](../gitops/bindings.md)).

### Where a need comes from

| Source | The step waits for |
| --- | --- |
| A field that a [definition](../api/definitions.md) marks `x-ref`, `x-ref-entry` or `x-uses`, but not `x-order: false` | The steps of the object that the field names. A field that `into` names is the other way round: the Secret waits for the step that fills it (SECRETS-97). |
| A field with `x-capability-on`, or `requires` of an add-on (with `onInput`) | The run that delivers the capability on that target. |
| The targets of an add-on run, and the objects that its binding names in `inputs.objects` | The steps of those objects. |
| `dependsOn` of a binding | `sameTargetRefs`: the named runs on the same target. `allTargetRefs`: the named runs on all their targets. |
| An input from another step, such as `inputs.from` | The step that gives the output. |
| The [flow](../core/interfaces.md#flows) of the step | The services that its operations use, such as the `ArtifactServer` for media by URL. |
| The order inside one object or add-on `flow` | The earlier steps that it names. |
| [Release chains](../gitops/versions.md) and [GitOps wiring](../gitops/engine.md) | The earlier hop; the publication and the engine. |
| A provider that creates the Machine | Each managed Network of that provider (NETWORKS-38). |
| A disk list that has to be fresh | What the install of the cluster needs beside its Machines (MACHINES-79). |

For the generic consumers this gives:

| Consumer | Needs |
| --- | --- |
| Machine or cluster | Its provider and networks, capabilities on the cluster that hosts the provider, and a cluster's Machines with their prerequisite add-ons. |
| Disk inventory of a physical Machine | The image step of its `MachineOS`, the `ArtifactServer` of its medium, and the Machine's own inputs (MACHINES-79). |
| Object that belongs to a cluster | The cluster ready, and its applicable upgrade hops complete. |
| Publication | Verified external Git, or all prerequisites of the managed Git server across targets. Each external service needs a supplier, a reachable endpoint, a readiness proof and a recovery procedure. |
| Engine-applied step | The published commit, the engine, and the verified project and credential for this cluster and repository. |

For example, the provider `cloud` runs on cluster `west` and needs the add-on
`storage` there. So `storage` on `west` runs before each Machine on `cloud`,
and is part of the bootstrap set.

### Outcomes and answers

| Outcome | Meaning |
| --- | --- |
| `done` | The step reached its verified result, including absence for removal. |
| `failed` | The attempt failed and all its workers stopped. Partial effects may remain. |
| `unknown` | Bootwright cannot tell whether the effect happened or is still going on. |

| Observation answer | Meaning | What Bootwright may do |
| --- | --- | --- |
| `present` | The thing exists and its ownership proof holds. | Skip it, or change it in place. |
| `absent` | Positive proof that the thing does not exist. | Create it. |
| `partial` | The thing is this context's but incomplete. | Continue or repair. |
| `foreign` | A thing with the expected name exists, and its ownership proof does not hold. | Nothing. Report it. |
| `unknown` | No answer: unreachable, timeout, permission, ambiguous. | Nothing. Report it. |

## Rules

### Pinned input

PLAN-3 (choice of commits) and PLAN-5 (when pins are used again) are in
[apply](apply.md#continuing-unfinished-work).

- **PLAN-1** Before the first effect, Bootwright MUST durably pin the command,
  the resolved scope, the ordered graph and the requests, together with:

  | Pin | Detail |
  | --- | --- |
  | Repository commits | A repository that does not exist yet starts with a recorded empty base. |
  | Extensions | Name, version and SHA-256 of each one in use (EXTENSIONS-11). |
  | Packages, artifacts | Content identities. |
  | Secrets | Versions, or a generation request until the version exists. |
  | Release choice | As the operator gave it, also in the acceptance id. |

- **PLAN-2** Bootwright MUST use only those pins and the outputs that it
  records for this plan. A Git write needs the expected base and the planned
  change. Staged work uses protected temporary refs, and Bootwright compares
  the expected base before it activates or withdraws an approved entry. It
  records each resulting commit before a consumer starts
  ([Git](../gitops/git.md)).
- **PLAN-4** Bootwright MUST keep each pinned Secret version, commit, package
  and extension reachable while a step of the operation is unfinished. A
  revoked or unusable credential blocks its step. [Access
  repair](../trust/rotation.md) reads recorded authority before sync and
  authorizes no lifecycle work.
- **PLAN-47** Before it accepts pinned content, Bootwright MUST verify that
  each selected delivery route, publication and layer consumer has a
  repository pin. An explicit empty pin can describe a layer without content.
  A missing pin fails with `git.invalid` and leaves all requests unchanged.
  Repositories are resolved in name order.

### Steps

- **PLAN-6** Bootwright MUST do each effect of an operation only as the `act`
  or the `undo` of a step in the plan of that operation.
- **PLAN-79** An object MUST have a step exactly when the
  [definition](../api/definitions.md) of its kind says so (`step`). An object
  without one, such as an external service or an `EgressProfile`, gives its
  values to the steps that name it, and a step that needs it waits for what
  that object itself needs.
- **PLAN-83** A `MachineOS` with an `image` MUST have the one step
  `MachineOS/<name>/image`: it gets the image and verifies it, once for all
  Machines that use it. Only what `spec.image` names is a need of that step.
  Everything else that the `MachineOS` names is a need of each Machine that
  uses it. Another `spec.image` is `live` for this step alone: it gets the new
  image for the next install. For an installed Machine OS-5 holds.
- **PLAN-7** Bootwright MUST plan, run, record and undo a step of its own, a
  step that an extension does and a step of an add-on run by the same rules.
- **PLAN-63** Every executable step MUST follow a path that its kind and the
  selected implementation support, by an operation or a listed feature.
  Bootwright refuses any other plan before the first effect
  (`interfaces.unsupported`); a changed `live` field follows PLAN-70. The
  checks of ownership, version, dependency, consent and live evidence still
  apply.
- **PLAN-74** A step that the operation `plan` returns MUST name only steps of
  its own object as needs. The planner adds each need on another object from
  the [sources](#where-a-need-comes-from). It refuses an answer with a
  repeated or unknown step name before any change. A changed field makes only
  the steps act that name it in `reads`. One that no step names blocks the
  object (`apply.update-unsupported`), unless its class is `initial`.

[Dataflow](dataflow.md) has the rules on inputs and outputs of a step
(PLAN-75, PLAN-76, PLAN-77).

### Requests

- **PLAN-8** The request of a step MUST hold exactly the declared values that
  the step reads, the identity of the objects that it is bound to, the version
  of each Secret that it reads, resolved artifact identities and the rendered
  inputs that affect the native result. For an add-on step it also holds the
  name, version and content identity of the package. In words of the
  [protocol](../core/protocol.md):

  | Part of the call | What of it is in the request |
  | --- | --- |
  | `object` | Of the object of the step: the fields of its `spec` that the step `reads`. Without the operation `plan`: all. The object of another call of its flow counts as one of `objects`. |
  | `objects` | Of each object its identity and its facts. Also its `spec` when it has no step of its own, such as a cluster that others run (without its `extension`, which only names the product), the parts of a `MachineOS` other than `image` (PLAN-83), and each entry of it that a field with `x-ref-entry` names. |
  | `inputs` | All. A file counts by its SHA-256, a secret one by the version of its Secret, except an access login (SECRETS-71). |

  A value that the core makes for one attempt or one installation does not
  count, for example a path, a time, a lent login or an install id. Nor does
  the power state of a member, or the version of an access login: it only opens
  the door. In an `operation resume` or a removal, a newer one gets a `trust`
  effect (APPLY-26).
- **PLAN-9** A change of only the Bootwright build MUST NOT change the request
  of any step. A change of only the version of an extension MUST NOT change
  that of a step of a kind (EXTENSIONS-10). Before it continues, Bootwright
  MUST check that it can read and execute what the record holds.
- **PLAN-61** After a transfer, a consumer MUST hash the effective folder
  content and its contract separately from the reviewed commit. A change of
  only unused seed values MUST NOT trigger work. Exact commit pins stay for
  publishing, proof, retry and recovery.
- **PLAN-10** When an operation pins a new version of a Secret, Bootwright
  MUST treat it as a change of the field that names the Secret, with the
  change class of that field. An access login (SECRETS-71) is no such change.
  So a renewed Secret acts on `live` consumers, and an `initial` field gets a
  note.

### Records

- **PLAN-11** Before every effect, Bootwright MUST durably record its
  operation, attempt, request, acceptance, target identities, pinned commits,
  extension version and SHA-256, intended change and ownership evidence. If
  that record cannot be saved, nothing is called. After the call it saves the
  task ids of the vendor, native ids, the observed outcome and changes of
  ownership. An intent without an outcome is `unknown`.
- **PLAN-12** Bootwright MUST observe and undo by the recorded identities,
  including the generation of the target. It never computes a locator from a
  newer declaration. A missing record follows the
  [ownership proof](safety.md).

After a crash without a recorded task id, Bootwright observes the recorded
target and request. Uncertainty blocks a second attempt.

### Outcomes

- **PLAN-13** Bootwright MUST record a step as `done` only when the
  observation proves its requested result and ownership, or proves absence
  after removal. Required outputs are saved before the outcome.
- **PLAN-14** When a step gives access material, such as an administrator
  login or generated host keys, Bootwright MUST store it in the keyring
  before it records the step as `done` ([secrets](../trust/secrets.md)).
- **PLAN-15** Bootwright MUST record a step as `failed` only when the attempt
  failed, its effects are known and none of its workers is running.
- **PLAN-73** When an attempt fails or passes its time limit, and every process
  that it started on the controller has ended, Bootwright MUST observe the step
  at once. It MUST record the step `failed` when that observation answers
  `absent` and proves that nothing of the attempt still works (PLAN-15,
  SAFETY-39), and `unknown` otherwise, also for a stopped `partial` answer
  (DEC-141).
- **PLAN-81** A call that did not start, that got no reply to `loaded`, or that
  ended `refused` without a `prepared` record, changed nothing. Its step MUST
  become `failed` without the observation of PLAN-73 and without a confirmation,
  unless another changing operation of its flow ran since the last verified
  attempt. For the installation of an operating system, OS-73 decides.
- **PLAN-16** If Bootwright cannot tell whether the effect of a step happened
  or is still going on, it MUST record the step as `unknown`. An attempt
  **ends cleanly** only when its outcome is recorded as `done` or `failed`, or
  when its retirement record enters a terminal state ([destroy](destroy.md)).
- **PLAN-17** When a step is `failed` or `unknown`, or is decided `blocked` or
  `waiting`, Bootwright MUST NOT start any step that needs it, and MUST still
  decide and run every independently authorized step whose checks pass.
- **PLAN-18** When a command meets a step whose record is `unknown`, or whose
  last attempt did not end cleanly, Bootwright MUST observe that step before
  it decides to act on it. A step whose stop SAFETY-56 does not admit is
  decided `blocked` without an observation, unless the plan asks for its
  confirmation.

### Record states and decisions

- **PLAN-65** Bootwright MUST change the state of a step record only by the
  entries of the record state table below, and MUST decide each step of a plan
  with exactly one of the decision values below. It MUST NOT record `blocked`
  or `waiting`: each is a decision of the current plan, and the record keeps
  its state.

A step is **recorded** when its context holds a current record for it, in any
state but `none`.

| Record state | Entered by | Left by |
| --- | --- | --- |
| `none` | No current record: the step never recorded intent, or its record was retired or forgotten ([destroy](destroy.md)). | Recorded intent before the first effect (PLAN-11), which counts as `unknown` until an outcome is recorded; an accepted take back (SAFETY-11). |
| `done` | A verified result (PLAN-13); an equal `present` observation (PLAN-26). | Intent of a new attempt: an in-place change, a rebuild or a removal (PLAN-11). |
| `failed` | A known failure with no running worker (PLAN-15). | Intent of a new attempt or of a removal (PLAN-11); an equal `present` observation (PLAN-26). |
| `unknown` | Unfinished intent (PLAN-11), an uncertain effect (PLAN-16), a passed time limit (APPLY-12), an interrupt (APPLY-15). | An observation under PLAN-18 and SAFETY-39 that proves `done` or `failed`; then intent of a new attempt; `forget`. |

| Decision | Meaning |
| --- | --- |
| `create` | Run `act` to create the thing: a first creation, a rebuild, a retry or the continuation of a `partial` step. |
| `update` | Run `act` to change the thing in place (PLAN-28). |
| `record` | Record a verified result or a taken back identity without an effect. |
| `unchanged` | Skip: the verified result equals the request. |
| `prepare` | Wait in this plan for an output of a step that it needs (PLAN-75). |
| `blocked` | Do not act. The decision names its diagnostic code. |
| `waiting` | Do not act: the step needs the Git server, which does not answer (APPLY-19), or a confirmation that can only be given later (SAFETY-72). |
| `observe` | The step is observed first: in a preview without observation, or while the first use of its package is not yet accepted (TRUST-56). |
| `review` | Only in a preview without observation: its changed request is decided at execution. |

[Destroy](destroy.md) has the removal decisions (`remove`, `detach`, `retain`,
`release`, `forget`) and the record states of a removal: `retiring`, then a
terminal state.

### Observation

- **PLAN-19** An observation MUST NOT change anything.
- **PLAN-20** An observation MUST give exactly one of the answers `present`,
  `absent`, `partial`, `foreign` and `unknown`.
- **PLAN-78** An observation MUST ask about one request: before an act, the
  last recorded one or, without a record, the new one; after it, the one of
  that act. The call gets the object and the inputs of that request. Only to
  select the parts of DESTROY-5 it asks about the declared object, also in a
  `destroy`. A thing
  that exists and lacks a part of what the request asks for is `partial`, never
  `present`. So a change that was interrupted before its effect is not taken
  for done.
- **PLAN-21** Bootwright MUST answer `partial` only when an intent record or
  the ownership proof shows that the incomplete thing is this context's.

SAFETY-2 says which thing is `foreign`. SAFETY-3 makes no answer `unknown`,
never `absent`. The spec of each extension states the ownership proof of its
things and how a step proves that an attempt stopped.

### Order and parallel execution

- **PLAN-22** Bootwright MUST order two steps only by a need from these
  [sources](#where-a-need-comes-from). There is no global lock.
- **PLAN-23** Bootwright MUST start each eligible step as soon as its needs
  are done and its holds and authorization are valid. It fills a free slot
  when a step ends and does not wait for a batch. This holds for previews,
  execution, the reverse order of a removal and independent command targets.

  | Event or topic | What Bootwright does |
  | --- | --- |
  | More eligible steps than free slots | Starts the one that stands first in the plan. That order follows only from the inputs, with each step after its needs. |
  | A step fails | Withholds only its dependents. |
  | Cancellation, or a failed write of a record | Starts nothing more in the whole command, tells every running step to stop, and waits for started tasks before it releases holds. |
  | Shared resources and durable updates | Runs them one after another. |
  | [`--parallelism`](../cli/commands.md) | Changes neither the plan identity nor the acceptance. |
  | Results | Keep the order of the plan or the selection. |

- **PLAN-24** If the needs of the steps form a cycle, Bootwright MUST refuse
  the command before any change and name each step and edge of the cycle
  (`plan.cycle`).
- **PLAN-25** When Bootwright executes a step, it MUST observe, prove the
  effect safe, record intent, call the implementation, observe again and
  record the outcome, in that order.

### Decision per step

- **PLAN-26** For each step of the plan, Bootwright MUST decide what the step
  does from its record, its observation in the same operation, and the
  comparison of its request with the recorded one, by the table below. The
  table applies only to work that Bootwright owns, after it verified the
  target identity, applicable [dispositions](destroy.md) and the retry
  contract. A skip needs a verified result. An upgrade step first uses the
  [release proofs](../gitops/versions.md): a current release alone does not
  prove a completed history.

SAFETY-39 applies to every row: after an attempt that did not end cleanly, a
record decides nothing until an observation proves that the attempt stopped,
except for what SAFETY-39 allows before.

| Record | Observation | Request | Decision |
| --- | --- | --- | --- |
| none | `absent` | | Create. |
| none | marked, no record: the thing carries this context's owner mark | | Take back under SAFETY-9, SAFETY-10 and SAFETY-11: verify identity and provenance, obtain consent, record the identity, check the requested result. Without the proof, block (`safety.foreign`). A removal takes nothing back (DESTROY-3). The answer is still one of PLAN-20. |
| recorded | `absent`, and `others` is not empty | | SAFETY-82 decides. Never create beside it. |
| any | `foreign` | | Block the object (`safety.foreign`). |
| `done`, `failed` or `unknown` | `present` | equal | Skip. The record becomes `done`. |
| `done`, `failed` or `unknown` | `present` | differs | By the change class of each changed field (PLAN-27, PLAN-28, PLAN-29, PLAN-70). |
| `done` | `absent` | | Create again: a rebuild (PLAN-31, APPLY-16, APPLY-17). A lost Git authority follows APPLY-22 instead. |
| `failed` or `unknown` | `absent` | | Create with the new request, when SAFETY-39 proves that any previous attempt has stopped and the retry policy of the step permits it. |
| none | `partial` | | Preserve the effect and block until the exact request is recovered (`apply.pending-object`). |
| recorded | `partial` | equal to the recorded one | Continue at the declared safe boundary. For a flow, APPLY-28 says where. |
| `done` | `partial` | differs | By the change class of each changed field, as for `present`. When none blocks it, the act also repairs what is missing. |
| `failed` or `unknown` | `partial` | differs from the recorded one | Act with the new request or block the object, as APPLY-7 says. |
| any | `unknown` | | Do not act. Block the object (`safety.unknown-state`). |

- **PLAN-27** If a changed field of a `present` thing has the class
  `immutable`, Bootwright MUST block the object
  (`apply.immutable-field-changed`).
- **PLAN-28** When the changed fields of a `present` thing include a `live`
  field and no `immutable` field, Bootwright MUST change the thing in place,
  except under PLAN-70.
- **PLAN-70** When a `live` field of a `present` thing changed and the selected
  implementation has no operation or feature that makes that change, such as
  `join` for a new member, Bootwright MUST block the object
  (`apply.update-unsupported`) and MUST NOT change or remove it. The
  diagnostic names the missing support. The rest of the plan goes on.
- **PLAN-29** When an `initial` field of a `present` thing changed, Bootwright
  MUST give the note `apply.initial-field-changed` and MUST NOT act because of
  that field.
- **PLAN-30** Bootwright MUST continue a `partial` step whose record is
  `failed` or `unknown` with the request that its record holds, unless the
  step converges (APPLY-32) or starts from the beginning (APPLY-7). A manual
  retry policy blocks repetition (`apply.pending-object`) until the operator
  repaired the thing and fresh evidence gives a safe boundary.
- **PLAN-31** When Bootwright creates a `done` step again, it MUST plan a fresh
  observation of each dependent. It rebuilds missing dependents in order and
  updates changed references only where authorized. It preserves surviving
  effects, also when an earlier step of the chain was lost.
- **PLAN-32** After the verified transfer of an individual step, Bootwright
  MUST NOT decide a `k8s` step that the engine applies by the table of PLAN-26
  ([engine](../gitops/engine.md)).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `plan.cycle` | refused | PLAN-24 | Remove one need of the named cycle from `blueprint`, for example a `dependsOn.sameTargetRefs` entry or an input, with `bootwright git update`, and run the command again. |
