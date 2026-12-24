# Interrupted and failed installs

- **Area:** `os` (rules `OS-n`, codes `os.*`)
- **Owns:** What happens when an operating system install refuses, is
  interrupted or fails: the records, the continuation and the report
- **Related:** [os](os.md), [disks](disks.md),
  [evidence](../lifecycle/evidence.md), [apply](../lifecycle/apply.md)

## Model

An install writes a disk and runs for a long time outside Bootwright, so the
absence of an answer proves nothing. Bootwright keeps records of each part and
continues from what it observes.

| What happened | Record | The next `apply` |
| --- | --- | --- |
| The install refused before it started anything. | `failed`, `os.install-refused` | Installs, with a new consent. |
| The command ended while the installer worked. | `unknown` | Continues as OS-70 chooses. |
| The installer reported that it stopped. | `failed`, `os.install-failed` | Installs again, with a new consent. |
| The installer gave no end in time. | `unknown`, `os.installer-unfinished` | Continues as OS-70 chooses, or stays blocked. |

The owner mark and the install id are in [os](os.md).

## Rules

### An install that refused

- **OS-73** When an install from a medium, first or continued with `retry`,
  refuses before it publishes or starts anything, Bootwright MUST record the
  step `failed` (`os.install-refused`) if every row of this table holds. The
  next `apply` then continues with `retry` (OS-70), without a confirmation
  (DEC-141, PLAN-81), and shows the `data-loss` effect again.

  | Subject | Condition |
  | --- | --- |
  | Cause | OS-72, missing image tooling, a boot image that changed since the plan, or media trust that MACHINES-76 refuses. The message then has the code of MACHINES-76. |
  | Call | It ended, and the observation after it in the same run found the rows below. |
  | Machine | Off, with no medium inserted. |
  | Content | Nothing is published. Empty parent and scratch folders do not count. |
  | Records | No owner mark is saved or read, and no record of OS-69 exists. |

  Any other refusal, such as one of another continuation, of a clone or a
  seeded image, or one that a later run finds, stays `unknown` (OS-70).

### An interrupted install

The next `apply`, or `operation resume`, continues the same install from what
it observes (DEC-150).

- **OS-69** Bootwright MUST save and flush these records with the step
  (PLAN-76). They hold only for the medium of that attempt.

  | Record | Written |
  | --- | --- |
  | Hand-off: the insertion receipt (MACHINES-78), which holds no URL and no token | Before it calls `boot`. |
  | Start | At the point `inserted` of `boot`: the medium is in, and the machine is about to power on from it. |
  | Power-on | At the point `started`: the provider acknowledged the power-on and reports the machine running from that medium. |

- **OS-70** For an install from a medium that is recorded `unknown` or
  `failed`, the observation MUST choose one continuation from the table
  below, answer `partial` with it and start no installer. Anything that the
  table does not list, except a system of OS-87, MUST stay blocked with
  `safety.unknown-state`, name what was found and give the way on:
  `bootwright machine power stop` when the machine is on, else the command
  that the operator ran (SAFETY-62). A clone or a seeded image is not
  continued, except a clone of PROVIDERS-66 whose owner mark has the recorded
  install id: it takes `installed`, or `answer` while it is on and does not
  answer yet.

  | The observation finds | Continuation | What Bootwright does |
  | --- | --- | --- |
  | The owner mark with this context id and install id answers. | `installed` | Finishes OS-45 on the installed disk. |
  | The install recorded its proved owner mark, and the machine is off. | `proved` | Starts the root disk, reads the mark again and finishes OS-45. |
  | The power-on is recorded, no installer failure is, and this install's medium is inserted; or the machine is off with this medium or none. | `await` | Waits for the installer's power-off, ejects the medium, starts the root disk and finishes OS-45. |
  | The power-on is recorded, the machine is on and no medium is inserted. | `answer` | Waits for the installed system's answer and finishes OS-45. |
  | No host key was saved, or no power-on is recorded and the machine is off, with this medium after a recorded hand-off or with none. | `retry` | Ejects this medium, proves it ejected, makes medium and private files again and installs from the start. |
  | An installer failure is recorded (OS-77) and the machine is off, with this medium or none. | `retry` | The same. The failed installer never starts the root disk. |
  | None of the rows above. The stop of the attempt is admitted (SAFETY-56), the machine is off, no foreign medium is inserted, no foreign mark was read that the effect does not name, and the recorded root disk is proved again (OS-17). | `retry` | The same, as a new `data-loss` effect. |

  A step that is `failed` with `os.install-not-proved` MUST take only
  `installed` or `retry`: a system that did not prove itself once is not
  started again and again.

  So these stay blocked: a foreign mark that the accepted effect does not name
  (MACHINES-98); a foreign medium; a power or media
  state that could not be read; and, until the machine is off, one that is on
  without a recorded power-on or after a recorded failure, and a `proved`
  install that does not answer.

- **OS-79** The observation MUST use only evidence for the frozen request
  digest and address of the install. An inserted medium is this install's own
  only when its `id` is the one of the recorded hand-off.
- **OS-80** Bootwright MUST take only the recorded power-on as proof that the
  installer ran. After a recorded start alone, a machine that is off never
  starts its root disk, and one that is on may be running the installer: it
  stays blocked until it is off. Then `retry` applies.
- **OS-71** `installed`, `proved`, `await` and `answer` MUST use the frozen
  request, approval pin, host key and root disk of the first attempt. `retry`
  starts from the beginning: it MUST take the request of the running command
  (APPLY-7), on the same Machine and root disk. Another declared root disk is
  blocked like any other change of APPLY-7. Bootwright MUST observe the
  machine again right before it acts, and MUST NOT act when that observation
  chooses another continuation. `await` gets the full time limit of the frozen
  request again (OS-47).
- **OS-81** Only `retry` MUST make and publish the medium and the private
  files again. It proves the root disk again, requires the same disk, looks
  for an owner mark on it (MACHINES-98) and shows the `data-loss` effect for
  acceptance. On physical hardware it proves the root disk before it clears
  any data disk, and refuses when its run approved no root disk.

A publication or a request to a provider can outlive the command. So when it
was cut in such a call, or that call was refused after it began, the operator
first confirms that it stopped (SAFETY-56, SAFETY-67). When it was cut while
it only waited for the installer, no changing call is open, and no proof is
needed (SAFETY-67).

### A failed installer

A power-off loses the logs of an installer, so Bootwright reads them first
(DEC-152).

- **OS-75** For each attempt from a medium, Bootwright MUST generate a
  collection key pair, keep the private part as a private file of the step and
  put only the public part into the answers. Before its first
  check, the installer MUST start an evidence endpoint on the install address.
  It admits only that key, only from the IPv4 addresses of the Machine that
  serves the medium, and runs only a fixed read-only report. Without such an
  address there is none. An endpoint that does not start changes nothing else.
- **OS-82** Once the installer has read its answers, it MUST remove its own
  files with secret values, before it installs any package.
- **OS-76** While it waits for the power-off (OS-47), Bootwright MUST read the
  endpoint (`report`) about every 60 seconds, in batch mode, with a 10-second
  connect timeout, no agent, and a bound on time and output. The core opens the
  way through the Machine of the artifact server, so that the connection comes
  from an admitted address. The call gets only the local end of that way and
  the collection key, never the login of that Machine. It trusts the host key
  of the first answer for that attempt only. No answer, or another key, changes
  nothing: the wait goes on.
- **OS-83** Reads of the endpoint MUST NOT extend the wait. They take the
  place of the delay between two reads of the power state, add no such read,
  and never run past the deadline counted from the start of the wait.
- **OS-77** When the report shows that the installer stopped, Bootwright MUST
  do this in order:

  1. Record with the step, and flush, that this installer failed.
  2. Write the report to the [retained output](../cli/output.md) of the step,
     redacted (OS-84).
  3. Power the machine off, then eject the medium.
  4. Withdraw what was published, and delete the files and the collection key
     of the attempt.
  5. Record the step `failed` (`os.install-failed`).

  The next `apply` continues with `retry`, without a confirmation. The failed
  installer may have written the disk.
- **OS-84** In that report Bootwright MUST replace with `[redacted]`, each
  whole line before any cut: every value lent to a call of the attempt, and the
  token of its private path; every run of 64
  hexadecimal characters; every key-shaped run of 48 or more base64 or
  base64url characters; every line of a PEM block; and the value of every line
  that names a passphrase, password, activation key, organization, secret or
  token.
- **OS-85** The cause of `os.install-failed` MUST be labelled as the
  installer's report and name its refusal or exception line. It says that the
  machine is off and the medium ejected only when the provider confirmed
  both. Otherwise it says that Bootwright asked for them.

Nothing proves the endpoint's host key before its first answer. A host that
answers in its place can cause a power-off and a new acceptance, and can put
text into the output and the cause: read the report before you follow it. An
installer that stops without a report ends at the time limit.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `os.installer-unfinished` | blocked | OS-47, OS-60, OS-70, OS-74 | Read the message on the console. If the installer still works, run `bootwright operation resume --context <context> --id <operation>`, which waits again. Otherwise fix the cause, run `bootwright machine power stop --name <m>`, with `--hard` if needed, and resume: it starts the root disk, and fails without the owner mark. A new install needs proof of the disk state (OS-60). |
| `os.install-refused` | failed | OS-72, OS-73 | Fix what the cause names: the crypto policy or key type, missing image tooling (`bootwright controller install`), or a changed boot image. Then run `bootwright apply`. |
| `os.install-failed` | failed | OS-77 | Read the report with `bootwright logs --context <context> --operation <operation> --raw --step Machine/<m>`, fix what it names, then run `bootwright apply`. It installs again after the `data-loss` acceptance. |
