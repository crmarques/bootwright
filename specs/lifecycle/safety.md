# Safety

- **Area:** `safety` (rules `SAFETY-n`, codes `safety.*`)
- **Owns:** Ownership proof, taking back, claims, disk identity, power, the
  controller, holds
- **Related:** [consent](consent.md), [evidence](evidence.md),
  [plan](plan.md), [destroy](destroy.md),
  [interfaces](../core/interfaces.md), [machines](../infra/machines.md)

## Model

Four checks protect a real target. Everything else in the area `safety`
follows from them.

| Check | In short |
| --- | --- |
| Ownership | Change or remove only what this context proves that it owns. |
| Answer | No answer is never "absent". Nothing acts on `unknown`. |
| Identity | Right before a write, the machine and the disk are the recorded ones. |
| Acceptance | One id accepts exactly the plan that was shown ([consent](consent.md)). |

| Concept | Meaning |
| --- | --- |
| context id | A random id (`ctx-` and 32 hex digits) that `context init` makes. It is never in Git. |
| owner mark | The context id and the creating operation, put on a native object when Bootwright creates it. |
| claim | A record in the area that all contexts on the controller share: one context drives one physical machine, through its hardware controller or over SSH as a `provided` Machine. |
| hold | A record that one command works on one object now. |
| intent record | A durable record, written before every effect, of the request and of everything that the effect touches. |

A lab context may use a clone of the production `blueprint` with the same
names. It has another context id, so it never owns what production built.

### Ownership proof

An implementation reports the native identity and the owner mark that it
read. Only the core decides ownership from them (INTERFACES-7). Each
domain and extension spec has one row for each of its native objects, which
follows this table.

| Native object | Proof | What absent means |
| --- | --- | --- |
| A thing that can carry a mark: a virtual machine, an installed system, a cluster or an object in it, a hand-off object, a placed Secret | The owner mark with this context id, and the matching recorded native id. Without a record, [take it back](#taking-back) first. After an interrupted creation, the proof of SAFETY-59. | The vendor tool answers that no thing with the recorded native id exists. Without a record: none with the expected name or place. |
| A thing that cannot carry a mark, for example a registration or a user account | The native id that Bootwright recorded when it created the thing. | The vendor tool answers that this id does not exist. |
| A thing that a playbook creates outside a cluster | The mark that the playbook sets from `bw.addonRun.id` ([packages](../gitops/packages.md)). | The read-only observer of the package proves absence (PACKAGES-19). Without that proof the answer is `unknown`. |
| A Kubernetes resource of a step folder | Before transfer: a recorded creation with the same cluster id and resource UID. After transfer: [engine evidence](../gitops/engine.md), and removal needs explicit [retirement](destroy.md). | A successful lookup in the verified cluster finds no such resource. Another UID is a conflict. |
| A physical machine | Never owned. It is declared, identified by the hardware identity read at the first contact, and claimed. Bootwright owns the system that it installs there. | Never absent. After its system is removed, the claim is dropped and the machine stays. |
| A `provided` Machine | Never owned. Bootwright reaches it, claims the server behind an SSH login (SAFETY-58) and runs add-ons on it. | Never absent. Bootwright drops only its own records and its claim. |

An object that Bootwright updated but did not create is never deleted, only
reported. Owning a cluster gives no right over a single object in it.

## Rules

### Ownership

- **SAFETY-1** Bootwright MUST change or remove a native object only when the
  observation right before the effect shows that its ownership proof holds. A
  name, a place or an address never counts as proof.
- **SAFETY-7** When Bootwright creates a native object that it will own and
  that can carry a mark, it MUST set the owner mark in the creating call.
  Where the vendor tool cannot do that, it MUST set the mark in its next call
  on the object, before it records the step `done`.
- **SAFETY-59** An interruption at any point of such a creation MUST leave
  the object absent or provably this context's. The proof is the owner mark
  that the creating call set. Where the vendor tool cannot set it in that
  call, the proof is a native id that the intent record (PLAN-11) held before
  the call. The next observation never answers `foreign` for such an object.
- **SAFETY-2** When an observation finds a native object with the expected
  name or place whose ownership proof does not hold, Bootwright MUST report
  it as `foreign` and MUST NOT change it, remove it or record it as its own.
- **SAFETY-3** When an observation gives no answer (no connection, a timeout,
  no permission, or an answer that makes no sense), Bootwright MUST treat the
  state as `unknown` and MUST NOT treat it as `absent`.
- **SAFETY-8** Bootwright MUST block an object that is `foreign` or
  `unknown`. [Plan](plan.md) stops what needs it.

A thing with this context's mark but another native id than its record is
`foreign`, except under SAFETY-82. Example: a clone of an owned virtual
machine.

### Taking back

To take back is to record again a thing that has this context's mark and no
record. Such things exist after `recovery restore`: what was made after the
backup ([recovery](recovery.md)).

- **SAFETY-9** When an observation finds a thing that has this context's owner
  mark and no record, Bootwright MUST verify its native identity and its
  origin before it proposes a `trust` effect to take it back. It MUST exclude
  transferred and detached objects. A conflicting identity stays `foreign`.
- **SAFETY-82** A record can be older than the platform, for example after a
  restore. When the recorded native id is proved absent, and the observation
  names exactly one other thing (`others`) with this context's owner mark for
  that object, the operation in that mark MUST decide:

  | The operation | Bootwright |
  | --- | --- |
  | Is the unfinished attempt of this step. | Records the thing as the result of that attempt (SAFETY-59). |
  | Is not in the records. | Offers to take the thing back in place of the recorded one: a `trust` effect that names both ids and the operation. A removal takes nothing back: it blocks with `safety.foreign`, names the thing, and does not record the object as `removed`. |
  | Is any other one. | Blocks with `safety.foreign`. |

  If the recorded thing still exists, or there is more than one other, all
  stay `foreign`.
- **SAFETY-65** Without a record, a `present` answer for a step that creates
  or changes native objects MUST count as `foreign`, unless the
  implementation reports this context's mark and the operation that the mark
  names as the creator.
- **SAFETY-10** While a take back is not accepted, Bootwright MUST NOT change
  or remove the thing.
- **SAFETY-11** When a take back is accepted, Bootwright MUST record the thing
  with its native id before any other effect on it.

A take back is a `record` decision ([plan](plan.md)). Its effect names the
object, its native id, the owner mark and the creating operation, which the
acceptance records as the creator.

### Physical machines and disks

- **SAFETY-12** Before any change, Bootwright MUST refuse a blueprint with a
  duplicate [physical host](../infra/machines.md) identity, more than one
  Machine on one host, or conflicting disk or MAC identities. It MUST resolve
  `hostRef` before it compares Machines.
- **SAFETY-13** Before its first effect on a physical machine, Bootwright MUST
  record a claim on the endpoint of its hardware controller and on its system
  UUID, in the area that all contexts on the controller share. A direct
  action before the install reserves the same hardware until the matching
  `apply` takes the claim or the unused context is deleted. The reservation
  proves no ownership of a system and gives no right to erase.
- **SAFETY-14** If another context on the controller holds a claim on the
  hardware controller endpoint, the system UUID or a MAC address of a
  Machine, Bootwright MUST block that Machine before any effect, power
  commands included. A claim through a hardware controller and a claim over
  SSH conflict in the same way, whichever came first.
- **SAFETY-15** When `destroy` or `forget` drops the records of a physical
  Machine, or of a `provided` Machine reached over SSH, Bootwright MUST
  release its claim.
- **SAFETY-16** Before an effect through the hardware controller of a Machine,
  Bootwright MUST check that it reports the recorded system UUID and MAC set
  or, before the first record, the declared MAC set. [hardware]
- **SAFETY-58** Before the first `apply` effect on a `provided` Machine
  reached over SSH, or on anything that it hosts, Bootwright MUST read over
  that login the permanent MAC address of each network interface that a
  device backs, and the system UUID when the firmware reports a set one. It
  MUST record them as the claim of the Machine in the shared area of
  SAFETY-13 before it records the step, and the claim digest beside the host
  key that identifies the Machine. The read and the claim change nothing on
  the host (DEC-79). [hardware]
- **SAFETY-64** Bootwright MUST block a `provided` Machine reached over SSH in
  these cases:

  | Case | Block |
  | --- | --- |
  | Its `done` record has no claim digest. | `safety.unknown-state`, before any read or effect |
  | The host cannot report its interfaces in full, or reports neither a MAC address nor a UUID. | `safety.unknown-state` |
  | The reading differs from the recorded claim. | `safety.identity-mismatch` |

  `machine enroll` changes only the login and takes no claim. A Machine with
  `access.local` is the controller (SAFETY-30) and takes no claim.
- **SAFETY-6** Before an effect that overwrites or erases a disk, Bootwright
  MUST prove the identity of the machine and of the disk from the recorded
  identifiers. [hardware]

  | Machine | Identifiers |
  | --- | --- |
  | Physical | The system UUID and the full set of MAC addresses, then the serial number or WWN and the size of the disk. |
  | Virtual | The native ids of the machine and of the disk that its [provider](../infra/providers.md) recorded. |

- **SAFETY-17** Bootwright MUST name each target disk to the component that
  writes it only by serial number or WWN, with its size. Where the vendor tool
  takes only a path, it MUST give the stable path made from the serial number
  or WWN (`/dev/disk/by-id/...`), never a kernel name such as `/dev/sdb`, and
  MUST check the size of the disk at that path right before the write.
- **SAFETY-18** If the component that writes a disk finds, right before its
  first write, no disk that matches the given identity, it MUST stop and MUST
  NOT write to any disk. [hardware]

### Power

- **SAFETY-26** Before a step inserts media, writes firmware or boots an
  installer, Bootwright MUST prove that the Machine is off. [hardware]
- **SAFETY-27** In a step, Bootwright MUST NOT power off a Machine unless its
  system was, or may have been, installed by Bootwright (`install`) or the
  installer of its cluster (`clusterInstalled`), Bootwright powered it on for a
  short task (SAFETY-29), or it is a virtual machine that the plan removes.
- **SAFETY-28** Bootwright MUST NOT power off, install, erase or remove a
  `provided` Machine.
- **SAFETY-29** When Bootwright powers on a Machine for a short task, it MUST
  leave the Machine in the power state that it found, or report that the
  Machine stays on.

### The controller

- **SAFETY-30** Bootwright MUST refuse, before any change, a step or a command
  that would install, erase, remove, power, change the media of or reset the
  hardware controller of the controller host. That is the Machine with
  `spec.access.local`.
- **SAFETY-31** Bootwright MUST treat as the controller host also every
  Machine whose recorded or observed system UUID or MAC address equals one of
  the controller host's own.

### One command at a time on an object

A hold covers the actual resources that a step uses, including those on
another target. Independent work runs at the same time.

- **SAFETY-5** Bootwright MUST NOT let two commands act on the same object at
  the same time. The second command reports the object as busy and never
  waits.
- **SAFETY-32** Every command marked C or S ([commands](../cli/commands.md)),
  except those of SAFETY-34, MUST hold each object that it acts on, from
  before its first effect on that object until its last one ends. Under the
  holds, it MUST check ownership, dependencies and sensitive targets again. A
  changed target makes the accepted effect invalid.
- **SAFETY-33** If another command holds an object, Bootwright MUST block that
  object with `safety.object-busy`. A command that takes the operation hold
  MUST record with it its process id, command, start time and, once known,
  operation id. The refusal MUST name the holding command, its start time and
  its recorded operation id, and point to waiting or to
  `bootwright operation show --id`. If the recorded process no longer runs,
  the refusal MUST say that the holder is stale, and MUST NOT release the
  hold: a worker may keep it.
- **SAFETY-34** Bootwright MUST NOT take a hold for `git update`,
  `secret set`, `secret generate`, `catalog ... add`, `git sync` or the sync
  timer, because they only add input. A running operation keeps the commits
  and Secret versions that it pinned (PLAN-1).
- **SAFETY-35** While an operation runs in the context, Bootwright MUST refuse
  `recovery backup`, `recovery restore`, `context delete`, `git publish`,
  `git import`, `git delete` and `secret rekey`.
- **SAFETY-37** A hold MUST end when its command releases it or, if that
  command is gone, when the last process that the command left behind ends.
- **SAFETY-38** Bootwright MUST serialize the users of a shared hardware
  controller, disk, media slot or mutable credential, also between steps of
  one operation. The key is the shared native identity, even when the users
  have different targets. The hold lasts from the observation until the
  result is verified and recorded.

A definition marks a field that names such a thing with `x-exclusive`
([definitions](../api/definitions.md)). With `exclusive`, an add-on marks an
object input, and an implementation an operation that holds its object.

## Diagnostics

[Evidence](evidence.md#diagnostics) has `safety.unknown-state`,
`safety.isolation-required` and `safety.fencing-required`.
[Consent](consent.md#diagnostics) has the codes of acceptance, confirmation
and approval.

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `safety.context-busy` | refused | SAFETY-35: an operation runs, and this command changes what every operation rests on. Also `controller install` while an operation runs in any context, and any operation, `controller install` or `controller uninstall` while one of these two works. | Wait until `bootwright status` shows no running operation and neither controller command works, then run the command again. |
| `safety.object-busy` | blocked | SAFETY-5, SAFETY-33, STATE-84, CONTROLLER-46, CONTROLLER-48: another command holds the object or a lock of the context, or changed `tools.json` while a `controller trust` question was open. | Wait for the command named in the message to end, or inspect it with `bootwright operation show --id <id>`. The worker of a stale holder still runs: wait for it. Then run the same command again. |
| `safety.claimed-elsewhere` | blocked | SAFETY-14, SAFETY-58: another context on this controller drives the physical machine. | Run `destroy` or `forget` for the Machine in the context that claims it, or remove the Machine from this `blueprint`. |
| `safety.foreign` | blocked | SAFETY-2, SAFETY-65, SAFETY-82: a thing with the expected name exists, and its ownership proof does not hold. | When the message says that the thing carries this context's mark, do not remove it: find out which of the named things is the right one first. When it belongs to a context that is lost, do not remove it either: see [recovery](recovery.md). Otherwise ask its owner to remove it, or change the declared name or place. Then run `bootwright apply` again. |
| `safety.identity-mismatch` | blocked | SAFETY-6, SAFETY-16, SAFETY-18, SAFETY-64: a machine or a disk is not the recorded one. | Check the hardware. Changed network cards of a `provided` Machine: run `bootwright forget` for it, then `bootwright apply`. Replaced disk: declare its new serial number or WWN with `bootwright git update`, then run `bootwright apply`. Replaced machine: follow the replacement path in [destroy](destroy.md). |
| `safety.duplicate-hardware` | refused | SAFETY-12: a duplicate host identity, host claim, MAC address or disk identifier. | Declare each identity once, commit with `bootwright git update`, then run the command again. |
| `safety.machine-on` | blocked | SAFETY-26, SAFETY-27: a step needs a Machine off, or needs the guests on a network or trunk off, and Bootwright may not or could not power them off. | Run `bootwright machine power stop --name <m>` for each named Machine, or power it off by its own means when the message says Bootwright may not. Then run the same command again. |
| `safety.controller-target` | refused | SAFETY-30, SAFETY-31: a step or command would act on the controller host. | Remove the controller from the selection, or correct its Machine. |
| `safety.power-left-on` | note | SAFETY-29: Bootwright could not put a Machine back in the power state it found. | Power the Machine off by its own means if it must be off. |
