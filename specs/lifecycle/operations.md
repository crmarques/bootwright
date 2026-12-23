# Operations

- **Area:** `state` (rules `STATE-n` and `OUTPUT-n`, codes `state.*`)
- **Owns:** Operations and their ids, what a log holds, its size and life, the
  retained output of vendor tools, `logs`, `logs list`, `logs delete`
- **Related:** [state](state.md), [storage](storage.md), [apply](apply.md),
  [output](../cli/output.md)
- **Background:** `knowledge_base/controller/output-of-a-running-tool.md`,
  `knowledge_base/ansible/no-log-and-censored-results.md`

## Model

An **operation** is one execution of a command that can change something. It
leaves three things, from short to long:

| What | For | Life |
| --- | --- | --- |
| Operation record | Who did what, with which commits, and how each object ended. | Until the context is deleted. |
| Log | What happened, in order, one event per line. | Until you delete it (STATE-113, STATE-122). |
| Retained output | The exact words of the vendor's tool, for one attempt of one step. | As the log. |

To investigate, go down: `operation show` names the stopped step, `logs` shows
its events, `logs --raw --step <id>` its vendor output. Example of `logs` in
text:

```text
10:02:11  started   apply by ana, scope KubernetesCluster/east, op-41
10:02:14  decided   Machine/east-01   create: no record, observed absent
10:02:14  started   Machine/east-01   attempt 1, data-loss: disk S4X1…
10:02:15  call      prepare  demo-installer 1.2.0  on controller
10:03:40  call      prepare  completed  85s
10:03:41  call      boot     demo-provider 0.4.0   on bmc-east-01.example.test
10:21:07  observed  Machine/east-01   present, system 6f1c…
10:21:07  ended     Machine/east-01   done  18m53s
```

## Rules

### The operation record

- **STATE-30** Bootwright MUST give every operation an id that is unique in
  its context, and record its [identities](#operation-identities).
- **STATE-31** Bootwright MUST record for each operation its command, the
  local account that ran it (the invoking account under `sudo`), its scope
  and flags, the commits that it pinned, its acceptance id when it had one,
  its start and end times, and the outcome of each object.
- **STATE-96** Before the first effect of the operation, Bootwright MUST
  record each accepted credential rebind ([APPLY-26](apply.md), SECRETS-71) in
  `rebound`: the Secret, the replaced and the presented version, and for a
  removal the step.
- **STATE-34** Bootwright MUST keep every operation record until the context
  is deleted. `logs delete` never removes one.
- **STATE-90** When a step that an operation creates, updates or verifies
  stops, Bootwright MUST record its outcome in the operation while it runs:
  `failed` when no effect of the step started in this operation, or when the
  observation after the failed effect proved it absent and stopped; `unknown`
  when an effect may have run. A step whose prerequisite stopped stays
  `blocked`. A retirement step keeps its own record
  ([DESTROY-54](retirement.md)) and records no stop.
- **STATE-97** With a stop, Bootwright MUST record the diagnostic code, the
  check, the last observation, the bounded cause of a failed effect and the
  next command. `operation show` MUST print them for each stopped step. A
  save that fails stops no other step, and the progress names it. A
  continuation starts with no stops. Nothing decides by a stop.

### Operation identities

Only the commands in the first row record an operation. Every other command
records none, `git update` and `secret set` included. What such a command
changes is in the activity log (STATE-120).

| Identity | Given to | What it holds |
| --- | --- | --- |
| operation id: `op-` and 32 lower-case hexadecimal digits, unique in the context | Each execution of `apply`, `destroy`, `forget`, `machine discover` with an inventory step ([MACHINES-58](../infra/disks.md)), `operation resume`, `recovery activate --point`, and a maintenance replacement that records its result | One execution. `logs --operation` and `operation show --id` take it. |
| `continuedFrom` | An execution whose plan holds unfinished steps ([APPLY-4](apply.md)) | The ids of the operations that left those steps, oldest first. |

Never an operation id: the acceptance id, which names the effects of a plan
([consent](consent.md)); the activation id of a restore (STATE-101); and the
point id of a recovery point.

### What a log holds

- **STATE-32** Bootwright MUST write the log of each operation while the
  operation runs, as one JSON object per line. An event is on disk before what
  it announces begins. So after a crash the last line says what was tried last.
- **STATE-33** Bootwright MUST NOT read a log to make a decision, so a lost
  log changes no outcome. A log never holds a secret value (SECRETS-1).
- **STATE-110** Each event MUST have `time` (RFC 3339, UTC, milliseconds),
  `operation` and `event`, and what the row of its event names. It has `object`,
  `step` and `attempt` when it is about them.

  | `event` | Written | Also holds |
  | --- | --- | --- |
  | `started` | The operation begins. | `command`, `account`, `scope`, `commits`, the build, each extension with its version, `acceptanceId`, `continuedFrom` |
  | `confirmed` | The plan was accepted. | Each confirmation with its subject, and each sensitive effect |
  | `decided` | A step got its decision. | `decision`, `reason` in one sentence, and `changed`: each field that differs, with the old and the new value |
  | `call` | Before a call of an operation of an interface or an add-on step, and after it. | `call`, the implementation or package, `tool` with its version, `target` (host, endpoint or cluster). After it: `result`, `duration`, `nativeId`, `output` |
  | `observed` | An observation ended. | `answer`, and the native identity |
  | `waiting` | A step waits longer than a minute, then every ten minutes. | For what, since when, until when |
  | `session` | A session was admitted or denied ([ACCESS-48](../trust/access.md)). | The caller, the grant, the Machine, the answer |
  | `ended` | A step or the operation ended. | `outcome`, `duration`, and when it is not `done`: `code`, `cause`, `next` |

- **STATE-111** An event MUST name a Secret only by name and version, also in
  `changed`. Text of a vendor tool stays in the retained output; an event holds
  its cause (OUTPUT-33) and the path.
- **STATE-112** Every effect MUST be in the log: a change that has no `call`
  event with its target is a defect of the build. Work that Bootwright does
  itself, such as a push to a Git server or a new grant, is a `call` too.
- **STATE-113** Bootwright MUST NOT delete a log or a retained output on its
  own, and MUST NOT limit how many it keeps, for how long or with which total
  size. They go only with `logs delete`, or with the context or the controller
  that they belong to. One event has at most 16 KiB, and one output file the
  size that OUTPUT-34 states.
- **STATE-120** A command that changes something and records no operation,
  such as a power command, `machine trust`, `git publish`, `secret set` or a
  change of the catalog, MUST write its events to the **activity log**: that
  of its context, or that of the controller when it belongs to none.
  `operation` then holds `cmd-` and 32 hexadecimal digits of this one
  execution. The rules above hold for these events too. `logs --activity` shows
  that of the context, `logs --controller` that of the controller.

The files are plain JSON lines, so a log collector of the host can read them.

### Retained output

- **OUTPUT-34** Bootwright MUST keep the output of each execution of a step
  in a run (the observation before its effect, the effect attempt and the
  observation after it) in one output file readable only by root, written as
  the call runs. This covers add-on playbooks and the vendor tools of a call.
  A file holds at most 4 MiB; a cut one ends with a truncation line. Only the
  file of an execution that ran an effect or stopped the step stays. A lost or
  cut file changes no outcome (STATE-33, DEC-127).
- **OUTPUT-49** In retained output, Bootwright MUST leave out what a `no_log`
  result raised. It MUST replace with `[redacted]` every value lent to the
  call and the credential of a kubeconfig given to it, also where a JSON
  result prints it escaped. It MUST replace each part of an operator login
  (SECRETS-76) at any length.
- **OUTPUT-38** When the effect of a step, or the observation after it,
  ends with an error of Bootwright's own, Bootwright MUST add one line
  `# bootwright: <what failed>: <error>` to the retained output, with line
  breaks escaped and the error bounded to 1024 bytes. Such an error holds no
  secret value (SECRETS-1). When the error gives no cause under OUTPUT-33,
  the step's cause MUST say that the retained output ends with it.

Retained output is for a person who diagnoses a failure. Another lent value
shorter than 8 bytes is not recognized in it, so a play must keep such a
value under `no_log`.
- **STATE-79** Bootwright MUST keep the retained output of each effect attempt
  (OUTPUT-34) as `attempt-<n>.output` in the folder of its step
  ([storage](storage.md)), with `<n>` counted per step and operation from
  `000001`. The step's record MUST name the file of its last attempt in
  `output`. The output of an observation that stopped a step before its effect
  is such a file too, and the stop names it. No backup holds these files
  (STATE-52).

### `logs`

- **STATE-41** `logs` MUST print the log of the operation that `--operation`
  names, or of the most recent operation without the flag. When that log is
  not there, for example after a restore, Bootwright MUST refuse with
  `state.no-output`. When `logs delete` removed it, the message says when and
  by which account.
- **STATE-42** With `--follow`, `logs` MUST keep printing the log of a running
  operation until that operation ends.
- **STATE-80** `logs --raw --step <id>` MUST print the retained output of one
  attempt of the step: the one that `--attempt` names in the operation that
  `--operation` names. The default is the last attempt that the step's record
  names, or the output of the observation when the last operation stopped the
  step before its effect. An attempt without output is refused
  (`state.no-output`). `--step` or `--attempt` without `--raw` is a usage
  error.
- **STATE-98** `logs --raw` MUST escape each line of text under OUTPUT-26. Its
  document holds `operation`, `step`, `attempt`, `path`, `bytes` and `output`.
  With `--follow` on a running operation it prints new lines until the
  operation ends; with `-o json` each line is one JSON object with
  `operation`, `step`, `attempt` and `line`, and the document comes last.

### `logs list` and `logs delete`

- **STATE-121** `logs list` MUST show each operation of the context that still
  has a log or retained output, oldest first: its id, command, end and outcome,
  and the size of each of the two. It MUST also show the activity log of the
  context, with its size and the time of its first event, and the total size.
  With `--controller` it shows the activity log of the controller and each
  output of a package transaction (CONTROLLER-14) instead. `--detailed` adds
  the paths.
- **STATE-122** `logs delete` MUST delete only what these flags select. Without
  any of them, Bootwright MUST refuse with `cli.usage`.

  | Flag | Selects |
  | --- | --- |
  | `--older-than <age>` | Each operation that ended longer ago, for example `90d` or `12h`. One that was cut and has no end counts from its last event. |
  | `--max-size <size>` | The oldest operations, until what stays has at most this size, for example `2Gi`. |
  | `--keep-last <count>` | Alone: each operation but the newest `<count>`. Together with one or both of the flags above: nothing, but these newest operations stay, also when they exceed `--max-size`. |
  | `--operation <list>` | Exactly these operations. It goes with none of the flags above. |

  Operations are ordered by their start. With both `--older-than` and
  `--max-size`, an operation goes when either of them selects it. `--raw`
  deletes only the retained output of the selected operations and keeps their
  logs. An id that the context does not have is refused with `cli.usage`
  before any change.
- **STATE-125** `--max-size` MUST count the logs and the retained output of the
  operations, with `--raw` only the retained output. It counts what
  `--keep-last` keeps. It does not count an operation that STATE-123 leaves
  out, nor the activity log.
- **STATE-126** With `--activity` or `--controller`, `logs delete` MUST touch
  no log of an operation. It then takes only `--older-than` and `--max-size`,
  and refuses the other flags of this section with `cli.usage`. With
  `--activity` they select the oldest events of the activity log of the
  context. With `--controller` they select the oldest events of that of the
  controller and the oldest outputs of package transactions, and
  `--max-size` counts both together.
- **STATE-123** `logs delete` MUST leave out an operation that still runs. It
  MUST also leave out one that made the last attempt of a step that is still
  [unfinished](apply.md), unless `--operation` names it. It names each
  operation that it left out, with the reason and the size. That does not
  change the exit code. It MUST lose no event that another command writes at
  the same time.
- **STATE-124** Before `logs delete` removes a log or a retained output, it
  MUST record in that operation what goes, when and by which account;
  `operation show` prints it. Its own events in the activity log (STATE-120)
  MUST hold the flags, the number of operations and the freed bytes, and MUST
  stay when the command deletes from that same log. When it was cut, the same
  command finishes the work.

The operator chooses the policy, and Bootwright never runs one by itself. For
a standing policy, a timer or a cron job of the controller runs the command.
This one keeps 90 days, and always the last ten operations:

```text
bootwright logs delete --context prod --older-than 90d --keep-last 10 --yes
```

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `state.no-output` | refused | STATE-41, STATE-80 | Find the attempts with `bootwright operation show --id <operation-id>`, then name one that kept an output. A deleted log or output does not come back; the operation record still has each outcome. |
