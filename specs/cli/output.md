# Output and diagnostics

- **Area:** `output` (rules `OUTPUT-n`; this file owns no codes)
- **Owns:** Text and structured output, outcomes, diagnostics, exit codes,
  escaping
- **Related:** [cli](cli.md), [commands](commands.md),
  [plan](../lifecycle/plan.md), [state](../lifecycle/state.md),
  [secrets](../trust/secrets.md)
- **Background:** `knowledge_base/controller/terminal-output.md`,
  `knowledge_base/ansible/no-log-and-censored-results.md`

## Model

A command prints in one of two modes:

| Mode | Selected by | Standard output | Standard error |
| --- | --- | --- | --- |
| text | `-o text` (the default) | The plan, progress, result and next command. | Diagnostics and the question. |
| document | `-o json` or `-o yaml` | Exactly one document. | Nothing. |

The **lifecycle commands** are `apply`, `destroy` and `forget`.
`operation resume`, and `recovery activate` of a restored
point print like the action that they run, and keep the invoked path in
`command`. Each execution gets an operation id. The text parts, in order:

| Part | Holds |
| --- | --- |
| Plan | The steps by object, what each binding selects, notes, blocked objects, the compatibility check, and the sensitive effects with their class ([preview](../lifecycle/preview.md)). |
| Acceptance id | When the plan has sensitive effects (SAFETY-21), or when the command takes `--accept` and the plan changes something (SAFETY-47). |
| Question | Only when the command asks. |
| Progress | The command to follow the operation log, and the steps as they run. |
| Result | One line per object, with its outcome, and the log command. On failure the log command is with the diagnostics. |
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

A step record has the outcomes `done`, `failed` and `unknown`, or a
retirement state ([destroy](../lifecycle/destroy.md)). `blocked` and
`waiting` are decisions of the current plan and are never recorded.

A diagnostic **code** has the form `<area>.<situation>`. The situation starts
with a lowercase letter and uses lowercase letters, digits and hyphens. The
area is a core domain or the diagnostic prefix of one extension, which that
extension owns ([EXTENSIONS-3](../core/extensions.md)).

Standard output of an `apply` with a Git server that does not answer:

```text
  Plan  context prod

    2 objects  2 create

  Steps

    KubernetesCluster/hub
      storage/instance  create
    KubernetesCluster/east
      ingress/pool  create

  Progress

    Follow  bootwright logs --context prod --operation op-41 --follow

  [DONE]     [1/2] Apply AddonBinding/storage on KubernetesCluster/hub/instance  42s

  ○ Result  2 objects

    KubernetesCluster/hub   done
    KubernetesCluster/east  waiting

    Next  bootwright apply --context prod --dry-run
```

Standard error of the same command:

```text
  Proceed with apply for KubernetesCluster/east, KubernetesCluster/hub in context prod? [yes/no] yes

  ○ waiting [apply.waiting-for-git]

    Steps of 1 object wait for the Git server at https://git.example.test.
    Next:  bootwright apply --context prod --dry-run

    Logs  bootwright logs --context prod --operation op-41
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
- **OUTPUT-29** With `-o json`, `logs --follow` MUST write to standard
  output one JSON object on one line for each event that Bootwright
  observes, as it happens, and then the final document. Each event line
  holds `operation`, `time` (RFC 3339), `object`, `step` and `outcome`
  when known. With `-o yaml`, Bootwright MUST refuse `logs --follow` with
  `cli.usage`.

`logs --follow -o json` is the progress channel for automation. Any other
command in document mode is silent until its one document.

### Text layout

- **OUTPUT-5** Where Bootwright uses color, it MUST also write each outcome
  and each class as a word. The layout is the same with and without color
  and follows the table below.
- **OUTPUT-39** Human results MUST be fields and tables. Raw session streams,
  revealed bytes, completion scripts and schema documents MUST carry no
  presentation formatting.

| Element | Layout |
| --- | --- |
| Indentation | Headlines, table rows and section headings at two spaces, fields at four, nested groups two further. |
| Alignment | Values align within a group. Table columns are three spaces apart. A row that is too wide is stacked, and no value is dropped. |
| Blank lines | One around a block heading and between groups. None at the start or end of the output, no padding at line ends, one final newline. |
| Marks | `✓` success, `○` pending work or a preview, `!` failure. |
| Color | Identities bright, labels muted, headings blue, next commands bold. Green for completion, amber for attention, red for failure. |
| Order | Counts of objects and steps first. Commands by task, steps by object. Initial Git files by repository. A reviewed preview only once. |
| Details | Paths, digests and dependency lists stay in the document; the text names the command for them. Identifiers and sensitive effects are never shortened. |

- **OUTPUT-30** In text mode, each `list` command and `get` MUST show a
  compact table. With `--detailed` it MUST always show one block per item,
  with the identity on the first line and aligned fields below, in the same
  selection and order, and the same message when there is no item. The flag
  MUST NOT change the document. A credential
  value never shows. For `get`, the block adds one labelled line for each
  access fact of the record (STATE-82).

| Command | Table columns | Additional detail |
| --- | --- | --- |
| `context list` | Name, current, ID, keyring and blueprint readability | Blueprint head |
| `git list` | Name, branch, state, last sync | Server, head, applied and compatible commits, last failure, description |
| `operation list` | Operation ID, command, status, start time | Account, end time, original operation, commit |
| `extension list` | Name, active version, the kinds that it serves, whether the build ships it | SHA-256, other versions in the catalog, who accepted it |
| `addon list` | Name, version, target, bytes | SHA-256 |
| `catalog artifact list` | Name, format, bytes | SHA-256, origin, payload names |
| `secret list` | Name, status, type, expiry state | Part names and expiry time |
| `secret list --produced` | Object, version, expiry state | Part names and expiry time |
| `get` | Object, outcome | Blueprint commit, labels and recorded operations |

### Text of a lifecycle command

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
- **OUTPUT-11** When the steps of one object end with different outcomes,
  Bootwright MUST report for the object the first outcome that applies, in
  this order: `unknown`, `failed`, `blocked`, `waiting`, `done`,
  `unchanged`.
- **OUTPUT-37** For a recorded execution, text MUST show
  `bootwright logs --context <name> --operation <id> --follow` once at the
  start of progress, and the command without `--follow` at the end, also
  after an interruption. For an unsuccessful step with retained output it adds
  a separate command with `--raw --step <id> --attempt <number>`, the step id
  quoted as one shell argument. Specific recovery instructions stay.
- **OUTPUT-40** `status` and `operation show` MUST show the log command of the
  operation that they display, with `--follow` only while that operation
  holds the lock. A log that is unavailable is left out, never replaced by
  the log of another run. A dry run and a refusal before execution have no
  run.

### Live progress

- **OUTPUT-32** In text mode, `apply`, `destroy`, `machine power`,
  `machine media`, `machine bmc restart`, `machine enroll` and controller
  preparation MUST show live progress with position, total, action, target
  and elapsed time. It counts finished and stopped steps of the current
  phase, checks apart from actions, the host package transaction as one and
  each artifact as one. It never relays raw tool output.
- **OUTPUT-41** On an interactive terminal, active steps MUST refresh in place
  each second, with a bar and percentage of steps for a known total and the
  number of folded steps. Live rows fit the display width, leave the last
  column free and redraw on resize. The display pauses during a prompt.
  Temporary checks are cleared before the review; finished actions stay.
- **OUTPUT-42** While live rows are visible on a shared foreground terminal,
  Bootwright MUST suppress echo, and restore it for prompts, on completion and
  on cancellation.
- **OUTPUT-43** With redirected output or a dumb terminal, Bootwright MUST
  append each action transition, approved machine rechecks included, and
  repeat the active steps after ten seconds of silence, without cursor
  movement.

### The document

`-o yaml` uses the [YAML layout](../api/yaml.md). The fields, in this order:

| Field | Type | When | Meaning |
| --- | --- | --- | --- |
| `schemaVersion` | string | always | `v1alpha1`. |
| `command` | string | always | The command path, for example `apply` or `git sync`. |
| `ok` | boolean | always | `true` only when `exitCode` is 0. |
| `exitCode` | integer | always | The exit code of the process. |
| `operation.id` | string | for an operation | The id of the operation. |
| `operation.commits` | map of string to string | for an operation | The pinned commit of `blueprint` and of each GitOps repository, by repository name. |
| `operation.continuedFrom` | list of string | when the plan holds unfinished steps | The operations that left them, oldest first. |
| `operation.targetCommits[]` | list | when a recovery point spans commits | Overrides by target and step, each with `kind`, `name`, `step`, `repository` and `commit`. |
| `operation.recoveryPoint` | string | during disaster recovery | Selected point ID. |
| `operation.acceptanceId` | string | when the plan has sensitive effects, or the command takes `--accept` and the plan changes something | The acceptance id of the plan. |
| `result` | object or null | always | Command data. `null` for a refused request. |
| `diagnostics` | list | always | The [diagnostics](#diagnostics-of-a-command). Empty when there are none. |

For `apply` and `destroy`, `result` holds:

| Field | Type | When | Meaning |
| --- | --- | --- | --- |
| `result.plan` | object | when the plan is shown | The plan, with the content that [preview](../lifecycle/preview.md) states. |
| `result.plan.objects[]` | list | always | One entry per object, with its `kind`, `name` and `steps[]`: each step that acts, with its `name` and `decision`. |
| `result.plan.sensitiveEffects[]` | list | when the plan has any | The `class`, object `kind` and `name`, and `nativeId` when known. A change of source includes `previousIdentity`, `proposedIdentity` and affected `consumers`. |
| `result.objects[]` | list | when the operation ends | One entry per object, with `kind`, `name` and [`outcome`](#model). |

```yaml
schemaVersion: v1alpha1
command: apply
ok: false
exitCode: 4

operation:
  id: op-41

  commits:
    blueprint: 7f3a2c1
    infra: 1c9e0aa

result:
  # result.plan is left out of this example
  objects:
    - kind: KubernetesCluster
      name: east
      outcome: waiting

diagnostics:
  - code: apply.waiting-for-git
    class: waiting
    message: Steps of 1 object wait for the Git server at https://git.example.test.
    object:
      kind: GitServer
      name: git
    next:
      - bootwright apply --context prod
```

- **OUTPUT-12** Bootwright MUST exit with the value of `exitCode`.
- **OUTPUT-44** If a refusal occurs after an operation has been recorded,
  Bootwright MUST keep its ID and any available pins in `operation`. The
  `result` is `null`.
- **OUTPUT-45** The `result` of the commands of this table MUST hold what it
  states:

  | Command | `result` |
  | --- | --- |
  | `controller check` | The installation status, the selected `context` when present, and ordered `items`, each with `item` and `ok`, and with `problem` and `remedy` when it failed. With blockers it still returns the report, and exits 1. |
  | `context current` | The `name` and the `id` of the context. |
  | `preflight` | `mode`, `counts` and per-step `checks`. With blockers it still returns the report, and exits 1. A refusal before checking exits 3. |
  | `recovery verify` | The authenticated manifest with known coverage gaps, also when it refuses recovery. |
  | `operation list` | The attempts, newest start time first, then by ID. |
  | `operation show` | The attempt, pinned commits, named scope fields and recorded step outcomes, and in `stops` the code, check, last observation, cause and next command of each stopped step (STATE-90). |
  | `status` | `state`, and the fields of the table below ([state](../lifecycle/state.md)). |

- **OUTPUT-46** `status` MUST NOT claim more than its evidence. Missing
  evidence is explicitly unknown. It never infers a live sync or release from
  an old receipt, which stays under `state`, and never includes key material.

| Field of `status` | Holds |
| --- | --- |
| `desired` | By repository: the local head, apart from the last sync observation, the applied mark and the compatible mark. Commits after the applied mark count only for an ancestor; else it shows the divergence. |
| `applied` | By step: the object, recorded outcome and time. Only a completed step claims an applied blueprint commit or observed child commits. |
| `recoverable` | The recovery point, evidence times and outstanding changes. `latestIndependentCopy` is the newest captured point with verified retrieval; an omitted copy is unknown. |
| `needsController` | What the platform still has from this controller, each with the object, what happens without it (`stops`, `ends` with a date, or `goesOn`) and the way to end it (PRODUCT-19). Independent: no entry with `stops` or `ends`. |
| `operationLockHeld` | `true` while an operation of the context runs, so another publication may have to retry. It does not say whether remote work runs. |

A step is unfinished by its own record. An earlier success cannot prove a step
of a later interrupted operation.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success, including a successful preview or no work to do. |
| 1 | Not all done: a step failed, an object is blocked or an outcome is `unknown`. Also: a check command found something (`preflight`, `controller check`, `diff --exit-code`, `runbook --check`, `git check`, `catalog verify`, `extension check`, `addon check`). |
| 2 | Usage error. |
| 3 | Refused before any change, including incomplete coverage in `recovery verify`. |
| 4 | Healthy, but something waits. Run the same command later. |
| 70 | Bootwright hit a defect (class `defect`). Report it with the operation id. |
| 130 | Interrupted. |
| other | `machine rsh`, `machine exec`, `cluster rsh`, `cluster exec` and `cluster client`: these five commands return the remote status. A usage error or a refusal by Bootwright of these commands exits with 255. |

- **OUTPUT-15** Bootwright MUST end each command with the exit code that the
  table above gives for the way the command ended.
- **OUTPUT-13** When a command ends with several reasons for an exit code,
  Bootwright MUST use the first applicable code in the order 2, 3, 70, 130,
  1, 4, 0. Session commands follow the last row of the table (DEC-120).
- **OUTPUT-14** Bootwright MUST NOT let a `note` change the exit code.
- **OUTPUT-16** If an operation ends with an `unknown` outcome, Bootwright
  MUST name the same command as the next command.
- **OUTPUT-17** When an interrupt stops an operation, Bootwright MUST print
  the result per object and the next command before it exits with 130.

A script retries a 4 later, but a person must look at a 1. After a defect,
Bootwright's own result may be wrong, so 70 comes before 130.

### Diagnostics of a command

| Field | Type | When | Meaning |
| --- | --- | --- | --- |
| `code` | string | always | The stable identifier: `<area>.<situation>`. |
| `class` | string | always | One of the classes below. |
| `message` | string | always | One plain sentence. |
| `object` | object | when known | `{kind, name}` of the object. For an add-on run also `binding` and `step`; `kind` and `name` then name the target. |
| `source` | object | for input | File, line, column when known and field, with either repository and commit or the supplied directory. For inherited input, it points to the default and names the consuming object separately. |
| `details` | object | optional | Typed facts, for example both versions of a release. |
| `details.alternatives` | list of strings | when a choice is required | Mutually exclusive commands. Never run these in sequence. |
| `next` | list of strings | required for every class but `note` | Safe next commands in order. Where a choice is required, an inspection command. |

| Class | Meaning | Exit code |
| --- | --- | --- |
| `usage` | The command line is invalid. | 2 |
| `refused` | Invalid input, selection or consent stops the command before any managed effect. | 3 |
| `blocked` | The affected scope cannot start. Independent work can continue. | 1 |
| `failed` | A step failed after the operation began. | 1 |
| `waiting` | Healthy; work waits for an outside condition. | 4 |
| `note` | Information only. | none |
| `defect` | A bug in Bootwright. | 70 |

The diagnostics table gives a code its class. When a rule says "refuse",
"block" or "fail" with a code, it means the class of that code.

- **OUTPUT-18** Bootwright MUST give every diagnostic a `code`, a `class` and
  a `message`.
- **OUTPUT-19** Bootwright MUST give every diagnostic except a `note` a
  `next` with at least one exact command.
- **OUTPUT-20** Bootwright MUST NOT name in `next` a command that skips a
  safety check.
- **OUTPUT-21** When a command in `next` belongs to a context, Bootwright
  MUST write it with `--context <name>`.
- **OUTPUT-35** The code of every diagnostic MUST be one that a Diagnostics
  row lists, in a core spec or in the specs of an extension in use.
- **OUTPUT-22** Bootwright MUST raise each code with the one class that its
  owning file states.
- **OUTPUT-36** When an error that carries no code ends a command,
  Bootwright MUST report it as `cli.defect` ([CLI-40](cli.md)). A code that
  no Diagnostics row lists is none (DEC-142). The step executor decides the
  errors of an observation and of a step first (ARCHITECTURE-20, APPLY-8).
- **OUTPUT-23** Bootwright MUST put the product, the host and the vendor
  tool's message into `message` or `details`, never into a core code. A new
  detail of one product or one host is a new message, not a new code.
- **OUTPUT-28** Bootwright MUST raise a code of class `refused` only before
  the command's first managed effect. A stop after a managed effect has
  class `blocked`, `failed` or `defect`.
- **OUTPUT-24** When a diagnostic is about an input file, Bootwright MUST
  identify the source under INPUT-7 of [input](../lifecycle/input.md), with
  line and field when available. For `--from-dir` it reports the directory in
  place of repository and commit. It never echoes an input value.
- **OUTPUT-25** Bootwright MUST order diagnostics about input by repository,
  file and line, and diagnostics of an operation in plan order.
- **OUTPUT-31** When a blocked preview stops `apply`, Bootwright MUST
  report every blocked step in plan order with its own code and check
  details. Adjacent steps with the same diagnosis may share a message, with
  their IDs in `details.steps`. A single stalled check keeps its check,
  target and last observation.

### The cause of a failed step

- **OUTPUT-33** When a playbook of a step fails, the step's diagnostic MUST
  give the cause in `message` and in `details.cause`: how the play ended, and
  the task, its role and the inventory host of the first failure that nothing
  recovered, as the play reported them. The cause is bounded, escaped under
  OUTPUT-26 and holds no secret value (SECRETS-1). Unless the owning area
  names a remedy, `next` is the retained output command of OUTPUT-37, or the
  operation log when that output is unavailable (STATE-80).
- **OUTPUT-47** When that task is an assertion or a `fail` that `no_log` does
  not hide, the cause MUST also give its message, up to 1024 characters, if
  the message is literal text or the output of a diagnostic filter. It MUST
  leave out a message that templates any other value, that failed while
  rendering, or whose assertion did not run.
- **OUTPUT-48** A diagnostic filter, of the core collection or of an
  extension, MUST print only text that its collection holds or that it
  bounded and redacted itself. It MUST read only the result that its role
  registered, and take as arguments only quoted literals and the variables
  that its role names.

### Outside text and secrets

- **OUTPUT-26** Before it prints text that comes from outside Bootwright,
  Bootwright MUST escape it once: backslash as `\\`, newline as `\n`,
  carriage return as `\r`, tab as `\t`, another control character as
  `\uNNNN`, and an invalid UTF-8 byte as `\xNN`.
- **OUTPUT-27** When `secret reveal` writes a value in text mode, Bootwright
  MUST write its exact bytes, without the escaping of OUTPUT-26.

Outside text is, for example, output of a vendor tool or an extension, names
and values from Git, and facts of a host. Only `secret reveal` prints a
secret value (SECRETS-1).

