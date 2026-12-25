# Disks

- **Area:** `disks` (rules `DISKS-n`; it uses the codes `safety.*`)
- **Owns:** How a disk is named and found, what "blank" means, what an install does to
  each disk
- **Related:** [safety](../lifecycle/safety.md), [machines](machines.md), [os](os.md),
  [clusters](clusters.md)

## Model

A person names a disk by what is fixed on it, never by its place. Linux on the machine
itself decides which disk that is. What a hardware controller reports is only for
people, because it can be incomplete.

| `rootDisk` of a physical machine | The install takes | May hold data? |
| --- | --- | --- |
| `wwn` or `serialNumber`, with `sizeBytes` | Exactly this disk | With `onInstall: overwrite` |
| `discover`, with bounds such as `maxSizeBytes` | The one blank disk that fits | Only what an earlier try of this context left (DISKS-14) |

`dataDisks` are the other disks that Bootwright may touch. Every disk that is neither
the root disk nor in this list stays as it is, except when a cluster installs the
machine.

### Who proves what

| Machine | Who writes the root disk | The proof before the first write |
| --- | --- | --- |
| Physical, `install` | The installer of the operating system | A program in that installer proves machine and disks (SAFETY-6, SAFETY-84) |
| Physical, `clusterInstalled` | The installer of the cluster | None on the machine. The whole machine counts as lost (SAFETY-89). |
| Virtual | Either of them | None needed: `create` made the disk empty (PROVIDERS-68) |

## Rules

### Naming a disk

- **DISKS-1** A named disk MUST be the one whole disk for which every declared field is
  equal to what Linux reports on the machine. When none or several fit, the install
  stops before the first write (`safety.identity`).

  | Field | Is compared with |
  | --- | --- |
  | `serialNumber` | The serial number of the disk, without blanks at both ends |
  | `wwn` | The name below `/dev/disk/by-id/` without its first word: `0x...` of `wwn-0x...`, `eui....` or `uuid....` of `nvme-eui....` or `nvme-uuid....` |
  | `sizeBytes` | The exact number of bytes, never a rounded size |

- **DISKS-2** A disk on a hardware RAID MUST be declared by the WWN and the size of the
  volume. Bootwright never takes the volume from the serial number of a member disk.
- **DISKS-4** A disk that is removable, read-only, or connected over USB or a network
  MUST NOT be taken as a root disk.

### Blank

- **DISKS-5** A disk is blank only when it is read on the machine itself, `wipefs
  --no-act` finds no signature on it or on a partition, and nothing in the running
  system uses it. When a read fails, the disk is not blank.
- **DISKS-6** Before the first write, the installer MUST also look at each data disk
  with `onInstall: requireBlank`, and stop when it is not blank
  (`safety.disk-not-empty`).
- **DISKS-8** Before its first write, the installer MUST report the serial number, WWN
  and size of the root disk, and wait for the answer of the artifact server. Bootwright
  saves them in the record. `destroy` clears only this disk.
- **DISKS-14** As soon as the root disk has its new file systems, and before any package
  goes there, the installer MUST write the owner mark of the Machine into `/boot`. A
  later try that finds this mark of the same context and Machine may write the disk
  again (SAFETY-84). When a try ends between the first write and the mark, or the mark
  cannot be read, the disk is neither blank nor marked. Then the operator decides.
- **DISKS-16** Right before `create` writes the owner mark of the finished system, it MUST
  take the owner out of the mark in `/boot`. The host key stays there, so the medium
  refuses a second start. A finished system is thus never a disk of an earlier try, also
  when its record is lost.
- **DISKS-15** Before it clears a data disk, a program of Bootwright MUST open the disk
  once, prove it again through the open disk, and keep it open until the last write.
  Linux gives the name of an open disk to no other one. So a disk that changes its name
  after the first proof is never written.

### `discover`

- **DISKS-7** With `discover`, the install MUST take a disk only when exactly one is
  blank, fits every bound and is not in `dataDisks`. Otherwise it stops before the
  first write. The message lists each disk with model, serial number, WWN, size and the
  reason why it does not fit.
- **DISKS-9** A disk that fits and carries the mark of DISKS-14 MUST be taken before a
  blank one. When two carry it, the install stops before the first write.

### What an install does

- **DISKS-10** The install of an operating system MUST write only the root disk, and
  the data disks of DISKS-3.
- **DISKS-3** The install MUST clear the labels of each data disk with
  `onInstall: overwrite`: every signature, and every place inside the disk where a
  storage product keeps a copy of its label. It reads them back as empty. This happens
  after the proof of all disks, and before the root disk is written. Other old content
  can still be read: it is no safe erase.
- **DISKS-11** `rootDisk.discover` and `dataDisks` MUST be refused on a machine with
  `os.clusterInstalled` (`input.invalid`). No program of Bootwright runs there before
  the disks are written.
- **DISKS-12** For a virtual machine, the installer MUST take the one blank disk with
  the size of the profile, and stop when not exactly one fits.

### After a removal

- **DISKS-13** `destroy` of a Machine MUST clear only the root disk. The report names
  each data disk that still holds something. The removal of a storage cluster clears
  its own disks.

## Kinds

- [Machine](../../apis/core/Machine.yaml): `spec.hardware.rootDisk`,
  `spec.hardware.dataDisks`
