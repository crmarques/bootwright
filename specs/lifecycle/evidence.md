# Evidence

- **Area:** `safety` (rules `SAFETY-n`, codes `safety.*`)
- **Owns:** Unfinished work, the identity of a worker, when an attempt counts
  as stopped, the fencing file, the form of a protected file, identities that
  are learned during a run
- **Related:** [safety](safety.md), [consent](consent.md), [plan](plan.md),
  [apply](apply.md), [protocol](../core/protocol.md)

## Model

An attempt that did not end cleanly ([PLAN-16](plan.md)) may still work. It
must stop before the step may act again.

| Concept | Meaning |
| --- | --- |
| worker | The Bootwright process that dispatched an attempt, and every process on the controller that it started for it: playbooks, their forks, SSH clients and tools. |
| remote side | The native job, queued work and remote processes that the attempt started elsewhere. |
| process namespace | A process table of its own, which the kernel gives to a group of processes. When its first process ends, the kernel ends all others in it. No process leaves it. |

| Side | Who says that it stopped |
| --- | --- |
| Worker | Bootwright (SAFETY-61). |
| Remote side | The observation of the step, when the implementation declares that its observation shows it. Otherwise the operator confirms it (SAFETY-56). |

Work that a daemon runs on request, such as a virtual machine, a container or
a system service, never belongs to the namespace. Only the observation covers
it.

### Protected files

Bootwright reads two kinds of root-owned files under `/etc/bootwright` as the
word of somebody else than the operator.

| File | What it says | When it is needed |
| --- | --- | --- |
| `fenced/<context-id>/<subject>.json` | Another writer, which could still be alive, is cut off. | Only after the loss of a controller or of an active hub (SAFETY-79). |
| `approvals/<context-id>/<acceptance-id>.json` | A second person approved this plan. | Only where the environment asks for it ([consent](consent.md#second-approver)). |

Every other fact is observed, or is a [confirmation](consent.md) in the plan.

## Rules

### Checks of a protected file

- **SAFETY-49** Bootwright MUST use a protected file only when all of these
  hold. A file that fails a check counts as missing.

  - It is a regular file of at most 1 MiB, owned by root, with no group or
    other write permission.
  - No component of its path is a symbolic link.
  - Every parent directory is owned by root, with no group or other write
    permission.
  - It decodes as one JSON object with no unknown member and no trailing
    data.

- **SAFETY-50** Bootwright MUST admit a protected file only when all of these
  hold:

  - `context` is the context id.
  - Its subject fields match the exact subject that Bootwright is about to
    act on.
  - `checked` and `expires` are RFC 3339 times. `checked` is not in the
    future, and the current time is before `expires`.
  - `expires` is at most 24 hours after `checked`.

- **SAFETY-51** `expires` MUST limit admission only. Every later check of the
  file in the same operation MUST find the same SHA-256 of its bytes as at
  admission, never only the same decoded fields. A missing or changed file
  stops progress with the diagnostic of the file. An expiry after admission
  does not.
- **SAFETY-52** Bootwright MUST NOT read a secret value from a protected
  file. A credential that a check needs comes from the
  [keyring](../trust/secrets.md).
- **SAFETY-53** Bootwright MUST present a protected file as the word of its
  author, never as a native observation.
- **SAFETY-54** Bootwright MUST apply the file and path checks of SAFETY-49 to
  the administrator inputs `/etc/bootwright/tools.json` and
  `/etc/bootwright/trust/signers/*` ([downloads](../infra/downloads.md)), and
  `/etc/bootwright/trust/rpm/*` ([trust](../trust/trust.md)). These inputs have
  no `context`, no subject fields and no expiry, and a key file there is not
  JSON.

Root on the controller can write these files. So Bootwright can, and each call
with the right `root` (PROTOCOL-12). Bootwright does not enforce that their
author is independent of the operator (DEC-30).

### Fencing

Two writers with authority at the same time destroy data, and no observation
from this side shows that the other one is dead. So this one fact needs more
than the operator's word.

- **SAFETY-79** Bootwright MUST admit the [fencing file](#fencing-file) of a
  subject before the first effect that relies on the end of its former writer:

  | Subject | Former writer | Before |
  | --- | --- | --- |
  | `controller` | The controller that held this context | Any contact with a target after `recovery restore` (STATE-74), and `recovery reconstruct` (STATE-66). |
  | `git-<name>` | The lost Git server of that name, with every writer to it | The create-only pass of a recovery (STATE-75). |
  | `fleet-<name>` | A former active hub of that Fleet | The first write to a new active hub (FLEET-11), or a delivery while that former hub does not answer (FLEET-21). |

  Without it, Bootwright blocks (`safety.fencing-required`) and names the path
  and every value that the file must hold.
- **SAFETY-84** Bootwright MUST record the admission of a fencing file with
  its subject, `former`, `successor` and SHA-256. A later command for the same
  `former` and `successor` rests on that record and MUST NOT ask for a new
  file. Another successor needs a new one. The record ends when its `former`
  is admitted as a writer again.
- **SAFETY-80** Bootwright MUST NOT take an acceptance, a confirmation, a
  timeout, a changed declaration or a server that does not answer as proof of
  fencing.
- **SAFETY-81** The acceptance id MUST cover the digest of the admitted
  fencing file (SAFETY-19). The command that admitted it MUST check the file
  again (SAFETY-51) before each Git publication and right before it ends the
  freeze or the move that needed it. A later command checks the record of
  SAFETY-84 instead.

Bootwright fences nothing itself. The file permits no promotion and no change
of owner.

### Record before the effect

- **SAFETY-40** Before every effect, Bootwright MUST record the exact
  [intent](plan.md), including the identity of each disk that the effect
  writes. If the effect cannot be proved afterwards, its state stays
  `unknown`.
- **SAFETY-55** Before it dispatches a remote write, Bootwright MUST record
  the operation, request, attempt and approval pin of the step.
- **SAFETY-60** Bootwright MUST run each call of an attempt, for an
  implementation or an add-on, in a process namespace of its own, which ends
  with the dispatching process. In the same record it MUST write the identity
  of the worker: the kernel boot id; the process id, start time and user id of
  the dispatching process; and for each call the number of its namespace, with
  the process id and start time of its first process. The call does no work
  before that is saved. If the identity cannot be read, Bootwright MUST NOT
  dispatch.

### Unfinished work

- **SAFETY-39** A step whose last attempt did not end cleanly MUST NOT act
  until its stop is admitted (SAFETY-56) and a fresh observation shows no work
  of that attempt: no open task at the provider, no remote worker. Only these
  may act before: a continuation that a rule names for what was observed, for
  example waiting for that work (OS-70, CLUSTERS-12, MACHINES-97), and a
  removal that ends that work, for example by powering its machines off
  (CLUSTERS-22).
- **SAFETY-61** Bootwright MUST decide whether the worker of a recorded
  attempt stopped by the first row that holds:

  | Finding | Result |
  | --- | --- |
  | The boot id differs from the recorded one. | Stopped, whatever the process table holds. |
  | The dispatching process with the recorded start time still runs, or a process in a recorded namespace whose first process has the recorded start time. | Not stopped. Block the step with `safety.unknown-state`, name each process, leave it alone, and take no confirmation for that attempt. |
  | Bootwright cannot read the namespace of a process of the recorded user, or of any process while it does not run as root. | Not proved. Only a confirmation can admit the stop. |
  | None of these runs any more. | Stopped. |

- **SAFETY-67** A stopped worker MUST admit the stop by itself only when each
  changing call that the attempt began fits a row of this table. In any other
  case, only a confirmation admits it.

  | The call | Why |
  | --- | --- |
  | Its record says that it ended `completed`, or `refused` without a `prepared`. | Nothing of the call is open. What it started, such as an installer, is for the observation of the step (OS-70, CLUSTERS-12, MACHINES-97). |
  | Is an operation that its own implementation lists in `provesStop`, or a step of an add-on with `provesStop: true`. Bootwright reads that from the package that ran the attempt, never from a newer one. | It leaves no work outside the controller, or `observe` shows that work. |

- **SAFETY-56** When the last attempt of a step that dispatched a remote write
  did not end cleanly, Bootwright MUST NOT act on the step until it admits the
  stop of that attempt: by SAFETY-61 and SAFETY-67, or by the confirmation
  `attempt-stopped` ([consent](consent.md)). Its subject is the step, the
  operation, the attempt number, each open call and the place where that call
  worked. Without it, the step is blocked with `safety.unknown-state`.
- **SAFETY-62** A block for a stop that is not admitted MUST name what is
  missing:

  | Case | The message names |
  | --- | --- |
  | Processes of SAFETY-61 still run. | Each one with its command name, process group and session, and the command that stops all of them. |
  | No identity is recorded, it cannot be checked, or SAFETY-67 does not admit the stop. | Each call that admits no stop, the place where it worked, how the vendor shows running work there, and that the next plan asks for the confirmation. |

  Its next command MUST be the one that the operator ran.
- **SAFETY-63** When an effect fails and the observation after it does not
  show that it stopped, the message MUST give the cause of the effect itself
  ([OUTPUT-33](../cli/output.md)), with its code when it has one. The next
  command then reports the block of SAFETY-62.
- **SAFETY-57** An admitted stop MUST be necessary and never sufficient. After
  it, a fresh native observation still decides whether the step may act
  (SAFETY-39, SAFETY-43). It gives no ownership and no permission to erase. A
  stop that is admitted for a removal leaves the recorded provisioning attempt
  intact.
- **SAFETY-41** A clean-up of half-done work MUST touch only what its intent
  record names.
- **SAFETY-43** Bootwright MUST end an `unknown` state only with an
  observation that gives an answer, never because of time, an acceptance or a
  new Bootwright build.

### Identities first learned during execution

- **SAFETY-44** If an existing target cannot be identified read-only,
  Bootwright MUST block the writes that depend on it. Where discovery needs a
  boot from a medium, the plan holds it as a step that these writes need
  ([machines](../infra/machines.md)); a preview cannot start it. Where the
  approval named exact identities, the discovered target MUST match them
  exactly, or the writes stay blocked. Where it named only a selection rule,
  the operator reviews the discovered identities before the writes.
- **SAFETY-45** Only for a new resource in the same plan, Bootwright MUST bind
  consent to its exact creation request, proved parent, generation, native
  location and intended dependent effects, and show that its new id is
  pending. Before first use, it MUST verify and save the receipt of the
  provider and link the new identity to that request. A new disk needs proof
  that its media is unused. SAFETY-6 is checked again at the write. A matching
  name never permits the use of an existing resource.
- **SAFETY-46** After an interruption, Bootwright MUST recover the same
  verified mapping or stop with `safety.unknown-state`. A changed target needs
  new consent. A verified receipt that completes the exact accepted request
  leaves the acceptance id unchanged.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `safety.unknown-state` | blocked | SAFETY-3, SAFETY-39, SAFETY-46, SAFETY-56, SAFETY-61, SAFETY-62, SAFETY-64, ARCHITECTURE-14, DATAFLOW-4: an observation gave no answer, a `provided` Machine is recorded without its hardware claim, or the stop of an unfinished attempt is not admitted. | Restore access to the hardware controller, API or host that the message names, then run the same command again. When it names processes of the attempt that still run, wait for them to end, or stop them by their process ids. When it asks whether the attempt stopped, check the named place, then run the command again and accept the plan with that confirmation. After you confirm that the thing is gone for good, run `bootwright forget --kind <K> --name <n>`, which also works after an unfinished operation (DESTROY-55). |
| `safety.isolation-required` | blocked | MACHINES-59, MACHINES-60, MACHINES-65, DESTROY-46: disk identity, permission to overwrite, a blank disk or the end of a forgotten thing could not be verified, or MACHINES-98: the disk holds a system of Bootwright. | Verify what the message names. For a disk: keep it, declare `onInstall: overwrite`, or replace it. For a disk with an owner mark: when that system is still wanted, start it, or remove the Machine here; else run the command again and accept the `data-loss` effect that now names it. For a forgotten thing: prove it absent, then run the command again. |
| `safety.fencing-required` | blocked | SAFETY-79, SAFETY-80, SAFETY-81: another writer may still be alive, and the fencing file is missing, expired, changed or for another subject. | Cut the named writer off with the means of its vendor and check it. Then the controller administrator writes the file at the named path with the named values. Run the same command again. |

## Fields

### Fencing file

`/etc/bootwright/fenced/<context-id>/<subject>.json` (SAFETY-79). The message
and `recovery status` show every value except `mode`, `report` and the times.

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `subject` | `controller`, `git-<name>` or `fleet-<name>`, as in the file name. |
| `former` | The writer that is cut off: the controller or the server that the point or the record names, or the recorded cluster ID of the former hub. |
| `successor` | What may write now: the activation id of the restore (STATE-101), the id of the recorded loss of the Git server (GIT-64), or the cluster ID of the new active hub. For a reconstruction, the name of the new context. |
| `mode` | `fenced`, or `isolated-rehearsal` when every route to production is closed instead. |
| `report` | Identifier of the isolation report, for people. Not empty. |
| `checked`, `expires` | RFC 3339 times, at most 24 hours apart. `checked` is not before the activation or the recorded loss. |
