# Output and diagnostics: scenarios

Rules: [output](output.md).

### OUTPUT-S1 An apply that finishes

Proves: OUTPUT-1, OUTPUT-6, OUTPUT-9, OUTPUT-10.

- Given a context `prod` where the binding `ingress` is new for the clusters
  `east`, `west` and `hub`
- When the operator runs `bootwright apply` and answers the question
- Then standard output shows the plan, the progress and one result line per
  cluster, each `done`
- And the question appears on standard error, between the plan and the progress
- And the last part is `Next` with `none`, and the exit code is 0

### OUTPUT-S2 The Git server does not answer

Proves: OUTPUT-2, OUTPUT-3, OUTPUT-12, OUTPUT-21.

- Given a Git server `git` that does not answer
- When the operator runs `bootwright apply --yes -o json`
- Then standard output holds one document with `ok: false` and `exitCode: 4`
- And the objects whose steps need the server have the outcome `waiting`
- And the only command in `next` for `apply.waiting-for-git` is
  `bootwright apply --context prod`
- And standard error is empty, and the process exits with 4

### OUTPUT-S3 A refused input file

Proves: OUTPUT-8, OUTPUT-18, OUTPUT-19, OUTPUT-20, OUTPUT-22, OUTPUT-24.

- Given an input file `addon-bindings/ingress.yaml` in commit `7f3a2c1` with an
  unknown field on line 14
- When the operator runs `bootwright apply`
- Then Bootwright prints no plan, no progress and no result
- And standard error shows `input.invalid` with the repository `blueprint`, the
  commit, the file, the line and the field
- And the exit code is 3
- When the same file is checked with `validate --from-dir <dir>` in JSON or
  YAML
- Then the diagnostic keeps class `refused`, and `source` names the folder,
  file, line and field without an invented commit
- And `next` lists a safe validation command for the corrected folder

### OUTPUT-S4 A failed step beside waiting steps

Proves: OUTPUT-11, OUTPUT-13, OUTPUT-19.

- Given an apply where the step `instance` of the add-on run `storage` on
  `east` fails, and the steps of `ingress` on `east` wait for the Git server
- When the operation ends
- Then `east` has the outcome `failed`
- And the diagnostic `apply.step-failed` names `KubernetesCluster/east`, the
  binding `storage` and the step `instance`, with a `next`
- And the exit code is 1, not 4

### OUTPUT-S5 A step with an unknown outcome

Proves: OUTPUT-15, OUTPUT-16, OUTPUT-21.

- Given an apply where the install of `west` passes its time limit while the
  installer may still work
- When the operation ends
- Then `west` has the outcome `unknown`, with the diagnostic
  `safety.unknown-state`
- And the next command is `bootwright apply --context prod`
- And the exit code is 1

### OUTPUT-S6 A destroy with `--dry-run` and a sensitive effect

Proves: OUTPUT-7.

- Given the `DemoVolume` `data` of `store`
- When the operator runs
  `bootwright destroy --kind DemoVolume --name data --dry-run`
- Then the plan marks the removal as `data-loss`, with the volume and the
  native identity of `store`
- And the output shows the acceptance id and says that nothing changed
- And there is no progress and no result, and the exit code is 0

### OUTPUT-S7 A vendor message with control characters

Proves: OUTPUT-23, OUTPUT-26.

- Given an apply where a step of the add-on run `storage` on `hub` fails, and
  the vendor tool's message holds a newline and an escape character
- When Bootwright prints the diagnostic
- Then the code is `apply.step-failed`
- And the message shows `\n` and `\u001b` in place of those characters

### OUTPUT-S8 An interrupted apply

Proves: OUTPUT-13, OUTPUT-17.

- Given an apply that installs `east` and `west`
- When the operator interrupts it while both installs work
- Then the result shows `east` and `west` with the outcome `unknown`
- And the next command is `bootwright apply --context prod`
- And the exit code is 130, not 1

### OUTPUT-S9 A defect beside a waiting step

Proves: OUTPUT-13, OUTPUT-14, OUTPUT-15.

- Given an apply where the steps of `ingress` on `east` wait for the Git
  server, a `note` is raised for `hub`, and Bootwright then reaches a state
  that its design excludes
- When the operation ends
- Then the diagnostics hold `apply.waiting-for-git`, the note and `cli.defect`
  with the operation id
- And the exit code is 70, not 4 or 1, and the note changes nothing

### OUTPUT-S10 Progress for a pipeline

Proves: OUTPUT-2, OUTPUT-29.

- Given an `apply --yes -o json` that runs for hours as operation `op-41`
- When a pipeline runs `bootwright logs --operation op-41 --follow -o json`
- Then standard output gets one JSON line for each step event of `op-41`, as it
  happens, and then one final document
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
- When the same pipeline passes the right id and a step later loses its
  hardware controller after the install started
- Then `safety.unknown-state` has class `blocked` and the exit code is 1

### OUTPUT-S12 Switch from summary to details

Proves: OUTPUT-5, OUTPUT-26, OUTPUT-30.

- Given two declared credentials, one missing and one expiring soon
- When the operator runs `bootwright secret list` with room for the table
- Then both statuses and the expiry warning appear in the table
- And with `--detailed`, each credential has a separate block with part names
  and an expiry time where known, even on a wide terminal
- And with `-o json` or `-o yaml`, both invocations return the same document
- And with no produced credentials, both views of `secret list --produced`
  show the same empty result

### OUTPUT-S13 Several checks block an apply

Proves: OUTPUT-18, OUTPUT-25, OUTPUT-31.

- Given a service with a foreign owner and two machines whose hardware
  controllers fail TLS verification
- When the operator runs `bootwright apply --yes`
- Then the service keeps its ownership diagnostic and both machines appear with
  the TLS failure
- And no step starts and no provider response or credential appears in the
  output

### OUTPUT-S14 Watch a batch of machine operations

Proves: OUTPUT-7, OUTPUT-8, OUTPUT-32, OUTPUT-41, OUTPUT-43.

- Given a batch of two machines and a slow power change
- When the operator approves the change on a terminal
- Then the active machine and elapsed time update in place
- And one finished action out of two shows 50%, regardless of their order
- And a larger batch on a short terminal keeps the meter visible with the count
  of hidden actions and no wrapped live rows
- And the first result remains visible while the second machine runs
- And redirected text contains readable lines without cursor movement
- And dry runs and structured output contain no progress

### OUTPUT-S15 A failed task names itself

Proves: OUTPUT-33, OUTPUT-47, OUTPUT-48.

- Given an apply where the task `Prove the hostname` of the role `demo_member`
  fails on the inventory host `managed` during the installation of `store`
- When the operation ends
- Then the diagnostic of the step says that the play failed, and names the
  task, the role and the host in `message` and in `details.cause`
- And no secret value and no unescaped control character appears in it
- And when the failed task is an assertion whose message a diagnostic filter
  produced, the cause gives that message
- And a failed assertion whose message templates a variable directly, or a
  failed task under `no_log`, gives only its task, role and host

### OUTPUT-S16 A failed play keeps its redacted output

Proves: OUTPUT-34, OUTPUT-49, SECRETS-1.

- Given an apply where a play prints a value lent to it from the keyring, and
  then a task under `no_log` fails with a message holding another value
- When the step ends
- Then the attempt's output file exists, readable only by root, and holds the
  play's output with `[redacted]` in place of the lent value
- And it holds neither the lent value nor the hidden message, and the failed
  task is named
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

Proves: OUTPUT-33, OUTPUT-37, OUTPUT-40.

- Given an execution that keeps a failed step's second attempt
- When the operator runs another operation and then copies the first failure's
  log commands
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
- And the stop's cause says that the retained output ends with the error, and
  its next command is `bootwright operation resume --context <context>
  --id <operation>`

### OUTPUT-S20 A code of an extension

Proves: OUTPUT-22, OUTPUT-23, OUTPUT-35.

- Given an implementation of `demo` that ends a call with the reason
  `demo.disk-missing`, which its extension lists as class `failed`
- When Bootwright reports the step
- Then the diagnostic has that code and class, and `next` holds a command
- When another call ends with the reason `demo.other`, which no row lists
- Then the step is reported as an unknown error, and `demo.other` is not taken
  as a code
