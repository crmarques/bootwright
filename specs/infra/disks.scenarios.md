# Disks: scenarios

Rules: [disks](disks.md).

### MACHINES-S1 A machine is installed on a discovered root disk

Proves: MACHINES-21, MACHINES-31, MACHINES-34.

- Given `store-01` with `rootDisk.discover`, a provider that proves every disk
  with its serial number and size, and proof of a blank root disk
- When the operator runs `bootwright apply`
- Then Bootwright records the system UUID, serial number and MAC set
- And it selects the one disk below the size limit and records it
- And the install writes only to that disk

### MACHINES-S3 Two disks match the discovery

Proves: MACHINES-32.

- Given a Machine with `rootDisk.discover` and two disks that match
- When the operator runs `bootwright apply`
- Then Bootwright blocks the Machine with `machines.disk-ambiguous`
- And the message names both disks, and the next step is to narrow `match` or
  to declare `rootDisk.serialNumber` and `rootDisk.sizeBytes`

### MACHINES-S14 Discovery boots only a Machine that is off

Proves: MACHINES-33, MACHINES-35, MACHINES-58.

- Given a physical Machine whose provider lists no disk serial numbers, and a
  second Machine recorded as installed
- When the operator runs `bootwright machine discover --name <both>`
- Then Bootwright reads the provider's inventory first and proves the first
  Machine off before it boots the inventory medium on it
- And it does not boot the installed Machine
- And it reports the claim digest and the selected disk of the first Machine

### MACHINES-S29 A provider reports its disks with gaps

Proves: MACHINES-33, MACHINES-84, MACHINES-85, MACHINES-86, MACHINES-90,
MACHINES-91, SAFETY-26.

- Given a powered-off physical Machine whose provider lists two disks without
  serial number, size or state, and which declares a RAID root by the WWN,
  serial number and size of the volume with `onInstall: overwrite`
- When the operator runs `bootwright machine discover --dry-run`
- Then Bootwright plans the inventory boot and names the unproved evidence
- And `machine discover` accepts a report with one fixed, whole, writable,
  local disk of that identity, and does not compare it with the two disks
- And the next `bootwright apply` plans the installation without
  `safety.isolation-required`, and the installer proves the root again
- And a root that is missing, ambiguous, removable, remote or of another
  identity is refused, also at the installation
- And a disk that is positively removable, remote, failing, a spare or part of
  another machine is refused before any boot
- And the same gaps on a machine that is on block with `safety.machine-on`
- And a complete provider inventory that selects the declared disks skips the
  boot

### MACHINES-S30 One apply installs machines whose disks nobody can list

Proves: MACHINES-33, MACHINES-35, MACHINES-58, MACHINES-65, MACHINES-79,
MACHINES-80, MACHINES-81, MACHINES-82, MACHINES-85, MACHINES-87, MACHINES-89,
SAFETY-26, SAFETY-44.

- Given a fresh context whose managed `ArtifactServer` has not run, and
  powered-off physical Machines of `east` and `store`, all with
  `onInstall: overwrite` roots of exact identity
- And one Machine whose provider proves its disks, while the others have gaps
- When the operator runs `bootwright apply --dry-run`
- Then the plan lists the `ArtifactServer`, then `Machine/<name>/inventory` for
  each Machine, which needs it and the image step of its `MachineOS`, then the
  installations
- And the effects name the inventory boot and the declared root identities;
  nothing boots
- When the operator runs `bootwright apply --yes` with the acceptance id
- Then each installation starts from the fresh report of its Machine without a
  second approval, and the Machine with a proved inventory does not boot
- And a report whose root differs blocks that installation with
  `machines.disk-ambiguous`
- And a Machine that is on in the preview stops the apply; one that is
  powered on later stops only its own steps and their dependents
- And after an interruption, a resume within 30 minutes uses the reports;
  later the inventory steps boot again
- And a boot that stops names its phase and cause first, and a `next` that
  fits the phase
- And `machine discover --name <machine> --dry-run` in the same fresh context
  plans the `ArtifactServer` and the inventory step as one plan

### MACHINES-S15 Is the root disk blank?

Proves: MACHINES-29, MACHINES-59, MACHINES-60, MACHINES-95.

- Given the physical Machine `store-01` with `onInstall: requireBlank` and an
  image for the RAM-only medium
- When the operator runs `bootwright apply`
- Then the install first starts that system, which reads the whole root disk
- When the disk holds something
- Then Bootwright blocks the install with `safety.isolation-required`, publishes
  no install medium and writes nothing to the disk
- And the message names the Machine, the disk and what was found, and the two
  ways on
- When the disk is blank
- Then the install goes on in the same command
- Given instead a `clusterInstalled` Machine without such an image
- Then `bootwright validate` refuses it with `machines.invalid`, which names
  `maintenanceOSRef` and `onInstall: overwrite`

### MACHINES-S18 Data disks are cleared once, at the install

Proves: MACHINES-30, MACHINES-49, SAFETY-6, SAFETY-20.

- Given a blank root, two declared disks marked for clearing and one retained
  disk
- When the operator reviews a fresh physical installation
- Then the plan lists the two clears separately from the root write
- And a missing disk, a changed target set or a disk that is also the root
  blocks the installation
- And a later apply cannot repeat the clears on the installed Machine

### MACHINES-S20 A used root disk is overwritten on purpose

Proves: MACHINES-24, MACHINES-59, MACHINES-65, MACHINES-90, MACHINES-91,
MACHINES-92, MACHINES-98, SAFETY-6, SAFETY-20.

- Given a physical Machine with an explicit root disk and `onInstall:
  overwrite`
- When the powered-off host reports the selected identity and size
- Then the approval names the disk and says that an encrypted disk cannot be
  searched for an owner mark
- And another disk or a missing data disk blocks the installation
- And a RAID volume is selected by its WWN, and a change of its known members
  before the boot is refused
- When the disk carries the owner mark of the context of another controller
- Then the installer stops before its first write, with
  `safety.isolation-required`, and the message names that context
- And the next plan names that context and install in its `data-loss` effect,
  and the install goes on only after its acceptance

### MACHINES-S5 A machine is removed with an erase

Proves: MACHINES-46, MACHINES-49, MACHINES-51, MACHINES-53.

- Given `store-01` with two data disks with `onRemoval: metadataClear`
- When the operator runs
  `bootwright destroy --kind Machine --name store-01` and gives the
  acceptance id
- Then the machine leaves `store` and its system is removed
- And both disks are cleared and read back
- And Bootwright powers the machine off and releases the claim

### MACHINES-S7 An erase is interrupted

Proves: MACHINES-51, MACHINES-97, ARCHITECTURE-14.

- Given an erase of `store-01` that the controller lost during writing, so the
  step is `unknown`
- When the operator runs the same `destroy` again while the RAM-only system
  still writes
- Then Bootwright boots nothing, reads the report of that boot with the login
  that stayed, and takes only its read-back as proof
- When the machine is off instead
- Then Bootwright erases again, and never takes the power state as proof

### MACHINES-S23 A member that its cluster installed is erased

Proves: MACHINES-46, MACHINES-48, MACHINES-52.

- Given `east-01`, whose root disk declares `onRemoval: metadataClear` and
  whose `maintenanceOSRef` names a `MachineOS` with an image
- When the operator destroys the cluster and the Machine
- Then the removal of the cluster powers the machine off, and Bootwright boots
  the erase worker from that image, for the root disk that the cluster
  installed to
- And it releases the claim only after a complete read-back; a short one fails
  the step with `machines.erase-incomplete` and keeps the claim

### MACHINES-S33 The next command is one that works

Proves: MACHINES-83.

- Given an inventory boot of `store-01` stopped, and its operation is
  unfinished
- When `bootwright apply` refuses the step
- Then `next` is the same `bootwright apply`, or `bootwright machine power
  stop --name store-01` when the machine is on without a report, and that
  command is admitted

### MACHINES-S35 A backup is older than the install

Proves: MACHINES-98, OS-70, OS-86, OS-87, STATE-57.

- Given a backup that records the install of `store-01` as `unknown` without a
  power-on, an install that was finished after it, and a restore of that
  backup while `store-01` is off
- When the operator runs `bootwright apply` after the activation, and accepts
  the `retry` with its `data-loss` effect
- Then the installer finds the owner mark on the root disk and stops before
  its first write, with `safety.isolation-required`
- And the message says to start the machine when that system is still wanted
- When the operator starts it, and accepts its host key with `bootwright machine
  trust --name store-01`
- Then the next `apply` offers to take the finished system back, as a `trust`
  effect that names both install ids
- Given instead that the operator runs `bootwright destroy --kind Machine --name
  store-01`, and the disk has an erasing `onRemoval`
- Then the RAM-only system finds the same mark and erases nothing before a plan
  that names it is accepted
