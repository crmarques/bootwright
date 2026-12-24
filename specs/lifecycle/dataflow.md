# Dataflow

- **Area:** `dataflow` (rules `DATAFLOW-n`, and older ones that moved here)
- **Owns:** Where each value of a step comes from, when it has to be there,
  how an output is kept, and what happens when a value is missing or a call
  ends early
- **Related:** [interfaces](../core/interfaces.md),
  [protocol](../core/protocol.md), [plan](plan.md), [apply](apply.md),
  [evidence](evidence.md)

## Model

A **value** goes from one **source** to the inputs that read it. Only the core
carries it: an implementation gets resolved inputs and gives typed outputs.

| Moment | What has to hold | If it does not |
| --- | --- | --- |
| Admission | Each required input has one source that fits it (DATAFLOW-1). | The command is refused. |
| Plan | Each value is known, or a step of this plan gives it (PLAN-75). | [When a value is missing](#when-a-value-is-missing). |
| Before a call | Each input fits its schema (DATAFLOW-2). | No call starts, and PLAN-81 decides the step. |
| After a call | Each output is there and fits its schema (INTERFACES-4). | The call failed. None of its outputs is passed on. |
| Later | The outputs are recorded as one set, the secret ones in the keyring (PLAN-77, PLAN-14). | The step is not `done`. |

For example, the provider `cloud` runs on the cluster `west`. The step of
`west` gives `clusterID`, which its record keeps, and `kubeconfig`, which the
keyring keeps. Until then, each Machine on `cloud` is decided `prepare`. Then
its request is complete, and it is decided again. When `west` is built again,
its old set is void, and those Machines wait for the new one.

### Where an input comes from

Each input of an [interface file](../core/interfaces.md) has one row.

| Input | Source |
| --- | --- |
| `network` | The [composed network](../infra/networks.md) of the Machine. |
| `system` | The core makes it for this install: id, owner mark, host keys, login, and who may read the report ([os](../infra/os.md)). |
| `image` | The verified file that `spec.image` of the `MachineOS` names. |
| `template` | The template that `spec.template` of the `MachineOS` names. `observe` proves its identity and revision, and `clone` gets exactly those. |
| `firmware` | `Machine.spec.hardware.firmware`. Absent: the call only reads. |
| `to`, `force` | The flow, or the command `machine power`. |
| `disks` | The [disk inventory](../infra/disks.md), with the action that the operator accepted for each disk. |
| `medium` | The output of `prepare` or `inventoryMedium`. `publish` adds its URL. For `eject` only its `id`, as the hand-off recorded it (OS-69). |
| `path`, `filesURL` | The core chooses one random folder on the artifact server for a medium and its private files, before it calls `prepare` (SERVICES-39). |
| `url`, `trustBundle` | The endpoint and the trust of that artifact server. |
| `members`, `member` | `validate` of the cluster names each member with its Machine. The core adds the network, the disks and the provider of that Machine, and after an attempt that did not end cleanly the power state of each member that this attempt, or the operator for it (`startedBy`), may have started. |
| `replacement` | The phase, the member or disk and its successor, from the [maintenance](maintenance.md) command. |
| `releases` | `validate` of the cluster names each release with the reference of its image, also both of each [hop](../gitops/versions.md) that an add-on declares for it. For a replay, `route` gives the two versions and the image of each hop. The core resolves each image to a digest and verifies it. |
| `from` | Of `route`: the release folder of the cluster at the last published commit, read by `route` without `from` (VERSIONS-31). |
| `endpoints` | `validate` of the cluster names each one with the source of its address. The core resolves the address ([CLUSTERS-3](../infra/clusters.md)). |
| `services` | Each service that the object or its profile names: the endpoint, the trust and the login for this client. For a gate: the proxy and the registries of the controller. |
| `consumers` | The declared environment: for a `DNSServer` the names and zones of SERVICES-24 and SERVICES-25, for a `Proxy` or `NTPServer` the clients of SERVICES-19, for a `Proxy` also the destinations of SERVICES-21. |
| `boundNetworks` | Each `Network` that a bound add-on brings to the cluster ([bindings](../gitops/bindings.md)). |
| `writer` | The fill of a registry (SERVICES-65). |
| `package` | The add-on of the binding that `addonBindingRef` names, with its bound inputs. |
| `repository`, `target`, `folder`, `transferred` | The [binding](../gitops/bindings.md) of the step: its repository, its cluster, its built folder and its objects. For `enroll`, `target` is the cluster of the binding that `addonBindingRef` names. For `route` and a transition of a replay, `folder` is a copy of the folder of the cluster in the selected tree: its release folder, built by the core, and beside it the declared route with the signatures. |
| `access`, `grant`, `engineGrant` | The `access` of the `GitOpsBinding`, and the output of `grant` for this cluster. |
| `delivery` | The `sync` of the step and `initialSyncPolicy` of the `GitOpsBinding` (ENGINE-29), with the generated step name. |
| `held` | The flow: `true` for the first call of a new child, before its render is compared (ENGINE-55). |
| `consumer` | The cluster whose engine reads the repository (a layer or the engine repository), with the recorded id of the grant that it replaces. |
| `engineRepository` | The repository that the `GitOpsEngine` names, with the login of the engine for it (ENGINE-57). |
| `cascade` | The accepted retirement choice (DESTROY-24). |
| `parts` | The parts of an object that an accepted `destroy --undeclared` names (DESTROY-5), or the former value of a rotation (SECRETS-99). |
| `operation`, `given`, `before` | Only for `runbook`: the operation of the flow that it describes, the inputs of that operation from their own rows, and the `spec` of the runbook that is there ([runbook](runbook.md)). |
| `folders` | Only for `runbook`: what `hosts` would hold as `folder` (STATE-116). The context has the name of the `Environment` (RUNBOOK-30). |
| `effect` | The output of `check` that the core recorded and showed. |

An input of an add-on comes from its [binding](../gitops/bindings.md): a
value, an object, a Secret, or an output of another binding.

The login of a cluster, also of one that another step of the plan installs,
reaches a call only as the fact `kubeconfig` in `objects` or in `target`, and
only with the right `cluster` (PROTOCOL-12).

### When a call ends early

One map of the rules that decide each case. The next command is the same one
again, or `operation resume` (APPLY-4). Its message gives the cause of the
failure with the code of that cause (SAFETY-63), also when the step is
`unknown`. In a flow, the first two rows hold only while no other changing
operation of it ran; else the third row does (PLAN-81).

| The call | The step | The next command |
| --- | --- | --- |
| Did not start, or got no reply to `loaded` | `failed`: nothing was changed (PLAN-81). | Decides it again (PLAN-26). |
| Ends with `refused` and gave no `prepared` | `failed`: nothing was changed (PLAN-81). A code of the class `blocked` is shown as the decision `blocked`. | Decides it again. |
| Ends in another way, or a required output is missing or wrong | Is observed at once (PLAN-73): `failed` when the thing is `absent` and nothing of the attempt works, else `unknown`. | As in the next row. |
| Passes its deadline | Is observed at once: `done` when that proves the result and the end of the attempt (APPLY-12), else as in the row above. | As in the next row. |
| Is cut off by an interrupt or the loss of the controller | `unknown` (PLAN-16, APPLY-15). | Removes the private files of the attempt that nothing needs any more (ARCHITECTURE-14), proves that it stopped (SAFETY-39, SAFETY-56), observes (PLAN-18), and decides by PLAN-26. APPLY-28 says where a flow goes on. |

## Rules

### Sources

- **DATAFLOW-1** Each required input MUST have exactly one source, and that
  source MUST give what the input takes: its type, one value or a list, secret
  or not. Bootwright checks this at admission and refuses the command
  otherwise (`input.invalid`). For an input of an add-on, BINDINGS-8,
  BINDINGS-9 and BINDINGS-12 hold.
- **INTERFACES-3** The core MUST resolve each input from its
  [source](#where-an-input-comes-from) before it calls an operation, and give
  with it the referenced objects, Secret files, clients and logins of
  PROTOCOL-15. An implementation MUST NOT look for another object, read a
  record or call another implementation.
- **DATAFLOW-2** Right before a call, the core MUST check each input against
  the schema of its operation. If one does not fit, no call starts, and PLAN-81
  decides the step (`apply.step-failed`). The message names the input, its
  source and the broken constraint, never a secret value.
- **PLAN-75** Each input of a step MUST be a declared value, a fact of a
  referenced object, a pinned item or an output of a step that it needs. While
  such an output does not exist, the decision is `prepare`. When it exists,
  Bootwright checks it (INTERFACES-4), completes the request and decides the
  step again. A completed input never adds or widens a sensitive effect that
  the operator accepted; such a step stops for new
  [consent](consent.md).
- **DATAFLOW-3** When a resolved input changes, Bootwright MUST decide each
  step that reads it again. The change has the class of the declared field
  that changed, also when that field is in another object. A changed fact, and
  an input without a field, such as `consumers`, count as `live`. For an input
  of an add-on, BINDINGS-24 to BINDINGS-26 hold.

### Outputs

- **INTERFACES-4** An output is one that the operation lists, a fact of the
  kind, or a secret value that the implementation `produces`. The core MUST
  check each one against its schema before it records it or passes it on. A
  missing, unknown or wrong output is a failure of the call
  (`apply.step-failed`): after an act, PLAN-73 decides the step, and an
  observation counts as `unknown`. `observe` gives outputs only with the
  answer `present`; with any other, none is missing. A produced value is never
  missing in `observe`: it gives one only when it can read it.
- **DATAFLOW-6** While the keyring lacks a value that a step `produces` and
  `observe` does not give it, `present` MUST count as `partial`. The next act
  then gives the value again or makes a new one, or refuses with
  `safety.unknown-state`. So that a cut loses none, an act names each value in
  `outputs` of a `prepared` record before the product depends on it, where the
  product lets the caller choose it.
- **PLAN-77** Bootwright MUST record the outputs of a step as one set, with the
  attempt and the native identity that gave them. Of an output that the act
  and the observation after it both give, the observed one counts. A consumer
  never gets a part of a set, or an output of a thing that was made again
  since.
- **DATAFLOW-5** A file that an output names, such as a boot medium, MUST lie
  in `bw.outputs`. The core compares it with its SHA-256 and size, keeps it on
  the controller as a private file of the step, and lends it read-only to each
  later call that takes it. It deletes the file as soon as a call releases it
  (`release` of a `prepared` record), at the latest when the step is `done`,
  `failed` or removed. ARCHITECTURE-14 says which files outlive an attempt
  that was cut off. A machine gets the file only from `publish`, from a `boot`
  with `mediaBy: file`, or from the operator with `startedBy: operator`.
- **PLAN-76** For a step whose `act` is a flow, Bootwright MUST record intent
  and result of each changing operation in the record of the step
  (INTERFACES-8). The result of an operation is not an outcome of the step:
  only PLAN-13 makes the step `done`, and an operation without a result makes
  it `unknown`.

### When a value is missing

- **DATAFLOW-4** When a value that a step reads is missing, Bootwright MUST do
  what this table says. It MUST NOT take an old, default or guessed value
  instead, or repeat an effect of another step to get one.

  | The value | What Bootwright does with the reader |
  | --- | --- |
  | A step of this plan gives it and has not run | Decides it `prepare` (PLAN-75). |
  | Its step is `failed`, `unknown` or blocked | Does not start it (PLAN-17). |
  | Its thing was made again | Waits for the new set (PLAN-77). |
  | It was recorded, and its record or its keyring entry is lost | Reads the value again with `observe`. If that cannot give it, DATAFLOW-6 holds for a produced value, and any other blocks the reader (`safety.unknown-state`). |
  | It existed only for an attempt that ended, such as a private file | The flow makes it again (APPLY-28). |
  | It is a Secret or a grant that is revoked or unusable | Blocks it (PLAN-4). |
  | It comes from a Git server that does not answer | Decides it `waiting` (APPLY-19). |
