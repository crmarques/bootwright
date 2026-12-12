# Output and diagnostics

This file governs what a Bootwright command prints and how it ends. It covers
the text output of a lifecycle command, the JSON and YAML document, the
outcome of an object, the exit codes, and the model of a diagnostic. Every
other spec file lists its own codes in this model.

- **Area:** `output` (rules `OUTPUT-n`; this file owns no codes)
- **Owns:** which stream gets what; the order of a lifecycle command's text
  output; the outcomes of an object; the fields of the document; the exit
  codes; the fields and classes of a diagnostic; escaping of outside text
- **Related:** [cli](cli.md), [commands](commands.md),
  [plan](../lifecycle/plan.md), [safety](../lifecycle/safety.md),
  [state](../lifecycle/state.md), [secrets](../trust/secrets.md)

## Scope

- The grammar, `--output`, `--color`, `--yes`, `--accept`, `--dry-run`, how a
  command asks, and `explain`: [cli](cli.md).
- What a plan holds, which notes it has, and the outcomes of a step:
  [plan](../lifecycle/plan.md).
- The acceptance id and the classes of sensitive effects:
  [safety](../lifecycle/safety.md).
- What `status`, `logs` and `get` show: [state](../lifecycle/state.md).
- What `secret show` writes: [secrets](../trust/secrets.md).
- The `result` of each other command: the file that owns the command, named
  in [commands](commands.md).
- Each diagnostic code, with its class and next step: the diagnostics table
  of the file whose area starts the code.

## Model

A command prints in one of two modes:

| Mode | Selected by | Standard output | Standard error |
| --- | --- | --- | --- |
| text | `-o text` (the default) | The plan, progress, result and next command. | Diagnostics and the question. |
| document | `-o json` or `-o yaml` | Exactly one document. | Nothing. |

Both modes carry the same facts. Text is for a person; the document is for a
program.

A **lifecycle command** is `apply`, `destroy` or `forget`. One execution of it
is an operation, with an id such as `op-41`. Its text output has these parts,
in this order:

| Part | Holds |
| --- | --- |
| Plan | The steps by object, what each binding selects, the notes, the blocked objects, the result of the compatibility check, and the sensitive effects, each with its class ([plan](../lifecycle/plan.md)). |
| Acceptance id | Only when the plan has sensitive effects. |
| Question | Only when the command asks. |
| Progress | The events of the steps, while they happen. |
| Result | One line per object, with its outcome. |
| Next | The command to run next, or `none`. |

An **outcome** says how an object ended in a result:

| Outcome | Meaning |
| --- | --- |
| `done` | Every step of the object is done, and at least one acted. |
| `unchanged` | No step of the object needed to act. |
| `failed` | A step of the object failed. |
| `blocked` | The object did not start: something it needs is not done, or a check stopped it. |
| `waiting` | The object is healthy and waits for an outside condition, such as the Git server. |
| `unknown` | Bootwright cannot tell whether an effect happened. The next command observes it first. |

A step has the outcomes `done`, `failed`, `waiting` and `unknown`, with the
same meaning. [plan](../lifecycle/plan.md) defines them.

A **diagnostic** is one thing that the operator must know. Its code is
`<area>.<situation>`: the area of the spec file that owns the rule, a dot, and
lower-case words with hyphens. So `engine.not-bound` is in
`gitops/engine.md`. The owning file lists the code in its diagnostics table,
and `bootwright explain --code <code>` prints that row ([cli](cli.md)).

Standard output of an `apply` that waits for the Git server:

```text
Plan  context cloud-platform  blueprint 7f3a2c1  infra-basic 1c9e0aa
  OpenShiftCluster/hub-west
    gitops-engine/operator         create
    gitops-engine/instance         create
    data-foundation/operator       create (Application file in infra-basic)
  OpenShiftCluster/ocp-east
    load-balancer/pool             create (Application file in infra-basic)
Progress
  OpenShiftCluster/hub-west  gitops-engine/operator  done
  OpenShiftCluster/hub-west  gitops-engine/instance  done
Result
  OpenShiftCluster/hub-west  waiting
  OpenShiftCluster/ocp-east  waiting
Next
  bootwright apply --context cloud-platform
```

Standard error of the same command:

```text
Apply changes to OpenShiftCluster/hub-west, OpenShiftCluster/ocp-east in context cloud-platform? [yes/no] yes
waiting apply.waiting-for-git  GitServer/gitlab
  Steps of 2 objects wait for the Git server at https://git.example.test.
  next: bootwright apply --context cloud-platform
```

## Rules

### Streams and modes

- **OUTPUT-1** In text mode, Bootwright MUST write the plan, the progress, the
  result and the next command to standard output, and diagnostics to standard
  error.
- **OUTPUT-2** In document mode, Bootwright MUST write exactly one document to
  standard output and MUST NOT write anything else to either stream.
- **OUTPUT-3** Bootwright MUST carry the same results, outcomes and
  diagnostics in document mode as in text mode.
- **OUTPUT-4** Bootwright MUST show progress only in text mode, only for
  events that it observed, and with no guessed percentage or end time.
- **OUTPUT-5** Where Bootwright uses color, it MUST also write each outcome
  and each class as a word.

### Text output of a lifecycle command

- **OUTPUT-6** Bootwright MUST print the parts of a lifecycle command in the
  order of the table in [Model](#model), leaving out each part that is empty.
- **OUTPUT-7** When a command runs with `--dry-run`, Bootwright MUST say that
  nothing changed and MUST NOT print progress or a result.
- **OUTPUT-8** When a command is refused, Bootwright MUST print only its
  diagnostics: no plan, no progress and no result.
- **OUTPUT-9** When an operation ends, Bootwright MUST print one result line
  for each object of the plan, with its outcome.
- **OUTPUT-10** Bootwright MUST end the output of a lifecycle command with the
  next command, or with `none` when every object is `done` or `unchanged`.

The plan part shows each sensitive effect as
[safety](../lifecycle/safety.md) states it. Which notes a plan shows, and
when, is in [plan](../lifecycle/plan.md).

### Outcomes

- **OUTPUT-11** When the steps of one object end with different outcomes,
  Bootwright MUST report for the object the first outcome that applies, in
  this order: `unknown`, `failed`, `blocked`, `waiting`, `done`,
  `unchanged`.

An `unknown` comes first because nothing may act on the object until it is
observed.

### The document

For `-o yaml`, use the [shared YAML layout](../api/yaml.md).
The document has these fields, in this order:

| Field | Type | When | Meaning |
| --- | --- | --- | --- |
| `schemaVersion` | string | always | `v1alpha1`. |
| `command` | string | always | The command path, for example `apply` or `git repo sync`. |
| `ok` | boolean | always | `true` only when `exitCode` is 0. |
| `exitCode` | integer | always | The exit code of the process. |
| `operation.id` | string | for an operation | The id of the operation. |
| `operation.commits` | map of string to string | for an operation | The pinned commit of `blueprint` and of each GitOps repository, by repository name. |
| `operation.continuedFrom` | string | on continuation | ID of the operation that pinned the plan. |
| `operation.targetCommits[]` | list | when a recovery point spans commits | Overrides by target and step, each with `kind`, `name`, `step`, `repository` and `commit`. |
| `operation.replannedFrom` | string | on an explicit replan | Previous operation ID. |
| `operation.recoveryPoint` | string | during disaster recovery | Selected point ID. |
| `operation.acceptanceId` | string | when the plan has sensitive effects | The acceptance id of the plan. |
| `result` | object or null | always | The command's own data. `null` when the command was refused. |
| `diagnostics` | list | always | The diagnostics, with the fields of [Diagnostic fields](#diagnostic-fields). Empty when there are none. |

For `status`, `result.desired` lists repository heads, `result.applied`
lists target commits and observed child revisions, and `result.recoverable`
reports the recovery point, evidence times and outstanding changes defined
by [state](../lifecycle/state.md). Missing evidence is explicitly unknown.
Order entries by repository and target. Never include key material.

For `apply` and `destroy` the result contains the following fields.

| Field | Type | When | Meaning |
| --- | --- | --- | --- |
| `result.plan` | object | when the plan is shown | The plan, with the content that [plan](../lifecycle/plan.md) states. |
| `result.plan.objects[]` | list | always | One entry per object of the plan, with its `kind`, `name` and `steps`. |
| `result.plan.objects[].steps[]` | list | always | Each step that acts, with its `name` and its `decision` ([plan](../lifecycle/plan.md)). |
| `result.plan.sensitiveEffects[]` | list | when the plan has any | The `class`, object `kind` and `name`, and `nativeId` when known. A change of source includes `previousIdentity`, `proposedIdentity` and affected `consumers`. |
| `result.objects` | list | when the operation ends | One entry per object of the plan. |
| `result.objects[].kind` | string | always | The kind of the object. |
| `result.objects[].name` | string | always | The name of the object. |
| `result.objects[].outcome` | string | always | One of the outcomes in [Model](#model). |

```yaml
schemaVersion: v1alpha1
command: apply
ok: false
exitCode: 4

operation:
  id: op-41

  commits:
    blueprint: 7f3a2c1
    infra-basic: 1c9e0aa

result:
  # result.plan is left out of this example
  objects:
    - kind: OpenShiftCluster
      name: hub-west
      outcome: waiting

    - kind: OpenShiftCluster
      name: ocp-east
      outcome: waiting

diagnostics:
  - code: apply.waiting-for-git
    class: waiting
    message: Steps of 2 objects wait for the Git server at https://git.example.test.

    object:
      kind: GitServer
      name: gitlab

    next:
      - bootwright apply --context cloud-platform
```

- **OUTPUT-12** Bootwright MUST exit with the value of `exitCode`.

If a refusal occurs after an operation has been recorded, keep its ID and
any available pins in `operation`. The `result` is `null`.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Done, a command with `--dry-run`, or nothing to do. |
| 1 | Not all done: a step failed, an object is blocked, an outcome is `unknown`, or Bootwright hit a defect. Also: a check command found something (`diff --exit-code`, `git repo check`, `catalog verify`). |
| 2 | Usage error. |
| 3 | Refused before any change. |
| 4 | Healthy, but something waits for an outside condition. Run the same command later. |
| 130 | Interrupted. |
| other | `machine rsh`, `machine exec`, `cluster rsh`, `cluster exec`, `cluster oc` and `cluster kubectl`: these six commands return the remote status. Every usage error or refusal by Bootwright of these commands exits with 255. |

- **OUTPUT-13** When a command ends with several reasons for an exit code,
  Bootwright MUST use the first that applies, in this order: 2, 3, 130, 1, 4,
  0.
- **OUTPUT-14** Bootwright MUST NOT let a `note` change the exit code.
- **OUTPUT-15** Bootwright MUST end each command with the exit code that
  [Exit codes](#exit-codes) gives for the way the command ended.
- **OUTPUT-16** If an operation ends with an `unknown` outcome, Bootwright
  MUST name the same command as the next command.
- **OUTPUT-17** When an interrupt stops an operation, Bootwright MUST print
  the result per object and the next command before it exits with 130.

The same command observes an `unknown` outcome first when it runs again
([plan](../lifecycle/plan.md)). So 1 and 4 together give 1: a script retries
a 4 later, but a person must look at a 1.

### Diagnostic fields

| Field | Type | When | Meaning |
| --- | --- | --- | --- |
| `code` | string | always | The stable identifier: `<area>.<situation>`. |
| `class` | string | always | One of the classes below. |
| `message` | string | always | One plain sentence: what is wrong. |
| `object` | object | when known | `{kind, name}` of the object. For an add-on run also `binding` and `step`; `kind` and `name` then name the target. |
| `source` | object | for input | `{repository, commit, file, line, field}`. |
| `details` | object | optional | Typed facts, for example both versions of a release. |
| `details.alternatives` | list of strings | when a choice is required | Mutually exclusive commands, such as the two release rebuild choices. Never run these in sequence. |
| `next` | list of strings | required for every class but `note` | Safe next commands in order. Where a choice is required, give an inspection command here. |

### Classes

| Class | Meaning | Exit code |
| --- | --- | --- |
| `usage` | The command line is wrong. | 2 |
| `refused` | The whole command stops before any change: the input, the selection or the consent is not valid. | 3 |
| `blocked` | The affected scope cannot start. Independent work outside that scope can continue. | 1 |
| `failed` | A step failed after the operation began. | 1 |
| `waiting` | Healthy; work waits for an outside condition. | 4 |
| `note` | Information only. | none |
| `defect` | A bug in Bootwright. | 1 |

### Diagnostics

- **OUTPUT-18** Bootwright MUST give every diagnostic a `code`, a `class` and
  a `message`.
- **OUTPUT-19** Bootwright MUST give every diagnostic except a `note` a
  `next` with at least one exact command.
- **OUTPUT-20** Bootwright MUST NOT name in `next` a command that skips a
  safety check.
- **OUTPUT-21** When a command in `next` belongs to a context, Bootwright
  MUST write it with `--context <name>`.
- **OUTPUT-22** Bootwright MUST raise each code with the one class that its
  owning file states.
- **OUTPUT-23** Bootwright MUST put the product, the host and the vendor
  tool's message into `message` or `details`, never into the code.
- **OUTPUT-24** When a diagnostic is about an input file, Bootwright MUST
  fill `source` with the repository, the commit, the file, the line and the
  field.
- **OUTPUT-25** Bootwright MUST order diagnostics about input by repository,
  file and line, and diagnostics of an operation in plan order.

A code names a situation that the operator handles in its own way. A new
detail of one product or one host is a new message, not a new code.

### Outside text and secrets

- **OUTPUT-26** Before it prints text that comes from outside Bootwright,
  Bootwright MUST escape it once: backslash as `\\`, newline as `\n`,
  carriage return as `\r`, tab as `\t`, another control character as
  `\uNNNN`, and an invalid UTF-8 byte as `\xNN`.
- **OUTPUT-27** When `secret show` writes a value in text mode, Bootwright
  MUST write its exact bytes, without the escaping of OUTPUT-26.

Outside text includes the output of a vendor tool, names and values from Git,
and facts read from a host. Escaping keeps such text from moving the cursor
or faking a line of Bootwright's own output. `secret show` is the only command
that prints a secret value (`SECRETS-1`).

## Scenarios

### OUTPUT-S1 An apply that finishes

Proves: OUTPUT-1, OUTPUT-6, OUTPUT-9, OUTPUT-10.

- Given a context `cloud-platform` where the binding `cluster-release` is new
  for all four clusters
- When the operator runs `bootwright apply` and answers the question
- Then standard output shows the plan, the progress and one result line per
  cluster, each `done`
- And the question appears on standard error, between the plan and the
  progress
- And the last part is `Next` with `none`, and the exit code is 0

### OUTPUT-S2 The Git server does not answer

Proves: OUTPUT-2, OUTPUT-3, OUTPUT-12, OUTPUT-21.

- Given a Git server `gitlab` that does not answer
- When the operator runs `bootwright apply --yes -o json`
- Then standard output holds one document with `ok: false` and `exitCode: 4`
- And the objects whose steps need the server have the outcome `waiting`
- And the only command in `next` for `apply.waiting-for-git` is
  `bootwright apply --context cloud-platform`
- And standard error is empty, and the process exits with 4

### OUTPUT-S3 A refused input file

Proves: OUTPUT-8, OUTPUT-18, OUTPUT-24.

- Given an input file `addon-bindings/load-balancer.yaml` in commit `7f3a2c1`
  with an unknown field on line 14
- When the operator runs `bootwright apply`
- Then Bootwright prints no plan, no progress and no result
- And standard error shows `input.invalid` with the repository `blueprint`,
  the commit, the file, the line and the field
- And the exit code is 3

### OUTPUT-S4 A failed step beside waiting steps

Proves: OUTPUT-11, OUTPUT-13, OUTPUT-19.

- Given an apply where the step `instance` of the add-on run `virtualization`
  on `ocp-east` fails, and the steps of `load-balancer` on `ocp-east` wait
  for the Git server
- When the operation ends
- Then `ocp-east` has the outcome `failed`
- And the diagnostic `apply.step-failed` names `OpenShiftCluster/ocp-east`,
  the binding `virtualization` and the step `instance`, with a `next`
- And the exit code is 1, not 4

### OUTPUT-S5 A step with an unknown outcome

Proves: OUTPUT-15, OUTPUT-16, OUTPUT-21.

- Given an apply where the install of `ocp-west` passes its time limit while
  the installer may still work
- When the operation ends
- Then `ocp-west` has the outcome `unknown`, with the diagnostic
  `safety.unknown-state`
- And the next command is `bootwright apply --context cloud-platform`
- And the exit code is 1

### OUTPUT-S6 A destroy with `--dry-run` and a sensitive effect

Proves: OUTPUT-7.

- Given the pool `rbd` of `ceph-stretch`
- When the operator runs
  `bootwright destroy --kind CephPool --name rbd --dry-run`
- Then the plan marks the removal as `data-loss`, with the pool and the FSID
  of `ceph-stretch`
- And the output shows the acceptance id and says that nothing changed
- And there is no progress and no result, and the exit code is 0

### OUTPUT-S7 A vendor message with control characters

Proves: OUTPUT-23, OUTPUT-26.

- Given an apply where the step `ceph-details` of the add-on run
  `data-foundation` on `hub-east` fails, and the vendor tool's message holds
  a newline and an escape character
- When Bootwright prints the diagnostic
- Then the code is `apply.step-failed`
- And the message shows `\n` and `\u001b` in place of those characters

### OUTPUT-S8 An interrupted apply

Proves: OUTPUT-13, OUTPUT-17.

- Given an apply that installs `ocp-east` and `ocp-west`
- When the operator interrupts it while both installs work
- Then the result shows `ocp-east` and `ocp-west` with the outcome `unknown`
- And the next command is `bootwright apply --context cloud-platform`
- And the exit code is 130, not 1
