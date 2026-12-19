# Output and diagnostics

- **Area:** `output` (rules `OUTPUT-n`; this file owns no codes)
- **Owns:** Text and structured output, object outcomes, diagnostics, exit codes and
  escaping
- **Related:** [cli](cli.md), [commands](commands.md), [plan](../lifecycle/plan.md),
  [secrets](../trust/secrets.md)

## Model

A command prints in one of two modes:

| Mode | Selected by | Standard output | Standard error |
| --- | --- | --- | --- |
| text | `-o text` (the default) | The plan, progress, result and next command. | Diagnostics and the question. |
| document | `-o json` or `-o yaml` | Exactly one document. | Nothing. |

Both modes carry the same facts. Text is for a person; the document is for a
program. Use one blank line between help sections, no padding at line ends
and one final newline. Group commands by task and steps by object. Keep
identifiers and sensitive effects intact. Lead with object and step counts.
Summarize initial Git files by repository. Preserve paths, digests and
dependency lists in the document. Show the command for retrieving details. Show a reviewed preview only once.
Keep raw session streams, revealed bytes, completion scripts and schema
documents free of presentation formatting. Explicit help and incomplete
command groups follow [CLI-12](cli.md).

The **lifecycle commands** are `apply`, `destroy` and `forget`.
`operation resume` and `operation replan` use the same presentation for
the underlying action. `recovery activate` uses it when applying a restored
point. Keep the invoked path in `command`. Each execution receives an
operation ID. Its text output has these parts in order.

| Part | Holds |
| --- | --- |
| Plan | The steps by object, what each binding selects, the notes, the blocked objects, the result of the compatibility check, and the sensitive effects, each with its class ([plan](../lifecycle/plan.md)). |
| Acceptance id | When the plan has sensitive effects ([SAFETY-21](../lifecycle/safety.md)), or when the command takes `--accept` and the plan changes something ([SAFETY-47](../lifecycle/safety.md)). A command such as `forget` that takes no `--accept` shows no id for a plan without sensitive effects. |
| Question | Only when the command asks. |
| Progress | The command to follow the operation log and the steps as they run. |
| Result | One line per object, with its outcome. Include the log command here on success and with the diagnostics on failure. |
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

A current step record has the outcomes `done`, `failed` and `unknown`, with
the same meaning; a removal or detachment moves it through `retiring` to a
retirement state ([destroy](../lifecycle/destroy.md#retirement-records)).
`blocked` and `waiting` are decisions of the current plan and are never
recorded. [plan](../lifecycle/plan.md) defines them.

A diagnostic code has the form `<area>.<situation>`. The situation starts
with a lowercase letter and uses lowercase letters, digits and hyphens.
For example, [engine](../gitops/engine.md#diagnostics) owns `engine.not-bound`.
[`bootwright explain --code <code>`](cli.md) prints the owning row.

Standard output of an `apply` that waits for the Git server:

```text
  Plan  context cloud-platform

    2 objects  4 create

  Steps

    OpenShiftCluster/hub-west
      gitops-engine/operator  create
      gitops-engine/instance  create
      data-foundation/operator  create
    OpenShiftCluster/ocp-east
      load-balancer/pool  create

  Progress

    Follow  bootwright logs --context cloud-platform --operation op-0123456789abcdef0123456789abcdef --follow

  [DONE]     [1/4] Apply AddonBinding/gitops-engine on OpenShiftCluster/hub-west/operator  42s
  [DONE]     [2/4] Apply AddonBinding/gitops-engine on OpenShiftCluster/hub-west/instance  18s

  ○ Result  2 objects

    OpenShiftCluster/hub-west  waiting
    OpenShiftCluster/ocp-east  waiting

    Next  bootwright apply --context cloud-platform --dry-run
```

Standard error of the same command:

```text
  Proceed with apply for OpenShiftCluster/hub-west, OpenShiftCluster/ocp-east in context cloud-platform? [yes/no] yes

  ○ waiting [apply.waiting-for-git]

    Steps of 2 objects wait for the Git server at https://git.example.test.
    Next:  bootwright apply --context cloud-platform --dry-run

    Logs  bootwright logs --context cloud-platform --operation op-0123456789abcdef0123456789abcdef
```

## Rules

### Streams and modes

- **OUTPUT-1** In text mode, Bootwright MUST write the plan, the progress, the
  result and the next command to standard output, and diagnostics to standard
  error.
- **OUTPUT-2** In document mode, Bootwright MUST write exactly one document to
  standard output and MUST NOT write anything else to either stream, except
  the event lines of OUTPUT-29.
- **OUTPUT-3** Bootwright MUST carry the same results, outcomes and
  diagnostics in document mode as in text mode.
- **OUTPUT-4** Bootwright MUST show progress only in text mode or through
  OUTPUT-29, only for events that it observed, and with no guessed
  percentage or end time.
- **OUTPUT-5** Where Bootwright uses color, it MUST also write each outcome
  and each class as a word. Use the same layout with and without color.
  Start headlines, table rows and section headings at two spaces, fields
  at four. Indent nested groups two spaces further. Align values within
  each group. Separate table columns by three spaces and stack wide rows
  without dropping values. Leave one blank line before and after a block
  heading when content precedes or follows it. Keep table columns beside
  their rows and list markers beside their entries. Separate groups by one
  blank line. Never start or end a command with a blank line. Terminate
  the last line with one newline. Show success with `✓`, pending work
  or previews with `○` and failure with `!`. Keep identities bright,
  labels muted, headings blue and next commands bold. Use green for
  completion, amber for attention and red for failure. Render human
  results as fields and tables, reserving serialization for documents
  and the raw outputs listed above.

### Lists

- **OUTPUT-30** In text mode, each `list` command and `get` MUST show a
  compact table by default. Follow OUTPUT-5 if the columns cannot fit.
  With `--detailed`, always show one block per item with its identity on
  the first line and aligned fields below. Preserve selection, order and
  empty messages. Never show credential values. The flag MUST NOT alter
  JSON or YAML documents. For `get`, the block of an object adds one
  labelled line for each [access fact](../lifecycle/state.md#access-facts)
  of its record (STATE-82).

| Command | Table columns | Additional detail |
| --- | --- | --- |
| `context list` | Name, current, ID, keyring and blueprint readability | Blueprint head |
| `git list` | Name, branch, state, last sync | Server, head, applied and compatible revisions, last failure, description |
| `operation list` | Operation ID, command, status, start time | Account, end time, original operation, commit |
| `catalog addon list` | Name, version, bytes | SHA-256 |
| `catalog artifact list` | Name, format, bytes | SHA-256, origin, payload names |
| `secret list` | Name, status, type, expiry state | Part names and expiry time |
| `secret list --produced` | Object, version, expiry state | Part names and expiry time |
| `get` | Object, outcome | Blueprint commit, labels and recorded operations |

### Text output of a lifecycle command

- **OUTPUT-6** Bootwright MUST print the parts of a lifecycle command in the
  order of the table in [Model](#model), leaving out each part that is empty.
- **OUTPUT-7** When a command runs with `--dry-run`, Bootwright MUST say that
  nothing changed and MUST NOT print progress or a result.
- **OUTPUT-8** When a command is refused, Bootwright MUST print only its
  diagnostics: no plan, no progress and no result.
- **OUTPUT-37** For a recorded execution, text output MUST show
  `bootwright logs --context <name> --operation <id> --follow` once at
  the start of progress. Show the command without `--follow` at the end,
  including on interruption. Put it with diagnostics on failure. Show
  the log command in `status` and `operation show` for the operation
  displayed. Include `--follow` there only while that operation holds the
  lock. For unsuccessful steps with retained output, include
  `--raw --step <id> --attempt <number>` in a separate command. Quote
  step IDs as one shell argument. Keep specific recovery instructions.
  Omit unavailable logs and never fall back to a different run.
  Dry runs and refusals before execution have no run of their own.
- **OUTPUT-32** In text mode, `apply`, `destroy`, `machine power`,
  `machine media`, `machine bmc restart`, `machine enroll` and controller
  preparation MUST show live progress. Count the host package transaction
  once and each artifact separately. On interactive
  terminals refresh active steps in place each second. Count finished
  steps in the current phase, including stopped steps. Show a bar and
  percentage for a known total, keeping checks separate from actions.
  Do not treat the step count as a measure of time or success. Reserve
  space for the meter and show how many active steps are folded. Keep
  the last column free, fit rows by display width and redraw on resize.
  Suppress echo on a shared foreground terminal while live rows are
  visible. Restore it for prompts and on completion or cancellation.
  Pause the live display during prompts. Clear temporary checks before
  review and leave completed actions in the transcript.
  With redirected output or a dumb terminal, append action transitions
  including approved machine rechecks and repeat active steps after
  ten seconds of silence. Show the position,
  total, action, target and elapsed time. Never relay raw provider output.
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
| `command` | string | always | The command path, for example `apply` or `git sync`. |
| `ok` | boolean | always | `true` only when `exitCode` is 0. |
| `exitCode` | integer | always | The exit code of the process. |
| `operation.id` | string | for an operation | The id of the operation. |
| `operation.commits` | map of string to string | for an operation | The pinned commit of `blueprint` and of each GitOps repository, by repository name. |
| `operation.continuedFrom` | string | on continuation | The operation id of the operation that pinned the plan. |
| `operation.targetCommits[]` | list | when a recovery point spans commits | Overrides by target and step, each with `kind`, `name`, `step`, `repository` and `commit`. |
| `operation.replannedFrom` | string | on an explicit replan | The operation id of the attempt that this replan supersedes. |
| `operation.recoveryPoint` | string | during disaster recovery | Selected point ID. |
| `operation.acceptanceId` | string | when the plan has sensitive effects, or the command takes `--accept` and the plan changes something | The acceptance id of the plan. |
| `result` | object or null | always | Command data, including lists. A refused request returns `null`. |
| `diagnostics` | list | always | The diagnostics, with the fields of [Diagnostic fields](#diagnostic-fields). Empty when there are none. |

For `controller check`, return the installation status, the selected
`context` when present and ordered `items`. Each item has `item` and `ok`.
Failed items include `problem` and `remedy`. A completed check with blockers
returns its report and exits 1.

For `preflight`, report `mode`, `counts` and per-step `checks`. A completed
check with blockers returns the report and exits 1. A refusal before
checking exits 3. `recovery verify` returns the authenticated manifest
with known coverage gaps even when it refuses recovery.

`operation list` orders attempts by newest start time first, then by ID.
`operation show` returns the attempt, pinned commits, named scope fields
and recorded step outcomes, and in `stops` the code, check, last
observation, cause and next command of each step that stopped
([STATE-90](../lifecycle/state.md)). Use the latest unfinished attempt ID for
resume or replan. A prior attempt's success cannot prove a step in a
later interrupted operation.

For `status`, `result.desired` lists repository heads, `result.applied`
lists target commits and observed child revisions, and `result.recoverable`
reports the recovery point, evidence times and outstanding changes defined
by [state](../lifecycle/state.md). Missing evidence is explicitly unknown.
Key `desired` by repository. Show the local head separately from the
last sync observation, applied mark and compatible mark. Count commits
after the applied mark only for an ancestor. Indicate divergence otherwise.
Key `applied` by step and include the object, recorded outcome and time.
Only completed steps claim an applied blueprint commit or observed child
revisions. Preserve raw historical receipts under `state`. Never infer a
live sync or release from those receipts. `recoverable.latestIndependentCopy`
refers to the newest captured point with verified retrieval. An omitted
copy means unknown. `operationLockHeld` is true while an operation of the
context runs and publishes records by compare-and-swap
([state](../lifecycle/state.md)), so another publication may have to retry.
It cannot establish whether remote work is running. Never include key material.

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
      name: platform-git
    next:
      - bootwright apply --context cloud-platform
```

- **OUTPUT-12** Bootwright MUST exit with the value of `exitCode`.

If a refusal occurs after an operation has been recorded, keep its ID and
any available pins in `operation`. The `result` is `null`.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success, including a successful preview or no work to do. |
| 1 | Not all done: a step failed, an object is blocked or an outcome is `unknown`. Also: a check command found something (`preflight`, `diff --exit-code`, `git check`, `catalog verify`). |
| 2 | Usage error. |
| 3 | Refused before any change, including incomplete coverage in `recovery verify`. |
| 4 | Healthy, but something waits for an outside condition. Run the same command later. |
| 70 | Bootwright hit a defect (class `defect`). Report it with the operation id. |
| 130 | Interrupted. |
| other | `machine rsh`, `machine exec`, `cluster rsh`, `cluster exec`, `cluster oc` and `cluster kubectl`: these six commands return the remote status. Every usage error or refusal by Bootwright of these commands exits with 255. |

- **OUTPUT-13** When a command ends with several reasons for an exit code,
  Bootwright MUST use the first applicable code in the order 2, 3, 70, 130,
  1, 4, 0. Session commands follow the remote status exception above.
  See DEC-120.
- **OUTPUT-14** Bootwright MUST NOT let a `note` change the exit code.
- **OUTPUT-15** Bootwright MUST end each command with the exit code that
  [Exit codes](#exit-codes) gives for the way the command ended.
- **OUTPUT-16** If an operation ends with an `unknown` outcome, Bootwright
  MUST name the same command as the next command.
- **OUTPUT-17** When an interrupt stops an operation, Bootwright MUST print
  the result per object and the next command before it exits with 130.

The same command observes an `unknown` outcome first when it runs again
([plan](../lifecycle/plan.md)). So 1 and 4 together give 1: a script retries
a 4 later, but a person must look at a 1. A defect comes before an
interrupt: after a defect Bootwright's own result may be wrong, and a script
must not take the run for an ordinary interrupted one that it can repeat.

### Diagnostic fields

| Field | Type | When | Meaning |
| --- | --- | --- | --- |
| `code` | string | always | The stable identifier: `<area>.<situation>`. |
| `class` | string | always | One of the classes below. |
| `message` | string | always | One plain sentence: what is wrong. |
| `object` | object | when known | `{kind, name}` of the object. For an add-on run also `binding` and `step`; `kind` and `name` then name the target. |
| `source` | object | for input | File, line, column when known and field with either repository and commit or the supplied directory. For inherited input, point to the default and identify the consuming object separately. |
| `details` | object | optional | Typed facts, for example both versions of a release. |
| `details.alternatives` | list of strings | when a choice is required | Mutually exclusive commands, such as the two release rebuild choices. Never run these in sequence. |
| `next` | list of strings | required for every class but `note` | Safe next commands in order. Where a choice is required, give an inspection command here. |

### Classes

| Class | Meaning | Exit code |
| --- | --- | --- |
| `usage` | The command line is invalid. | 2 |
| `refused` | Invalid input, selection or consent stops the command before any managed effect. | 3 |
| `blocked` | The affected scope cannot start. Independent work outside that scope can continue. | 1 |
| `failed` | A step failed after the operation began. | 1 |
| `waiting` | Healthy; work waits for an outside condition. | 4 |
| `note` | Information only. | none |
| `defect` | A bug in Bootwright. | 70 |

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
  identify the source under [INPUT-7](../lifecycle/input.md). For
  `--from-dir` report the directory in place of repository and commit.
  Include the line and field when available. Never echo an input value.
- **OUTPUT-25** Bootwright MUST order diagnostics about input by repository,
  file and line, and diagnostics of an operation in plan order.
- **OUTPUT-31** When a blocked preview stops `apply`, Bootwright MUST
  report every blocked step in plan order with its own diagnostic code
  and available check details. Adjacent steps with the same diagnosis
  may share a message. Include their IDs in `details.steps`. Keep the
  check, target and last observation for an individual stalled check.
- **OUTPUT-28** Bootwright MUST raise a code of class `refused` only before
  the command's first managed effect. A stop after a managed effect has
  class `blocked`, `failed` or `defect`.
- **OUTPUT-33** When a playbook of a step fails, the step's diagnostic MUST
  give the cause in `message` and in `details.cause`: how the play ended,
  and the task, its role and the inventory host of the first failure that
  nothing recovered, as the play reported them. When that task is an
  assertion or a `fail` that `no_log` does not hide, and its message is
  literal text or the output of a diagnostic filter of the collection, the
  cause also gives that message, bounded to 1024 characters. A diagnostic
  filter prints only text the collection holds or text it bounded and
  redacted itself, reads only the result its role registered and takes as
  arguments only quoted literals and the variables its role names; a message
  that templates any other value is left out, and so is the message of a task
  that failed while rendering it or whose assertion did not run.
  Bound the cause and escape it under OUTPUT-26. A cause holds no secret
  value (`SECRETS-1`). Unless the owning area names a remedy, use the
  attempt's retained output command from OUTPUT-37 for `next`, or the
  operation log when that output is unavailable
  ([STATE-80](../lifecycle/state.md)).
- **OUTPUT-35** The code of every diagnostic MUST be one that a Diagnostics
  row lists.
- **OUTPUT-36** When an error that carries no code ends a command,
  Bootwright MUST report it as `cli.defect` ([CLI-40](cli.md)). A code that
  no Diagnostics row lists is none (DEC-142).

A code names a situation that the operator handles in its own way. A new
detail of one product or one host is a new message, not a new code. The step
executor decides the errors of an observation and of a step before
`OUTPUT-36` can apply ([ARCHITECTURE-20](../architecture.md),
[APPLY-8](../lifecycle/apply.md)).

### Outside text and secrets

- **OUTPUT-26** Before it prints text that comes from outside Bootwright,
  Bootwright MUST escape it once: backslash as `\\`, newline as `\n`,
  carriage return as `\r`, tab as `\t`, another control character as
  `\uNNNN`, and an invalid UTF-8 byte as `\xNN`.
- **OUTPUT-27** When `secret reveal` writes a value in text mode, Bootwright
  MUST write its exact bytes, without the escaping of OUTPUT-26.

Outside text includes the output of a vendor tool, names and values from Git,
and facts read from a host. Escaping keeps such text from moving the cursor
or faking a line of Bootwright's own output. `secret reveal` is the only command
that prints a secret value (`SECRETS-1`).

### Retained output

- **OUTPUT-34** Bootwright MUST keep the output of each execution of a
  step in a run, the observation before its effect, the effect attempt and
  the observation after it, in one output file readable only by root
  ([state](../lifecycle/state.md)). This covers lifecycle and add-on
  package playbooks, the installer and `cephadm` output that a play prints
  included. Write it as the play runs, through a callback that leaves out
  what a `no_log` result raised, and replace every value lent to a play,
  and the credential of a kubeconfig given to it, with `[redacted]`, also
  where a JSON result prints it escaped. Replace each part of an operator
  login (SECRETS-6) at any length. Keep
  at most 4 MiB and end a cut file with a truncation line. Keep the file
  of an execution that ran an effect or that stopped the step, and discard
  the file of one that did neither. A lost or cut output file changes no
  outcome (STATE-33). See DEC-127.
- **OUTPUT-38** When the effect of a step, or the observation after it,
  ends with an error of Bootwright's own, Bootwright MUST add one line
  `# bootwright: <what failed>: <error>` to the retained output of
  OUTPUT-34, with line breaks escaped and the error bounded to 1024 bytes.
  Such an error holds no secret value (`SECRETS-1`). When the error gives
  no cause under OUTPUT-33, the step's cause MUST say that the retained
  output ends with it.

Retained output is for a person diagnosing a failure. Live progress never
relays it (OUTPUT-32). Another lent value shorter than 8 bytes is not
recognized in the output, so a play must keep such a value under `no_log`.

### Progress for automation

- **OUTPUT-29** With `-o json`, `logs --follow` MUST write to standard
  output one JSON object on one line for each event that Bootwright
  observes, as it happens, and then the final document. Each event line
  holds `operation`, `time` (RFC 3339), `object`, `step` and `outcome`
  when known. With `-o yaml`, Bootwright MUST refuse `logs --follow` with
  `cli.usage`.

`logs --follow -o json` is the progress channel for automation. Every other
command in document mode stays silent until its one document.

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

Proves: OUTPUT-8, OUTPUT-18, OUTPUT-19, OUTPUT-20, OUTPUT-22, OUTPUT-24.

- Given an input file `addon-bindings/load-balancer.yaml` in commit `7f3a2c1`
  with an unknown field on line 14
- When the operator runs `bootwright apply`
- Then Bootwright prints no plan, no progress and no result
- And standard error shows `input.invalid` with the repository `blueprint`,
  the commit, the file, the line and the field
- And the exit code is 3
- When validating the same file with `validate --from-dir <dir>` in JSON
  or YAML, the diagnostic keeps class `refused` and identifies the folder,
  file, line and field under `source` without inventing a commit
- And `next` lists a safe validation command for the corrected folder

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

### OUTPUT-S9 A defect beside a waiting step

Proves: OUTPUT-13, OUTPUT-14, OUTPUT-15.

- Given an apply where the steps of `load-balancer` on `ocp-east` wait for
  the Git server, a `note` is raised for `hub-west`, and Bootwright then
  reaches a state that its design excludes
- When the operation ends
- Then the diagnostics hold `apply.waiting-for-git`, the note and
  `cli.defect` with the operation id
- And the exit code is 70, not 4 or 1, and the note changes nothing

### OUTPUT-S10 Progress for a pipeline

Proves: OUTPUT-2, OUTPUT-29.

- Given an `apply --yes -o json` that runs for hours as operation `op-41`
- When a pipeline runs `bootwright logs --operation op-41 --follow -o json`
- Then standard output gets one JSON line for each step event of `op-41`,
  as it happens, and then one final document
- And the `apply` itself writes nothing until its one document
- And `bootwright logs --operation op-41 --follow -o yaml` is refused with
  `cli.usage`

### OUTPUT-S11 Refused only before an effect

Proves: OUTPUT-28.

- Given a plan with a `data-loss` effect and a pipeline that passes a wrong
  `--accept` id
- When the command runs
- Then `safety.acceptance-required` has class `refused`, nothing changed and
  the exit code is 3
- When the same pipeline passes the right id and a step later loses its BMC
  after the install started
- Then `safety.unknown-state` has class `blocked` and the exit code is 1

### OUTPUT-S12 Switch from summary to details

Proves: OUTPUT-5, OUTPUT-26, OUTPUT-30.

- Given two declared credentials, one missing and one expiring soon
- When the operator runs `bootwright secret list` with room for the table
- Then both statuses and the expiry warning appear in the table
- With `--detailed`, each credential has a separate block with part names
  and an expiry time where known, even on a wide terminal
- With `-o json` or `-o yaml`, both invocations return the same document
- With no produced credentials, both views of `secret list --produced`
  show the same empty result

### OUTPUT-S13 Several checks block an apply

Proves: OUTPUT-18, OUTPUT-25, OUTPUT-31.

- Given a service with a foreign owner and two machines whose BMCs fail TLS verification
- When the operator runs `bootwright apply --yes`
- Then the service keeps its ownership diagnostic and both machines appear with the TLS failure
- And no step starts and no provider response or credential appears in the output

### OUTPUT-S14 Watch a batch of machine operations

Proves: OUTPUT-7, OUTPUT-8, OUTPUT-32.

- Given a batch of two machines and a slow power change
- When the operator approves the change on a terminal
- Then the active machine and elapsed time update in place
- And one finished action out of two shows 50%, regardless of their order
- And a larger batch on a short terminal keeps the meter visible with
  the count of hidden actions and no wrapped live rows
- And the first result remains visible while the second machine runs
- And redirected text contains readable lines without cursor movement
- And dry runs and structured output contain no progress

### OUTPUT-S15 A failed task names itself

Proves: OUTPUT-33.

- Given an apply where the task `Prove the hostname` of the role
  `ceph_host` fails on the inventory host `managed` during the Ceph
  installation of `ceph-stretch`
- When the operation ends
- Then the diagnostic of the step says that the play failed, and names the
  task, the role and the host in `message` and in `details.cause`
- And no secret value and no unescaped control character appears in it
- And when the failed task is an assertion whose message the filter
  `bootwright.core.disk_discovery_refusal` produced, the cause gives that
  message
- And a failed assertion whose message templates a variable directly, or
  a failed task under `no_log`, gives only its task, role and host

### OUTPUT-S16 A failed play keeps its redacted output

Proves: OUTPUT-34, SECRETS-1.

- Given an apply where a play prints a value lent to it from the keyring,
  and then a task under `no_log` fails with a message holding another value
- When the step ends
- Then the attempt's output file exists, readable only by root, and holds
  the play's output with `[redacted]` in place of the lent value
- And it holds neither the lent value nor the hidden message, and the
  failed task is named
- And a play that prints more than 4 MiB leaves 4 MiB and a truncation line

### OUTPUT-S17 An error that carries no code

Proves: OUTPUT-35, OUTPUT-36.

- Given a command that ends, outside any step or observation, with an error
  whose text starts with `example.test:`, and no Diagnostics row that lists
  `example.test`
- When Bootwright reports the error
- Then the diagnostic is `cli.defect`, and `example.test` is not taken as a
  code
- And the exit code is 70, not 3

### OUTPUT-S18 Find a failed run after another execution

Proves: OUTPUT-33, OUTPUT-37.

- Given an execution that keeps a failed step's second attempt
- When the operator runs another operation and then copies the first
  failure's log commands
- Then the event log and step output identify the first operation
- And a step without retained output gets no raw output command
- And a refused preview never points at a previous execution

### OUTPUT-S19 Bootwright's own check fails after a play

Proves: OUTPUT-38, SAFETY-63.

- Given an apply whose install step runs a play that succeeds, after which
  Bootwright's own check of the installer inputs fails, and whose observation
  cannot show that the worker stopped
- When the step stops `unknown`
- Then the attempt's retained output ends with
  `# bootwright: the effect failed: installer identity or inputs unverified`
- And the stop's cause says that the retained output ends with the error,
  and its next command is `bootwright operation resume --context <context>
  --id <operation>`
