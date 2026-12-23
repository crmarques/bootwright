# Disks

- **Area:** `machines` (rules `MACHINES-n`, codes `machines.*`)
- **Owns:** The disks of a machine: which are declared, how an empty physical
  host lists them, who may write the root disk, and the erase
- **Related:** [machines](machines.md), [os](os.md),
  [safety](../lifecycle/safety.md), [evidence](../lifecycle/evidence.md)

## Model

A disk is known by its serial number or WWN, never by a device path. A disk
moves through these questions, and each has one answer:

| Question | Answer |
| --- | --- |
| Which disk is the root disk? | An explicit identity, or `discover` with one match. |
| Which disks does the empty host have? | The provider's inventory, or a RAM-only medium that lists them. |
| May the installer write the root disk? | It is blank, or `onInstall: overwrite` permits it. |
| What happens to a data disk at the install? | Nothing, or `onInstall: metadataClear`. |
| What happens to a disk when the Machine is removed? | Nothing, or its `onRemoval`. |

## Rules

### Declared disks

No field takes a device path. A disk that is not listed is never touched. Each
disk that an install overwrites or clears, or that an erase names, is its own
`data-loss` effect, named as [SAFETY-6](../lifecycle/safety.md) states.

- **MACHINES-24** For `install` and `clusterInstalled`, `rootDisk` of a
  physical Machine MUST have either `discover` or an explicit identity: a WWN,
  or a serial number with the exact size. `discover` excludes all three fields.
  Every declared field must match.
- **MACHINES-25** Bootwright MUST refuse a data disk whose `onInstall` and
  `onRemoval` are both `retain` and that no other object names.
- **MACHINES-26** Bootwright MUST refuse a data disk whose serial number or WWN
  is also that of the root disk or of another entry. The serial number is the
  key of the list; the order means nothing.
- **MACHINES-27** Bootwright MUST refuse `onInstall: metadataClear` on a
  Machine that is not `install`.
- **MACHINES-28** Bootwright MUST refuse an erasing `onRemoval` unless the
  Machine is physical, has `install` or `clusterInstalled`, and its
  `bmc.tls.verification` is not `unverified`.
- **MACHINES-29** Bootwright MUST refuse a physical `clusterInstalled` Machine
  without `maintenanceOSRef` when it has an erasing `onRemoval`,
  `rootDisk.discover`, or a root disk with `onInstall: requireBlank`, and a
  `MachineOS` without `image` in that field.
- **MACHINES-30** Bootwright MUST clear each data disk with
  `onInstall: metadataClear`, read-back included, after the proof of SAFETY-6
  and before the installer writes the root disk. The approval names this exact
  set apart from the root disk and from later uses. Only the first attempt of
  an installation clears; nothing repeats it.

### Disk inventory

The disks of an empty physical machine come from the `inventory` operation of
its provider, or from a RAM-only medium that lists them (the flow "Disks of an
empty physical host" in [interfaces](../core/interfaces.md#flows)).

- **MACHINES-31** For `rootDisk.discover`, Bootwright MUST select exactly one
  fixed whole disk that satisfies `match` and has a unique serial number or
  WWN, and record its serial number, WWN and size.
- **MACHINES-32** If none or more than one disk matches, Bootwright MUST block
  the Machine (`machines.disk-ambiguous`) and MUST NOT pick one.
- **MACHINES-34** After a root disk is recorded, Bootwright MUST install only
  on that disk, also when a later discovery selects another one.
- **MACHINES-33** The inventory of the provider is a shortcut. If it does not
  prove every declared disk, Bootwright MUST take the disks from the RAM-only
  medium, after [SAFETY-26](../lifecycle/safety.md) proved the machine off.
  Without that medium or the permission to boot it, discovery is refused
  (`machines.discovery-unavailable`).
- **MACHINES-84** A missing or unrecognized value in the provider's inventory
  MUST lead to the RAM-only medium, never to a refusal. Only a positive
  contradiction refuses before a boot: a disk that is removable, remote,
  failing, a spare or part of another machine. Every readable disk is checked
  for one, also after a gap. The message names the evidence in fixed words,
  never a raw controller value.
- **MACHINES-35** Bootwright MUST NOT boot the inventory medium on a Machine
  whose system is recorded as installed, or whose installation, or a step that
  needs it, has started.
- **MACHINES-79** For a physical Machine with `rootDisk.onInstall: overwrite`,
  the inventory MUST be a step of its own, `Machine/<name>/inventory`. It
  needs the image step and the `ArtifactServer` of the `MachineOS` of its
  medium (MACHINES-48), and the Machine's own inputs. For a member of
  a cluster it also waits for what the install of that cluster needs beside
  its Machines, except what itself waits for this Machine, so that the report
  is still fresh (MACHINES-87). The
  installation needs it. When it runs, it skips the boot for a complete
  provider inventory, a fresh report for this request or a Machine of
  MACHINES-35.
- **MACHINES-80** A preview MUST list that step with its effects: boot the
  medium, power off, eject. Only an accepted step boots.
- **MACHINES-85** On a machine that is on, the inventory step MUST block with
  `safety.machine-on` and `bootwright machine power stop` as `next`, unless
  MACHINES-97 goes on with its boot. Found by the preview, it stops the
  operation; found later, only that step and the steps that need it.
- **MACHINES-86** The report of the medium decides. Bootwright MUST select the
  root and data disks from it by their declared selectors, exactly. Each is
  fixed, whole, writable and local, and has a serial number. Bootwright MUST
  refuse a disk without a serial number that has a declared WWN, and a disk
  that the provider gave with the same serial number or WWN and another size.
  The number of disks is never compared.
- **MACHINES-87** Bootwright MUST accept only an authenticated report, after
  the cleanup of its boot, that is bound to the context, `blueprint` commit,
  hardware claim, boot request and medium. It expires 30 minutes after the
  boot. A resume continues only the same inventory, and boots again when the
  report expired before the installation started. A report never proves a
  blank disk or permits an erase.
- **MACHINES-81** The approval of a plan with exact disk identities covers a
  report that matches them all; no second approval is needed. Another report
  MUST block before any write
  (`machines.disk-ambiguous`). `discover.match` is no exact identity: the
  operator approves the selected disk before an installation uses it.

### The command `machine discover`

- **MACHINES-58** `machine discover --name <list>` MUST read the provider's
  inventory first, for each Machine alone and without waiting for its
  installer, and report the claim digest and the selected disk. It keeps good
  results in the order of the selection, names every failed Machine with a
  safe reason, and then exits nonzero. A failed connection, identity or
  ownership check never becomes a disk report.
- **MACHINES-82** Where a boot is needed, `machine discover` MUST plan the
  inventory steps with every step that they need, for one acceptance and as a
  [recorded operation](../lifecycle/state.md). A dry run, or a step that did
  not run, reports no inventory.
- **MACHINES-83** The refusal of an inventory step MUST name as `next` a
  command that is admitted in that state: the one that the operator ran
  (SAFETY-62), or `machine power stop`.
- **MACHINES-89** When an inventory boot stops, the message MUST give the phase
  and the cause first, then the task. If a needed step has not run, that is
  the cause, with `bootwright apply` as `next`. Otherwise `next` follows the
  phase:

  | Phase | `next` |
  | --- | --- |
  | Artifact listener, private publication | Apply the serving `ArtifactServer`. |
  | Request files, medium, SSH preparation | `bootwright controller check` |
  | Any work through the hardware controller | `bootwright machine bmc info` |
  | Waiting for the report | `bootwright get --kind Machine` (install address). After a cut, `bootwright machine power stop` (MACHINES-97). |

### Permission to write the root disk

- **MACHINES-59** With `onInstall: requireBlank`, the default, Bootwright MUST
  know that the root disk is blank before an install writes it, from the first
  row that fits. The answer counts only for the current machine and disk. No
  person can give it.

  | Case | Who says so |
  | --- | --- |
  | The provider created the disk for this Machine, and nothing used it. | The recorded creation. |
  | A `retry` of the same install (OS-70), whose first attempt had proved the disk blank, with no restore since. Its `data-loss` effect is accepted. | The record of that attempt, and MACHINES-98. |
  | The Machine has an image for the RAM-only medium: that of its `maintenanceOSRef`, or of the `MachineOS` that it installs. | That system reads the disk (MACHINES-60). |

  A disk list, the hardware controller or a missing file system signature
  proves nothing. Without one of these rows the Machine declares
  `onInstall: overwrite` (MACHINES-29).
- **MACHINES-60** For such a read, the install MUST first run the flow "Disks
  of an empty physical host" ([interfaces](../core/interfaces.md#flows)) as its
  own first part, right before the install medium is published. The RAM-only
  system reads the whole declared root disk and reports `blank`. It counts only
  for that attempt and its `retry` (MACHINES-59).
- **MACHINES-95** A disk that holds something MUST block the install, before
  any install medium is published (`safety.isolation-required`). A
  confirmation or an acceptance does not change that, except for a `retry`
  under MACHINES-59. The message names the Machine, the disk and what was
  found, says that the active `blueprint` asks for a blank root disk, and
  gives the two ways on: another disk, or an explicit `onInstall: overwrite`.
- **MACHINES-65** An explicit `onInstall: overwrite` on a physical Machine
  permits the installer to write a root disk that is not blank. It
  MUST have an exact size and a WWN or serial number. Bootwright refuses it
  when it is inherited, with `discover`, or where `bmc.tls.verification` is
  `unverified`.
- **MACHINES-90** Before an overwrite, Bootwright MUST prove the machine off,
  and match exactly one root disk and every data disk in a complete provider
  inventory or a fresh report. Right before the boot it reads the provider
  again for contradictions, and the installer proves the root disk again
  before it writes ([OS-17](os.md)).
- **MACHINES-98** Before an install writes a root disk, and before its erase,
  the system that does it, or the RAM-only system before it, MUST look on that
  disk for an owner mark. A mark stops the act before the first write
  (`safety.isolation-required`), unless the accepted `data-loss` effect names
  it with its context and install id. The effect names:

  | Mark | Source |
  | --- | --- |
  | Each one that an earlier attempt read on this disk. | `marks` in what `report` or `inventoryReport` gave. |
  | The install that a `retry` repeats or that the removal is about, and each one that this context retired on this disk. | The records, but never one that is older than the last restore: its system may have been finished since. |

  A disk that nobody can search, such as an encrypted one, or one that the
  installer of a cluster writes without a RAM-only system before it, does not
  stop an accepted overwrite. The effect says so. The call gets the accepted
  marks with the disk (`marks`).
- **MACHINES-91** A root disk on a hardware RAID volume MUST be declared by the
  WWN and exact size of the volume. A serial number is the one that the
  operating system reads, never that of a member. Bootwright never infers a
  volume from a member, discovers one, changes the array or lists members as
  data disks. Known members are approved and checked again before the boot.
  Direct data disks keep their own checks and approvals. An ambiguous layout
  is refused.
- **MACHINES-92** An overwrite MUST be a `data-loss` effect of its own. It
  covers that one installation: no data disk, removal or reinstall. It is not
  sanitization.

### Erase

`onRemoval` acts only when the Machine itself is removed. The
[RAM-only system](#the-ram-only-system) of the installer does the erase, so it
is the same for every hardware vendor. A storage cluster that removes its own
disks does so in its own way.

- **MACHINES-46** When `destroy` removes a physical Machine, Bootwright MUST
  erase each disk with an erasing `onRemoval`: after its system is removed and
  SAFETY-6 is proved, and before the claim is released. For `clusterInstalled`,
  the root disk is the one that the cluster installation recorded, and the
  removal of the cluster has powered the machine off. A machine found on is not
  erased, unless MACHINES-97 goes on with its erase.
- **MACHINES-47** Bootwright MUST take `onRemoval` from the pinned `blueprint`
  commit of the `destroy`, or from the recorded request of a Machine that this
  commit no longer declares.
- **MACHINES-49** `metadataClear` MUST overwrite the regions that make the disk
  read as empty to the vendor's probes, and read them back. It is not
  sanitization: other data stays readable.
  `[hardware]`
- **MACHINES-50** `logicalOverwrite` MUST overwrite every addressable byte of
  the disk, and read it back.
  `[hardware]`
- **MACHINES-51** Bootwright MUST record an erase as done only from a complete
  read-back of every declared disk, never from the power state or a missing
  system.
- **MACHINES-52** If the read-back of an erase or an install clear is short or
  fails, Bootwright MUST fail the step (`machines.erase-incomplete`), keep the
  claim and boot no installer.
- **MACHINES-53** After a complete erase, Bootwright MUST power the machine
  off.

### The RAM-only system

A `MachineOS` implementation with the features `inventoryMedium` and
`inventoryReport` builds a system that runs only in memory. It lists the disks,
or it clears the disks of one request. The provider only boots it and ejects
it.

- **MACHINES-48** The medium of that system MUST come from the `image` of a
  `MachineOS`: that of `os.install.osRef` for `install`, or of
  `hardware.maintenanceOSRef` for `clusterInstalled`. The `ArtifactServer` that
  this object names serves it, and its `extension` selects the implementation.
  Bootwright records the image and the extension at their first use, and takes
  the recorded ones for every later boot of that system. Before an installation
  they are in a separate encrypted record, so a disk report is never taken for
  an installed system.
- **MACHINES-96** Bootwright MUST take a report only over SSH, from a system
  that shows the host key which the core made for this one boot. The system
  writes to no disk that its request does not name, and writes and reads each
  named one through the block device of its kernel.
  `[hardware]`
- **MACHINES-97** After a cut while that system may still work, Bootwright MUST
  go on with the same boot, for an inventory and an erase alike: it waits for
  its report and starts no medium. When the machine is off, the work starts
  again with a new boot. When it is on and gives no report of that boot within
  the time limit, the step stays `unknown` (`safety.unknown-state`), with
  `bootwright machine power stop` as the way out. Only the report of an
  inventory expires (MACHINES-87).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `machines.discovery-unavailable` | refused | MACHINES-33, MACHINES-84 | Resolve the named failure. When the controller cannot prove the disks, power the Machine off and run `machine discover`. When a boot stopped, follow its `next`. |
| `machines.disk-ambiguous` | blocked | MACHINES-32, MACHINES-81 | Correct the WWN, serial number or size, or narrow `discover.match`. Repeat `machine discover --dry-run`. |
| `machines.erase-incomplete` | failed | MACHINES-52 | Run `bootwright machine check --name <machine>`, then the same command again. If the Machine cannot be reached, run `forget`. |
