# Add-on playbooks

- **Area:** `packages` (rules `PACKAGES-n`)
- **Owns:** The `ansible` step of an add-on: what a playbook gets, the
  observer, retry, outputs, consent and undo
- **Related:** [packages](packages.md), [protocol](../core/protocol.md),
  [secrets](../trust/secrets.md), [safety](../lifecycle/safety.md)

## Model

An `ansible` step has up to three playbooks. The `act` playbook makes the
effect. The read-only `observe` playbook decides what is true, before and after
it. The optional `undo` playbook runs only at a `destroy`.

The playbook changes only what its step names. Bootwright decides when it runs,
on which hosts, with which login, and what its result means.

## Rules

### Playbooks

A playbook gets one variable, `bw`, with these members of the
[protocol](../core/protocol.md):

| Path | Holds |
| --- | --- |
| `bw.addonRun.id` | A fixed id of the add-on run: unique per context, add-on and target, and binding when the add-on is `repeatable`. |
| `bw.target.name` | The name of the target. Always given. |
| `bw.target.kubeconfig`, `bw.target.clients.<name>` | With `target.access`: the path of a kubeconfig and of each client of the cluster. |
| `bw.target.<fact>` | Each fact that `target.facts` lists. |
| `bw.inputs.<name>` | Each listed value input. |
| `bw.objects.<input>.<fact>` | The public facts of each object input in `objects` or `hosts`. |
| `bw.secrets.<input>.<part>` | The path of a private file per part of each listed Secret input. |
| `bw.gates.<name>.<file>` | The path of a private file that a gate of this step gave. |
| `bw.releases.from`, `bw.releases.to` | Only for the role `releaseHop`: the two releases that `validate` of the cluster named for this binding, with what the core verified: `image` by digest, to pull it, and `references`, each name under which the product may show it. |
| `bw.recordedOutputs.<name>` | A private read-only file for a declared output of this step and target. Absent when none was recorded. |
| `bw.outputs` | A private folder. Each declared output has its own file. The observer writes `observation` here. |

The facts are the `facts` of the [definition](../api/definitions.md) of the
kind. A `Fleet` gives `members` only to Helm steps (FLEET-9).

- **PACKAGES-13** Bootwright MUST give values to a playbook only as data that
  Ansible never templates. It gives only listed facts and inputs, and the
  credentials that the declared targets need. A host selection alone grants no
  private material and no administrator key.
- **PACKAGES-51** With `target.access`, Bootwright MUST give the playbook the
  kubeconfig and client that the cluster's access check resolved and
  verified for that step, so both reach the same cluster.
- **PACKAGES-15** Bootwright MUST give each Secret part and each produced value
  to a playbook as a file that only the account of the call can read, and that
  exists only while the step works (PROTOCOL-8). ARCHITECTURE-14 removes a
  file that an interrupted step left.
- **PACKAGES-16** Bootwright MUST build the inventory of a playbook only from
  its `hosts` entries: one group per entry, reached with the login of
  [access](../trust/access.md) and `sudo`. The keywords that PACKAGES-2
  refuses guard the authoring. They are no security boundary.
- **PACKAGES-17** Bootwright MUST run each playbook of an add-on as a call with
  the right `network`, and root on the machines of its `hosts`, by
  [PROTOCOL-12](../core/protocol.md). So a play for `localhost` runs on the
  controller without root, unless a `hosts` group holds the controller itself.
- **PACKAGES-18** Where a `hosts` entry has `memberLabel`, Bootwright MUST put
  into its group only the members of the cluster with that label, in name
  order, and at most `count` of them.

### Observation and retry

- **PACKAGES-19** Bootwright MUST run the read-only `observe` playbook on the
  recorded target before acting, after an attempt and before any retry. For
  a proposed change it first observes the last successful request with its
  recorded inputs and credentials. Once a change starts, it observes the
  pinned attempt, with the old and new identities for a
  [rotation](../trust/rotation.md). A revoked credential is unavailable
  evidence.
- **PACKAGES-63** The file `observation` MUST hold one
  [observation answer](../lifecycle/plan.md) as text. Missing, contradictory
  or unreadable evidence gives `unknown`, and an ended process alone proves
  nothing.
- **PACKAGES-72** Where the observer of a step also shows whether work of an
  interrupted attempt still runs on the target, the step MUST declare
  `provesStop: true` (SAFETY-67). Then `unknown` is its answer while that work
  runs.
- **PACKAGES-73** While a step of an add-on with the role `hostUpdate` runs on
  a Machine, Bootwright MUST NOT run another step on that Machine.
- **PACKAGES-74** Two playbook steps MUST NOT run at the same time on one
  target, or when both hold the same object through an input with `exclusive`
  (SAFETY-38). On different targets they run in parallel.
- **PACKAGES-70** An observer may write `unknown:<check>` with a fixed
  identifier, and fixed `name=value` words where the core defines them for that
  check. Bootwright MUST show only its own guidance for a known check and
  values that match the check's grammar, and drop all values when one is
  missing, extra or invalid. It never shows the file; playbook output is only
  retained output (OUTPUT-34).
- **PACKAGES-64** An observer may instead return only `credentials:<input>` to
  ask for a declared `prompt` input of that step. This asks for
  authorization; it never decides to act. Bootwright MUST resolve it under
  SECRETS-76 and SECRETS-73, repeat the observation with the login, and refuse
  a repeated, unbound or undeclared request. After
  `credentials-refused:<input>`, from an observer that had the login, the step
  blocks with `secrets.login-refused`.
- **PACKAGES-65** A `prompt` input MUST be a directly bound, operator-supplied
  `usernamePassword` or `token` for a playbook that targets its Machine alone.
  Only the requesting step gets the login, in `bw.secrets`. Bootwright never
  exports, places or generates it, or takes it from an output.
- **PACKAGES-22** On an interrupted attempt Bootwright MUST recover a `present`
  result and its required outputs without repeating the effect, and block if
  it cannot prove or recover the outputs. Only `retry: safe` permits a retry,
  of a proved absent or partial effect, with the identical request and no
  conflicting work. `retry: manual` gives `apply.pending-object` until the
  operator resolves the effect and an observation proves it. Bootwright never
  retries `foreign` or `unknown`.

### Outputs of a step

- **PACKAGES-20** If a completed action playbook lacks a declared output,
  Bootwright MUST record the step `failed` (`apply.step-failed`).
- **PACKAGES-21** Bootwright MUST keep a secret output only in the keyring, as
  a version keyed by run identity, step and output name. It verifies the parts
  against the declared Secret type before a consumer gets one. It stores
  outputs by attempt before the observation after the action, and gives a
  verification, retry or undo only the matching outputs of this step. During a
  migration it keeps the old request and its output versions until the
  transition and any authorized cleanup are complete.
- **PACKAGES-55** When the request of a `done` action step with declared
  outputs changes, Bootwright MUST plan an `update` that runs the step again
  only when all of this holds, and MUST block otherwise
  (`safety.unknown-state`):
  - the step has `retry: safe`, unchanged output declarations and an available
    recorded playbook, and is no release hop ([versions](versions.md));
  - the recorded observer proves the recorded request `present`, and the
    proposed observer, given the recorded outputs, proves the same identity
    `present`. `foreign` and `unknown` block.
- **PACKAGES-66** The plan note of such an update MUST say that the step runs
  again to refresh its outputs. The run and its verification read the outputs
  of the last verified attempt. These stay the evidence until the new ones
  are recorded and verified; only then do consumers get the new versions. A
  failed run leaves the step `partial` and safe to retry. A step that places
  the outputs waits (`prepare`) and changes its Secret in a later plan.

The [protocol](../core/protocol.md) gives the format of an output file.

### Consent and undo

- **PACKAGES-58** Where an `ansible` step declares `trust` and the effective
  value of its `inputRef` is a nonempty string or `true`, Bootwright MUST list
  each `create`, `update` or `prepare` of that step as a `trust` effect
  ([safety](../lifecycle/safety.md)). The effect names the action, target,
  binding, step, its request, the effective values of `inputRef` and `shows`,
  and the name and pinned version of each bound Secret, so a replaced Secret
  asks again. It never holds Secret values or playbook output. See DEC-147.
- **PACKAGES-67** When the `inputRef` value, a shown input or a bound Secret of
  such a step is still a pending output of another binding, Bootwright MUST
  block that step (`safety.unknown-state`) and not fail the review. An unset
  input, a read-only decision or another step adds no effect. The package
  still enforces its own preconditions.
- **PACKAGES-24** Bootwright MUST run an `undo` playbook only during `destroy`,
  with the `bw` that the step's record gives. The playbook checks ownership,
  live consumers and the approved scope again, removes only covered, unshared
  objects, verifies the result and reports what remains.
- **PACKAGES-25** Bootwright MUST list each `undo` playbook as a `data-loss`
  effect.
- **PACKAGES-56** An `ansible` step MAY name in `reverts` the package-sourced
  `k8s` step right before it. Bootwright MUST refuse the package with
  `packages.invalid` (`playbook`) when such a step has no `undo` or no
  `target.access`, and (`reference`) when `reverts` names another step, a
  `source: repository` step or an `applyBy: bootwright` step. See DEC-133.
- **PACKAGES-68** On `destroy --disposition remove`, Bootwright MUST first
  retire the reverted `k8s` step: withdraw it from the engine (DESTROY-22) or
  end its direct management, without deleting a resource and without the
  cascade of DESTROY-24. Only then it runs the `undo`, which owns those
  resources from that point. A run whose `k8s` step holds a protected
  kind (DESTROY-64), and that no step reverts, still blocks `remove`
  (`destroy.in-use`).
