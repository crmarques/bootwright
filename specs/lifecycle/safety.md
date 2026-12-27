# Safety

- **Area:** `safety` (rules `SAFETY-n`, codes `safety.*`)
- **Owns:** Ownership, machine and disk identity, power, consent
- **Related:** [build](build.md), [destroy](destroy.md),
  [disks](../infra/disks.md), [machines](../infra/machines.md)

## Model

Four checks protect real things. Every implementation follows them.

| Check | In short |
| --- | --- |
| Ownership | Change or remove only what carries the mark of this context, or what its record names. |
| Answer | No answer is never "absent". |
| Identity | Right before a disk is written, the machine and the disk are the declared ones. |
| Consent | The operator saw what will be lost, and typed the name of the context. |

`read` gives one of five answers.

| Answer | Meaning | What follows |
| --- | --- | --- |
| `absent` | Proof that the thing does not exist. | It can be created. |
| `present` | It exists, carries the mark and is complete. | It is `done` when its real values are as declared (CALLS-4). `capture` shows the others. |
| `partial` | It exists and carries the mark, but is not complete. | It is started again. |
| `foreign` | Something with this name or in this place exists without the mark. | Nothing. It is reported. |
| `unknown` | No answer, or one that makes no sense. | Nothing. It is reported. |

### The mark

The **owner mark** is the id of the context and the name of the object. Each
implementation says in its README where it writes the mark: a label, a tag, a
file. What cannot carry one is proved by the native id in the record.

A physical machine is never owned. It is declared and identified. Bootwright owns
the system that it installs there.

## Rules

### Ownership

- **SAFETY-1** Bootwright MUST change or remove a thing only when a `read` right
  before the effect shows the mark of this context, or the native id of its record.
  A name, a place or an address is no proof.
- **SAFETY-7** When Bootwright creates a thing that can carry a mark, it MUST set
  the mark in the creating call, or else in the next one.
- **SAFETY-2** A thing that is there without the mark MUST be reported as
  `foreign` (`safety.foreign`) and MUST NOT be changed, removed or recorded.
- **SAFETY-3** A connection that fails, a time limit, a refused login or an answer
  that makes no sense MUST give `unknown` (`safety.unknown`), never `absent`.
- **SAFETY-83** A thing that carries the mark of this context and has no record MUST
  be reported as `foreign` too. The message says that a former export of this
  context may know it. Three things are taken up again: the place of a
  `GitServer` with the projects in it, because `destroy` leaves them (GIT-97) and GIT-91
  protects the content; what a `secrets` step of a workload wrote, because it is on every
  member of its group (GROUPS-7); and what `context take` proves (CONTEXT-21).

### Machines and disks

- **SAFETY-12** Bootwright MUST refuse an input that names one physical machine,
  one MAC address or one disk twice, and an input that names a physical
  machine that another context on this controller, or another Machine of this context,
  has recorded, by one of its MAC addresses or by its native id (`safety.duplicate`). It
  MUST read these records again
  right before each start of the machine, when its own record already names it. So of two
  contexts that begin at the same moment, at least one stops. It MUST also read them
  before it removes a machine or a member of a cluster. The way out is then `forget`.
- **SAFETY-16** Before the first effect on a physical machine, Bootwright MUST read
  its MAC addresses through its hardware controller. They MUST equal the declared
  ones. Another one is `safety.identity`, and one that is only missing is
  `safety.unknown`. The system UUID that is read then goes into the record. Every
  later contact compares both, and each insert of a medium and each power action does
  so right before it. [hardware]
- **SAFETY-6** Before the first write to a disk, a program of Bootwright MUST prove
  on the machine itself the UUID and all MAC addresses of the machine, and the
  serial number or WWN and the exact size of each disk that it will write. It
  proves all of them before it writes the first. When one differs, it writes nothing
  and stops. [hardware]
- **SAFETY-89** The installer of a cluster offers no such place, and it may write
  every disk of the machine. So a physical machine with `os.clusterInstalled` MUST
  say `onInstall: overwrite`, and its root disk goes to the installer by serial
  number or WWN. The consent then names every disk of this machine as lost, declared
  or not. [hardware]
- **SAFETY-17** A disk MUST be named only by serial number or WWN, together with its
  size, or by its path below `/dev/disk/by-id/`. A name such as `/dev/sdb` never
  selects a disk.
- **SAFETY-84** A disk that holds a partition table, a file system or another
  signature MUST NOT be written (`safety.disk-not-empty`), unless one of these holds:

  - Its Machine says `onInstall: overwrite`.
  - The disk itself carries the mark of an earlier try of this context (DISKS-14).
  - The record of a storage cluster names it, its member was just proved ours, and the
    disk still shows this cluster or an installation of it that had just begun.

  A record alone proves nothing about a machine that others can have used since.

### Power

- **SAFETY-26** A machine whose system Bootwright did not install MUST be off before
  Bootwright starts it from a medium. When it is on, the unit fails
  (`safety.machine-on`) and names the command `machine power`. This holds also with
  `onInstall: overwrite`.
- **SAFETY-28** Bootwright MUST NOT power off, install or clear a machine that
  others provide, or the controller itself.

### Consent

- **SAFETY-85** Before its first effect, a command that changes something MUST show
  what it will do and ask for `yes`. `--yes` answers it. The tag of a state in the input
  repository (CONTEXT-11) is no such effect.
- **SAFETY-86** A command that can lose data MUST list what is lost, and ask for the
  name of the context instead. `--confirm <context>` answers it. `--yes` does not.
  A `--confirm` with another name is refused, also when nothing gets lost.
  This is so for each disk that is written, each installed system, cluster or storage
  that is removed, also to start it again, and each deletion of a context.
- **SAFETY-87** Without a terminal and without the needed flag, the command MUST
  refuse before any effect (`safety.no-consent`).
- **SAFETY-88** When what was shown changed until the effect, the command MUST stop
  and show it again on the next run (`safety.no-consent`). Right before `apply` starts a
  unit again, it MUST check that the question said so and named all that gets lost with
  it.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `safety.foreign` | SAFETY-2, SAFETY-83 | Declare another name or place. Only the owner of the thing removes it, when nobody needs it. |
| `safety.unknown` | SAFETY-3 | Make the named thing reachable, then run the command again. |
| `safety.identity` | SAFETY-16, SAFETY-6 | Compare the declared MAC addresses, serial number, WWN and size with `bootwright machine inspect`. |
| `safety.duplicate` | SAFETY-12 | Declare each thing once. When it goes from the other context to this one, run `bootwright forget` there if it is in use, and `destroy` only if nobody needs it. |
| `safety.disk-not-empty` | SAFETY-84 | Check the named disk. When nobody needs its content: before the machine is installed, name the disk and set `onInstall: overwrite`; later, clear it by hand. |
| `safety.whole-machine` | SAFETY-89 | Check that no disk of the machine holds anything of value, then set `onInstall: overwrite`. |
| `safety.machine-on` | SAFETY-26, MACHINES-106 | Look what runs on the machine. When others use it now, run `bootwright forget`. When nobody needs it, shut the machine down, or run `bootwright machine power --name <m> --off`. |
| `safety.no-consent` | SAFETY-87, SAFETY-88 | Add `--yes`, or `--confirm <context>` where data is lost. When the message says that something changed, run the command again. |
